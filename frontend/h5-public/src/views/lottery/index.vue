<script setup lang="ts">
import type {
  lotteryv1_H5LotteryChoice,
  lotteryv1_H5LotteryDrawResponse,
  lotteryv1_H5LotteryEntry,
  lotteryv1_H5LotteryMetaResponse,
} from '@/services'
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import { services } from '@/services'
import { lotteryAuthStartUrl } from '@/services/h5'
import { ApiError } from '@/utils/http'
import { generateLotteryPoster } from '@/utils/lotteryPoster'

defineOptions({ name: 'LotteryH5' })

const route = useRoute()
const token = computed(() => String(route.params.token || '').trim())

const meta = ref<lotteryv1_H5LotteryMetaResponse | null>(null)
const loading = ref(true)
const errorMessage = ref('')
const authError = ref(false)
const currentTime = ref(Date.now())
let serverOffset = 0
let clockTimer: number | undefined

const activeTab = ref<'draw' | 'query'>('draw')
const identity = reactive({ name: '', idCard: '' })
const queryIdCard = ref('')
const submitting = ref(false)
const errorText = ref('')
const resultEntries = ref<lotteryv1_H5LotteryEntry[]>([])
const resultStatus = ref('')
const resultMessage = ref('')
const showGenreSheet = ref(false)
const choices = ref<lotteryv1_H5LotteryChoice[]>([])
const toastMessage = ref('')
let toastTimer: number | undefined

const posterImage = ref('')
const posterLoading = ref(false)

const storageKey = computed(() => `uwum:lottery:${token.value}:identity`)
const authAttemptKey = computed(() => `uwum:lottery:${token.value}:auth_attempted`)

const statusNow = computed<'not_started' | 'ongoing' | 'ended'>(() => {
  const m = meta.value
  if (!m) return 'ongoing'
  const startTs = m.startAt ? Date.parse(m.startAt) : Number.NaN
  const endTs = m.endAt ? Date.parse(m.endAt) : Number.NaN
  if (Number.isFinite(startTs) && currentTime.value < startTs) return 'not_started'
  if (Number.isFinite(endTs) && currentTime.value >= endTs) return 'ended'
  return 'ongoing'
})

const statusLabel = computed(() => {
  switch (statusNow.value) {
    case 'not_started': return '未开始'
    case 'ended': return '已截止'
    default: return '进行中'
  }
})

const countdownText = computed(() => {
  const m = meta.value
  if (!m) return ''
  const target = statusNow.value === 'not_started' ? m.startAt : statusNow.value === 'ongoing' ? m.endAt : null
  if (!target) return ''
  const targetTs = Date.parse(target)
  if (!Number.isFinite(targetTs)) return ''
  const diff = targetTs - currentTime.value
  if (diff <= 0) return ''
  const totalSeconds = Math.floor(diff / 1000)
  const days = Math.floor(totalSeconds / 86400)
  const hours = Math.floor((totalSeconds % 86400) / 3600)
  const minutes = Math.floor((totalSeconds % 3600) / 60)
  const seconds = totalSeconds % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  if (days > 0) return `${days}天 ${pad(hours)}:${pad(minutes)}:${pad(seconds)}`
  return `${pad(hours)}:${pad(minutes)}:${pad(seconds)}`
})

const countdownLabel = computed(() => {
  if (!countdownText.value) return ''
  return statusNow.value === 'not_started' ? '距开始' : '距截止'
})

const canSubmit = computed(() => !submitting.value && statusNow.value !== 'not_started')

function showToast(message: string) {
  toastMessage.value = message
  if (toastTimer) window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => {
    toastMessage.value = ''
  }, 2600)
}

function errorTextOf(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message || fallback
  return fallback
}

function slotText(entry?: lotteryv1_H5LotteryEntry | null): string {
  if (!entry?.slot?.letter || entry.slot.no === undefined) return ''
  return `${entry.slot.letter}${entry.slot.no}`
}

function formatDateTime(value?: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getMonth() + 1}月${date.getDate()}日 ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function persistIdentity() {
  try {
    localStorage.setItem(storageKey.value, JSON.stringify({
      name: identity.name.trim(),
      idCard: (identity.idCard || queryIdCard.value).trim(),
    }))
  } catch {
    // localStorage 不可用时忽略
  }
}

function restoreIdentity() {
  try {
    const raw = localStorage.getItem(storageKey.value)
    if (!raw) return
    const saved = JSON.parse(raw) as { name?: string, idCard?: string }
    if (typeof saved.name === 'string') identity.name = saved.name
    if (typeof saved.idCard === 'string') {
      identity.idCard = saved.idCard
      queryIdCard.value = saved.idCard
    }
  } catch {
    // 忽略损坏的本地缓存
  }
}

function clearIdentity() {
  try {
    localStorage.removeItem(storageKey.value)
  } catch {
    // ignore
  }
  identity.name = ''
  identity.idCard = ''
  queryIdCard.value = ''
  resultEntries.value = []
  resultStatus.value = ''
  resultMessage.value = ''
  errorText.value = ''
  showGenreSheet.value = false
  posterImage.value = ''
  showToast('已清除本机记住的信息')
}

function beginAuth(force: boolean) {
  if (!token.value) return
  if (!force && sessionStorage.getItem(authAttemptKey.value)) {
    authError.value = true
    loading.value = false
    return
  }
  sessionStorage.setItem(authAttemptKey.value, '1')
  window.location.href = lotteryAuthStartUrl(token.value)
}

function retryAuth() {
  authError.value = false
  errorMessage.value = ''
  loading.value = true
  beginAuth(true)
}

async function loadMeta() {
  loading.value = true
  errorMessage.value = ''
  authError.value = false
  try {
    const res = await services.lottery.GetH5LotteryMeta({ token: token.value })
    meta.value = res
    const serverTs = res.serverTime ? Date.parse(res.serverTime) : Number.NaN
    serverOffset = Number.isFinite(serverTs) ? serverTs - Date.now() : 0
    currentTime.value = Date.now() + serverOffset
    if (res.eventName) document.title = `${res.eventName} · 抽签`
    if (res.disabled) {
      loading.value = false
      return
    }
    if (!res.authorized) {
      const authFailed = new URLSearchParams(window.location.search).get('auth_error') === '1'
      if (authFailed) {
        authError.value = true
        loading.value = false
        return
      }
      beginAuth(false)
      return
    }
    sessionStorage.removeItem(authAttemptKey.value)
    restoreIdentity()
    loading.value = false
    if (queryIdCard.value) {
      await submitQuery(true)
    }
  } catch (error) {
    loading.value = false
    if (error instanceof ApiError && error.status === 404) {
      errorMessage.value = '抽签链接不存在或已失效，请联系赛事组委会。'
    } else {
      errorMessage.value = errorTextOf(error, '页面加载失败，请稍后重试。')
    }
  }
}

async function submitDraw(genre = '') {
  errorText.value = ''
  const name = identity.name.trim()
  const idCard = identity.idCard.trim()
  if (!name) {
    errorText.value = '请输入选手姓名'
    return
  }
  if (!idCard) {
    errorText.value = '请输入证件号'
    return
  }
  if (!canSubmit.value) return
  submitting.value = true
  try {
    const res = await services.lottery.DrawH5Lottery({ token: token.value, name, idCard, genre })
    queryIdCard.value = idCard
    if (res.status === 'choose_genre') {
      choices.value = res.choices ?? []
      resultEntries.value = res.entries ?? []
      resultStatus.value = res.status
      resultMessage.value = '该选手报名了多个舞种，请选择要抽取的舞种'
      showGenreSheet.value = true
      return
    }
    applyDrawResult(res)
    persistIdentity()
  } catch (error) {
    errorText.value = errorTextOf(error, '抽签失败，请稍后重试')
  } finally {
    submitting.value = false
  }
}

function applyDrawResult(res: lotteryv1_H5LotteryDrawResponse) {
  resultEntries.value = res.entries ?? []
  resultStatus.value = res.status || ''
  const drawnEntry = resultEntries.value.find(item => item.drawn)
  if (res.status === 'drawn') {
    resultMessage.value = '抽签成功，请保存您的出场顺序'
    if (drawnEntry) showToast(`抽签成功：${slotText(drawnEntry)}`)
  } else if (res.status === 'already_drawn') {
    resultMessage.value = drawnEntry?.drawnAt
      ? `已于 ${formatDateTime(drawnEntry.drawnAt)} 完成抽签`
      : '已完成抽签，无需重复抽取'
  }
}

function chooseGenre(choice: lotteryv1_H5LotteryChoice) {
  showGenreSheet.value = false
  submitDraw(choice.key || '')
}

async function submitQuery(silent = false) {
  errorText.value = ''
  const idCard = queryIdCard.value.trim()
  if (!idCard) {
    if (!silent) errorText.value = '请输入证件号'
    return
  }
  submitting.value = true
  try {
    const res = await services.lottery.QueryH5Lottery({ token: token.value, idCard })
    const entries = res.entries ?? []
    resultEntries.value = entries
    const first = entries[0]
    if (first?.name) {
      identity.name = first.name
      identity.idCard = idCard
      persistIdentity()
    }
    const drawnEntry = entries.find(item => item.drawn)
    if (drawnEntry) {
      resultStatus.value = 'already_drawn'
      resultMessage.value = drawnEntry.drawnAt
        ? `已于 ${formatDateTime(drawnEntry.drawnAt)} 完成抽签`
        : '已完成抽签'
    } else {
      resultStatus.value = ''
      resultMessage.value = '已查询到报名信息，尚未抽签'
    }
  } catch (error) {
    resultEntries.value = []
    resultStatus.value = ''
    resultMessage.value = ''
    if (!silent) errorText.value = errorTextOf(error, '查询失败，请稍后重试')
  } finally {
    submitting.value = false
  }
}

async function openPoster(entry: lotteryv1_H5LotteryEntry) {
  if (!entry.drawn || !entry.slot || !meta.value) return
  posterLoading.value = true
  try {
    posterImage.value = await generateLotteryPoster({
      eventName: meta.value.eventName || '',
      name: entry.name || '',
      genreLabel: entry.genreLabel || '',
      ageGroup: entry.ageGroup || '',
      slot: slotText(entry),
      drawnAt: formatDateTime(entry.drawnAt),
      autoDrawn: entry.autoDrawn ?? false,
    })
  } catch (error) {
    showToast(error instanceof Error ? error.message : '生成图片失败')
  } finally {
    posterLoading.value = false
  }
}

onMounted(() => {
  clockTimer = window.setInterval(() => {
    currentTime.value = Date.now() + serverOffset
  }, 1000)
  loadMeta()
})

onBeforeUnmount(() => {
  if (clockTimer) window.clearInterval(clockTimer)
  if (toastTimer) window.clearTimeout(toastTimer)
})
</script>

<template>
  <div class="h5-page lottery-page">
    <div v-if="loading" class="loading-card">
      <div class="spinner" />
      <p>正在加载抽签信息…</p>
    </div>

    <div v-else-if="errorMessage" class="empty-card">
      <div class="empty-icon">!</div>
      <h1>无法打开抽签页面</h1>
      <p>{{ errorMessage }}</p>
      <button class="primary-btn" type="button" @click="loadMeta">
        重新加载
      </button>
    </div>

    <div v-else-if="authError" class="empty-card auth-card">
      <div class="auth-badge">微信授权</div>
      <h1>需要完成微信授权</h1>
      <p>为记录抽签操作身份，请通过微信内置浏览器打开链接并允许获取昵称与头像；授权 7 天内有效。</p>
      <button class="primary-btn" type="button" @click="retryAuth">
        重新授权
      </button>
      <p class="privacy-tip">授权信息仅用于抽签身份追溯，不会在抽签页公开展示。</p>
    </div>

    <div v-else-if="meta && meta.disabled" class="empty-card">
      <div class="empty-icon">停</div>
      <h1>抽签链接已停用</h1>
      <p>本场抽签链接已停用，如有疑问请联系赛事组委会。</p>
    </div>

    <template v-else-if="meta">
      <section class="hero-card">
        <div class="hero-top">
          <span class="hero-brand">优舞盟 · 抽签</span>
          <span class="status-pill" :class="`status-${statusNow}`">{{ statusLabel }}</span>
        </div>
        <h1>{{ meta.eventName }}</h1>
        <div v-if="countdownText" class="countdown-row">
          <span>{{ countdownLabel }}</span>
          <strong>{{ countdownText }}</strong>
        </div>
        <div v-if="meta.competitionTime || meta.competitionVenue" class="hero-info">
          <div v-if="meta.competitionTime" class="info-line">
            <span class="info-label">比赛时间</span>
            <span class="info-value">{{ meta.competitionTime }}</span>
          </div>
          <div v-if="meta.competitionVenue" class="info-line">
            <span class="info-label">比赛地点</span>
            <span class="info-value">{{ meta.competitionVenue }}</span>
          </div>
        </div>
        <div v-if="meta.genres?.length" class="genre-tags">
          <span v-for="g in meta.genres || []" :key="g.key || g.label" class="genre-tag">{{ g.label }}</span>
        </div>
      </section>

      <section class="panel-card">
        <div class="tab-bar">
          <button
            type="button"
            class="tab-item"
            :class="{ active: activeTab === 'draw' }"
            @click="activeTab = 'draw'"
          >
            我要抽签
          </button>
          <button
            type="button"
            class="tab-item"
            :class="{ active: activeTab === 'query' }"
            @click="activeTab = 'query'"
          >
            查询结果
          </button>
        </div>

        <div v-if="activeTab === 'draw'" class="form-area">
          <p v-if="statusNow === 'not_started'" class="notice-line">
            抽签尚未开始，开始后即可抽取。开始时间：{{ formatDateTime(meta.startAt) }}
          </p>
          <p v-else-if="statusNow === 'ended'" class="notice-line">
            抽签已截止，未抽取的选手已由系统自动分配，请切换到「查询结果」查看。
          </p>
          <div class="field-group">
            <label class="field-label">选手姓名</label>
            <input
              v-model="identity.name"
              class="field-input"
              type="text"
              placeholder="请输入报名时填写的姓名"
              autocomplete="name"
              maxlength="40"
            >
          </div>
          <div class="field-group">
            <label class="field-label">证件号</label>
            <input
              v-model="identity.idCard"
              class="field-input"
              type="text"
              placeholder="请输入身份证号或护照号"
              autocomplete="off"
              maxlength="40"
            >
          </div>
          <p class="field-hint">同一选手报名多个舞种时，系统会提示选择舞种后抽取。</p>
          <button class="primary-btn" type="button" :disabled="!canSubmit" @click="submitDraw('')">
            {{ submitting ? '抽签中…' : '立即抽签' }}
          </button>
        </div>

        <div v-else class="form-area">
          <div class="field-group">
            <label class="field-label">证件号</label>
            <input
              v-model="queryIdCard"
              class="field-input"
              type="text"
              placeholder="请输入身份证号或护照号查询全部记录"
              autocomplete="off"
              maxlength="40"
            >
          </div>
          <button class="primary-btn" type="button" :disabled="submitting" @click="submitQuery()">
            {{ submitting ? '查询中…' : '查询抽签结果' }}
          </button>
        </div>

        <div v-if="errorText" class="error-banner">
          {{ errorText }}
        </div>
      </section>

      <section v-if="resultEntries.length" class="result-section">
        <div class="result-head">
          <div>
            <h2>抽签结果</h2>
            <p v-if="resultMessage">{{ resultMessage }}</p>
          </div>
          <button type="button" class="text-link" @click="clearIdentity">
            不是我，清除记录
          </button>
        </div>

        <div
          v-for="entry in resultEntries"
          :key="entry.genre || entry.name || ''"
          class="entry-card"
          :class="{ 'is-drawn': entry.drawn }"
        >
          <div class="entry-main">
            <div class="entry-head">
              <span class="entry-genre">{{ entry.genreLabel }}</span>
              <span class="entry-age">{{ entry.ageGroup }}</span>
              <span v-if="entry.autoDrawn" class="tag-auto">系统自动分配</span>
            </div>
            <div class="entry-name">{{ entry.name }}</div>
            <div v-if="entry.drawnAt" class="entry-meta">抽签时间：{{ formatDateTime(entry.drawnAt) }}</div>
          </div>
          <div class="entry-slot">
            <template v-if="entry.drawn && entry.slot">
              <span class="slot-caption">出场顺序</span>
              <span class="slot-code">{{ slotText(entry) }}</span>
              <button
                type="button"
                class="poster-btn"
                :disabled="posterLoading"
                @click="openPoster(entry)"
              >
                保存图片
              </button>
            </template>
            <template v-else>
              <span class="slot-caption">出场顺序</span>
              <span class="slot-pending">待抽签</span>
            </template>
          </div>
        </div>

        <button type="button" class="ghost-btn clear-btn" @click="clearIdentity">
          不是我，清除本机记住的信息
        </button>
      </section>

      <p class="privacy-foot">
        抽签将记录操作人的微信身份（openid / 昵称 / 头像），仅用于身份追溯；请勿转发专属链接。
      </p>
    </template>

    <!-- 舞种选择 -->
    <div v-if="showGenreSheet" class="modal-mask" @click.self="showGenreSheet = false">
      <div class="modal-panel">
        <h3>请选择抽签舞种</h3>
        <p class="modal-desc">该选手报名了多个舞种，请选择本次要抽取的舞种：</p>
        <div class="choice-list">
          <button
            v-for="choice in choices"
            :key="choice.key || choice.label || ''"
            type="button"
            class="choice-btn"
            @click="chooseGenre(choice)"
          >
            {{ choice.label }}
          </button>
        </div>
        <button type="button" class="ghost-btn" @click="showGenreSheet = false">
          取消
        </button>
      </div>
    </div>

    <!-- 结果图片 -->
    <div v-if="posterImage" class="modal-mask poster-mask" @click.self="posterImage = ''">
      <div class="poster-panel">
        <img :src="posterImage" alt="抽签结果图片" class="poster-img">
        <p class="poster-tip">长按图片保存到相册，或点击下方按钮保存</p>
        <div class="poster-actions">
          <a :href="posterImage" download="抽签结果.png" class="primary-btn poster-save">
            保存图片
          </a>
          <button type="button" class="ghost-btn" @click="posterImage = ''">
            关闭
          </button>
        </div>
      </div>
    </div>

    <div v-if="toastMessage" class="toast-tip">
      {{ toastMessage }}
    </div>
  </div>
</template>

<style scoped>
.loading-card {
  margin-top: 18vh;
  background: #fff;
  border-radius: 18px;
  padding: 36px 20px;
  text-align: center;
  color: var(--muted);
  font-size: 14px;
  box-shadow: 0 12px 36px rgba(22, 35, 62, 0.08);
}

.empty-icon {
  width: 56px;
  height: 56px;
  line-height: 56px;
  margin: 0 auto 14px;
  border-radius: 50%;
  background: var(--gold-soft);
  color: #a27a33;
  font-size: 24px;
  font-weight: 700;
}

.auth-badge {
  display: inline-block;
  margin-bottom: 12px;
  padding: 4px 12px;
  border-radius: 999px;
  background: var(--success-bg);
  color: var(--success);
  font-size: 12px;
  font-weight: 600;
}

.auth-card .privacy-tip {
  margin: 16px 0 0;
  font-size: 12px;
  color: var(--muted);
}

.hero-card {
  position: relative;
  overflow: hidden;
  border-radius: 22px;
  padding: 22px 20px;
  color: #fff;
  background: linear-gradient(135deg, #17243d 0%, #27426f 60%, #a5834e 100%);
  box-shadow: 0 16px 38px rgba(23, 36, 61, 0.24);
}

.hero-card::after {
  content: "";
  position: absolute;
  right: -60px;
  top: -60px;
  width: 190px;
  height: 190px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.08);
}

.hero-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}

.hero-brand {
  font-size: 12px;
  letter-spacing: 2px;
  opacity: 0.78;
}

.status-pill {
  padding: 4px 12px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  background: rgba(255, 255, 255, 0.18);
  border: 1px solid rgba(255, 255, 255, 0.3);
}

.status-not_started {
  background: rgba(255, 214, 130, 0.22);
  border-color: rgba(255, 214, 130, 0.5);
}

.status-ended {
  background: rgba(0, 0, 0, 0.22);
  border-color: rgba(255, 255, 255, 0.2);
}

.hero-card h1 {
  margin: 0 0 12px;
  font-size: 23px;
  line-height: 1.4;
  letter-spacing: 0.5px;
}

.countdown-row {
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
  padding: 8px 14px;
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.12);
  margin-bottom: 14px;
  font-size: 12px;
}

.countdown-row strong {
  font-size: 17px;
  letter-spacing: 1px;
  color: #ffe6ad;
}

.hero-info {
  display: grid;
  gap: 6px;
  margin-bottom: 12px;
  padding-top: 12px;
  border-top: 1px solid rgba(255, 255, 255, 0.14);
}

.info-line {
  display: flex;
  gap: 10px;
  font-size: 13px;
  line-height: 1.6;
}

.info-label {
  flex: none;
  opacity: 0.66;
}

.info-value {
  word-break: break-all;
}

.genre-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.genre-tag {
  padding: 4px 12px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.16);
  font-size: 12px;
}

.panel-card {
  margin-top: 16px;
  background: #fff;
  border-radius: 20px;
  padding: 8px 18px 20px;
  box-shadow: 0 10px 30px rgba(22, 35, 62, 0.07);
}

.tab-bar {
  display: flex;
  gap: 6px;
  padding: 6px;
  margin: 8px 0 18px;
  background: #f2f4f8;
  border-radius: 14px;
}

.tab-item {
  flex: 1;
  border: 0;
  border-radius: 10px;
  padding: 10px 8px;
  background: transparent;
  color: var(--muted);
  font-size: 15px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.2s;
}

.tab-item.active {
  background: #fff;
  color: var(--ink);
  box-shadow: 0 4px 12px rgba(22, 35, 62, 0.08);
}

.form-area {
  display: grid;
  gap: 14px;
}

.notice-line {
  margin: 0;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--gold-soft);
  color: #8a6628;
  font-size: 13px;
  line-height: 1.6;
}

.field-group {
  display: grid;
  gap: 7px;
}

.field-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-soft);
}

.field-input {
  width: 100%;
  height: 48px;
  border: 1px solid var(--line);
  border-radius: 14px;
  padding: 0 14px;
  background: #fbfcfe;
  color: var(--ink);
  font-size: 16px;
  outline: none;
  transition: border-color 0.2s, box-shadow 0.2s;
}

.field-input:focus {
  border-color: #6d8bb8;
  background: #fff;
  box-shadow: 0 0 0 3px rgba(45, 74, 122, 0.1);
}

.field-hint {
  margin: -4px 0 0;
  color: var(--muted);
  font-size: 12px;
  line-height: 1.6;
}

.error-banner {
  margin-top: 14px;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--danger-bg);
  color: var(--danger);
  font-size: 13px;
  line-height: 1.5;
}

.result-section {
  margin-top: 18px;
}

.result-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
  padding: 0 2px;
}

.result-head h2 {
  margin: 0 0 4px;
  font-size: 17px;
}

.result-head p {
  margin: 0;
  color: var(--muted);
  font-size: 13px;
}

.entry-card {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
  padding: 16px;
  border-radius: 18px;
  background: #fff;
  border: 1px solid var(--line);
  box-shadow: 0 8px 22px rgba(22, 35, 62, 0.05);
}

.entry-card.is-drawn {
  border-color: rgba(199, 161, 90, 0.45);
  background: linear-gradient(180deg, #fffdf8 0%, #ffffff 70%);
}

.entry-main {
  flex: 1;
  min-width: 0;
}

.entry-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-bottom: 8px;
}

.entry-genre {
  padding: 3px 9px;
  border-radius: 8px;
  background: #eef2f9;
  color: var(--blue);
  font-size: 12px;
  font-weight: 600;
}

.entry-age {
  padding: 3px 8px;
  border-radius: 8px;
  background: #f4f5f8;
  color: var(--muted);
  font-size: 12px;
}

.tag-auto {
  padding: 3px 8px;
  border-radius: 8px;
  background: var(--gold-soft);
  color: #946b25;
  font-size: 12px;
}

.entry-name {
  font-size: 19px;
  font-weight: 700;
  margin-bottom: 6px;
}

.entry-meta {
  color: var(--muted);
  font-size: 12px;
  line-height: 1.8;
  word-break: break-all;
}

.entry-slot {
  flex: none;
  width: 92px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  text-align: center;
}

.slot-caption {
  font-size: 11px;
  color: var(--muted);
}

.slot-code {
  display: inline-block;
  min-width: 74px;
  padding: 6px 4px;
  border-radius: 14px;
  background: linear-gradient(135deg, #22375d, #355587);
  color: #ffe6ad;
  font-size: 28px;
  font-weight: 800;
  letter-spacing: 1px;
  line-height: 1.25;
}

.slot-pending {
  padding: 8px 10px;
  border-radius: 10px;
  background: #f2f4f8;
  color: var(--muted);
  font-size: 13px;
}

.poster-btn {
  border: 1px solid rgba(199, 161, 90, 0.55);
  border-radius: 999px;
  padding: 5px 10px;
  background: #fff;
  color: #8a6628;
  font-size: 11px;
  cursor: pointer;
}

.poster-btn:disabled {
  opacity: 0.6;
}

.clear-btn {
  margin-top: 4px;
  color: var(--muted);
}

.privacy-foot {
  margin: 22px 6px 0;
  color: #9aa3b5;
  font-size: 11px;
  line-height: 1.7;
  text-align: center;
}

.modal-panel h3 {
  margin: 0 0 6px;
  font-size: 18px;
  text-align: center;
}

.modal-desc {
  margin: 0 0 16px;
  color: var(--muted);
  font-size: 13px;
  text-align: center;
}

.choice-list {
  display: grid;
  gap: 10px;
  margin-bottom: 12px;
}

.choice-btn {
  width: 100%;
  border: 1px solid rgba(45, 74, 122, 0.22);
  border-radius: 14px;
  padding: 14px;
  background: #f7f9fd;
  color: var(--ink);
  font-size: 16px;
  font-weight: 600;
  cursor: pointer;
}

.choice-btn:active {
  background: #edf2fa;
}

.poster-mask {
  align-items: center;
}

.poster-panel {
  width: 100%;
  max-width: 360px;
  max-height: 92vh;
  overflow-y: auto;
  background: #101a2d;
  border-radius: 20px;
  padding: 14px;
  text-align: center;
}

.poster-img {
  display: block;
  width: 100%;
  border-radius: 14px;
}

.poster-tip {
  margin: 10px 0 12px;
  color: rgba(255, 255, 255, 0.78);
  font-size: 12px;
}

.poster-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.poster-save {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  text-decoration: none;
  padding: 12px 10px;
  font-size: 14px;
}
</style>
