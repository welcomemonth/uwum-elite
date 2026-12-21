<script setup lang="ts">
import type {
  lotteryv1_H5LotteryChoice,
  lotteryv1_H5LotteryDrawResponse,
  lotteryv1_H5LotteryEntry,
  lotteryv1_H5LotteryMetaResponse
} from "@/services";
import { computed, onBeforeUnmount, onMounted, reactive, ref } from "vue";
import { useRoute } from "vue-router";
import { ApiError, lotteryAuthStartUrl, services } from "@/services";
import { generateLotteryPoster } from "@/utils/lotteryPoster";
import { setupWechatShare } from "@/utils/wechatShare";

defineOptions({ name: "LotteryH5" });

const route = useRoute();
const token = computed(() => String(route.params.token || "").trim());

const meta = ref<lotteryv1_H5LotteryMetaResponse | null>(null);
const loading = ref(true);
const errorMessage = ref("");
const authError = ref(false);
const currentTime = ref(Date.now());
let serverOffset = 0;
let clockTimer: number | undefined;

const activeTab = ref<"draw" | "query">("draw");
const identity = reactive({ name: "", idCard: "" });
const queryIdCard = ref("");
const submitting = ref(false);
const errorText = ref("");
const resultEntries = ref<lotteryv1_H5LotteryEntry[]>([]);
const resultStatus = ref("");
const resultMessage = ref("");
const showGenreSheet = ref(false);
const choices = ref<lotteryv1_H5LotteryChoice[]>([]);
const toastMessage = ref("");
let toastTimer: number | undefined;

const posterImage = ref("");
const posterLoading = ref(false);

const storageKey = computed(() => `uwum:lottery:${token.value}:identity`);
const authAttemptKey = computed(
  () => `uwum:lottery:${token.value}:auth_attempted`
);

const statusNow = computed<"not_started" | "ongoing" | "ended">(() => {
  const m = meta.value;
  if (!m) return "ongoing";
  const startTs = m.startAt ? Date.parse(m.startAt) : Number.NaN;
  const endTs = m.endAt ? Date.parse(m.endAt) : Number.NaN;
  if (Number.isFinite(startTs) && currentTime.value < startTs)
    return "not_started";
  if (Number.isFinite(endTs) && currentTime.value >= endTs) return "ended";
  return "ongoing";
});

const statusLabel = computed(() => {
  switch (statusNow.value) {
    case "not_started":
      return "未开始";
    case "ended":
      return "已截止";
    default:
      return "进行中";
  }
});

const statusTagClass = computed(() => {
  switch (statusNow.value) {
    case "not_started":
      return "uw-tag--soft";
    case "ended":
      return "uw-tag--muted";
    default:
      return "uw-tag--purple";
  }
});

const countdownText = computed(() => {
  const m = meta.value;
  if (!m) return "";
  const target =
    statusNow.value === "not_started"
      ? m.startAt
      : statusNow.value === "ongoing"
        ? m.endAt
        : null;
  if (!target) return "";
  const targetTs = Date.parse(target);
  if (!Number.isFinite(targetTs)) return "";
  const diff = targetTs - currentTime.value;
  if (diff <= 0) return "";
  const totalSeconds = Math.floor(diff / 1000);
  const days = Math.floor(totalSeconds / 86400);
  const hours = Math.floor((totalSeconds % 86400) / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (days > 0) return `${days}天 ${pad(hours)}:${pad(minutes)}:${pad(seconds)}`;
  return `${pad(hours)}:${pad(minutes)}:${pad(seconds)}`;
});

const countdownLabel = computed(() => {
  if (!countdownText.value) return "";
  return statusNow.value === "not_started" ? "距开始" : "距截止";
});

const canSubmit = computed(
  () => !submitting.value && statusNow.value !== "not_started"
);

function showToast(message: string) {
  toastMessage.value = message;
  if (toastTimer) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toastMessage.value = "";
  }, 2600);
}

function errorTextOf(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message || fallback;
  return fallback;
}

function slotText(entry?: lotteryv1_H5LotteryEntry | null): string {
  if (!entry?.slot?.letter || entry.slot.no === undefined) return "";
  return `${entry.slot.letter}${entry.slot.no}`;
}

function formatDateTime(value?: string | null): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getMonth() + 1}月${date.getDate()}日 ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function persistIdentity() {
  try {
    localStorage.setItem(
      storageKey.value,
      JSON.stringify({
        name: identity.name.trim(),
        idCard: (identity.idCard || queryIdCard.value).trim()
      })
    );
  } catch {
    // localStorage 不可用时忽略
  }
}

function restoreIdentity() {
  try {
    const raw = localStorage.getItem(storageKey.value);
    if (!raw) return;
    const saved = JSON.parse(raw) as { name?: string; idCard?: string };
    if (typeof saved.name === "string") identity.name = saved.name;
    if (typeof saved.idCard === "string") {
      identity.idCard = saved.idCard;
      queryIdCard.value = saved.idCard;
    }
  } catch {
    // 忽略损坏的本地缓存
  }
}

function clearIdentity() {
  try {
    localStorage.removeItem(storageKey.value);
  } catch {
    // ignore
  }
  identity.name = "";
  identity.idCard = "";
  queryIdCard.value = "";
  resultEntries.value = [];
  resultStatus.value = "";
  resultMessage.value = "";
  errorText.value = "";
  showGenreSheet.value = false;
  posterImage.value = "";
  showToast("已清除本机记住的信息");
}

function beginAuth(force: boolean) {
  if (!token.value) return;
  if (!force && sessionStorage.getItem(authAttemptKey.value)) {
    authError.value = true;
    loading.value = false;
    return;
  }
  sessionStorage.setItem(authAttemptKey.value, "1");
  window.location.href = lotteryAuthStartUrl(token.value);
}

function retryAuth() {
  authError.value = false;
  errorMessage.value = "";
  loading.value = true;
  beginAuth(true);
}

async function loadMeta() {
  loading.value = true;
  errorMessage.value = "";
  authError.value = false;
  try {
    const res = await services.lottery.GetH5LotteryMeta({
      token: token.value
    });
    meta.value = res;
    const serverTs = res.serverTime ? Date.parse(res.serverTime) : Number.NaN;
    serverOffset = Number.isFinite(serverTs) ? serverTs - Date.now() : 0;
    currentTime.value = Date.now() + serverOffset;
    if (res.eventName) document.title = `${res.eventName} · 抽签`;
    if (res.disabled) {
      loading.value = false;
      return;
    }
    if (!res.authorized) {
      const authFailed =
        new URLSearchParams(window.location.search).get("auth_error") === "1";
      if (authFailed) {
        authError.value = true;
        loading.value = false;
        return;
      }
      beginAuth(false);
      return;
    }
    sessionStorage.removeItem(authAttemptKey.value);
    restoreIdentity();
    loading.value = false;
    if (queryIdCard.value) {
      await submitQuery(true);
    }
  } catch (error) {
    loading.value = false;
    if (error instanceof ApiError && error.status === 404) {
      errorMessage.value = "抽签链接不存在或已失效，请联系赛事组委会。";
    } else {
      errorMessage.value = errorTextOf(error, "页面加载失败，请稍后重试。");
    }
  }
}

async function submitDraw(genre = "") {
  errorText.value = "";
  const name = identity.name.trim();
  const idCard = identity.idCard.trim();
  if (!name) {
    errorText.value = "请输入选手姓名";
    return;
  }
  if (!idCard) {
    errorText.value = "请输入证件号";
    return;
  }
  if (!canSubmit.value) return;
  submitting.value = true;
  try {
    const res = await services.lottery.DrawH5Lottery({
      token: token.value,
      name,
      idCard,
      genre
    });
    queryIdCard.value = idCard;
    if (res.status === "choose_genre") {
      choices.value = res.choices ?? [];
      resultEntries.value = res.entries ?? [];
      resultStatus.value = res.status;
      resultMessage.value = "该选手报名了多个舞种，请选择要抽取的舞种";
      showGenreSheet.value = true;
      return;
    }
    applyDrawResult(res);
    persistIdentity();
  } catch (error) {
    errorText.value = errorTextOf(error, "抽签失败，请稍后重试");
  } finally {
    submitting.value = false;
  }
}

function applyDrawResult(res: lotteryv1_H5LotteryDrawResponse) {
  resultEntries.value = res.entries ?? [];
  resultStatus.value = res.status || "";
  const drawnEntry = resultEntries.value.find(item => item.drawn);
  if (res.status === "drawn") {
    resultMessage.value = "抽签成功，请保存您的出场顺序";
    if (drawnEntry) showToast(`抽签成功：${slotText(drawnEntry)}`);
  } else if (res.status === "already_drawn") {
    resultMessage.value = drawnEntry?.drawnAt
      ? `已于 ${formatDateTime(drawnEntry.drawnAt)} 完成抽签`
      : "已完成抽签，无需重复抽取";
  }
}

function chooseGenre(choice: lotteryv1_H5LotteryChoice) {
  showGenreSheet.value = false;
  submitDraw(choice.key || "");
}

async function submitQuery(silent = false) {
  errorText.value = "";
  const idCard = queryIdCard.value.trim();
  if (!idCard) {
    if (!silent) errorText.value = "请输入证件号";
    return;
  }
  submitting.value = true;
  try {
    const res = await services.lottery.QueryH5Lottery({
      token: token.value,
      idCard
    });
    const entries = res.entries ?? [];
    resultEntries.value = entries;
    const first = entries[0];
    if (first?.name) {
      identity.name = first.name;
      identity.idCard = idCard;
      persistIdentity();
    }
    const drawnEntry = entries.find(item => item.drawn);
    if (drawnEntry) {
      resultStatus.value = "already_drawn";
      resultMessage.value = drawnEntry.drawnAt
        ? `已于 ${formatDateTime(drawnEntry.drawnAt)} 完成抽签`
        : "已完成抽签";
    } else {
      resultStatus.value = "";
      resultMessage.value = "已查询到报名信息，尚未抽签";
    }
  } catch (error) {
    resultEntries.value = [];
    resultStatus.value = "";
    resultMessage.value = "";
    if (!silent) errorText.value = errorTextOf(error, "查询失败，请稍后重试");
  } finally {
    submitting.value = false;
  }
}

async function openPoster(entry: lotteryv1_H5LotteryEntry) {
  if (!entry.drawn || !entry.slot || !meta.value) return;
  posterLoading.value = true;
  try {
    posterImage.value = await generateLotteryPoster({
      eventName: meta.value.eventName || "",
      name: entry.name || "",
      genreLabel: entry.genreLabel || "",
      ageGroup: entry.ageGroup || "",
      slot: slotText(entry),
      drawnAt: formatDateTime(entry.drawnAt),
      autoDrawn: entry.autoDrawn ?? false
    });
  } catch (error) {
    showToast(error instanceof Error ? error.message : "生成图片失败");
  } finally {
    posterLoading.value = false;
  }
}

onMounted(() => {
  clockTimer = window.setInterval(() => {
    currentTime.value = Date.now() + serverOffset;
  }, 1000);
  loadMeta();
  void setupWechatShare(token.value);
});

onBeforeUnmount(() => {
  if (clockTimer) window.clearInterval(clockTimer);
  if (toastTimer) window.clearTimeout(toastTimer);
});
</script>

<template>
  <div class="uw-page lottery-page">
    <div class="uw-shell">
      <header class="page-top">
        <span class="uw-brand">
          <span class="uw-brand-mark">优</span>
          优舞盟 · 抽签
        </span>
      </header>

      <div v-if="loading" class="uw-state">
        <div class="uw-spinner" />
        <p>正在加载抽签信息…</p>
      </div>

      <div v-else-if="errorMessage" class="uw-state">
        <div class="uw-state-icon">!</div>
        <h1>无法打开抽签页面</h1>
        <p>{{ errorMessage }}</p>
        <button class="uw-btn uw-btn--primary" type="button" @click="loadMeta">
          重新加载
        </button>
      </div>

      <div v-else-if="authError" class="uw-state">
        <span class="uw-tag uw-tag--purple auth-badge">微信授权</span>
        <h1>需要完成微信授权</h1>
        <p>
          为记录抽签操作身份，请通过微信内置浏览器打开链接并允许获取昵称与头像；授权
          7 天内有效。
        </p>
        <button class="uw-btn uw-btn--primary" type="button" @click="retryAuth">
          重新授权
        </button>
        <p class="auth-tip">
          授权信息仅用于抽签身份追溯，不会在抽签页公开展示。
        </p>
      </div>

      <div v-else-if="meta && meta.disabled" class="uw-state">
        <div class="uw-state-icon">停</div>
        <h1>抽签链接已停用</h1>
        <p>本场抽签链接已停用，如有疑问请联系赛事组委会。</p>
      </div>

      <div v-else-if="meta" class="lottery-layout">
        <section class="hero">
          <div class="hero-top">
            <p class="uw-kicker">LOTTERY · 抽签</p>
            <span class="uw-tag" :class="statusTagClass">{{ statusLabel }}</span>
          </div>
          <h1 class="hero-title">{{ meta.eventName }}</h1>

          <div v-if="countdownText" class="countdown">
            <span class="countdown-label">{{ countdownLabel }}</span>
            <strong class="countdown-value">{{ countdownText }}</strong>
          </div>

          <div
            v-if="meta.competitionTime || meta.competitionVenue"
            class="hero-info"
          >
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
            <span
              v-for="g in meta.genres || []"
              :key="g.key || g.label"
              class="uw-tag genre-tag"
            >
              {{ g.label }}
            </span>
          </div>
        </section>

        <div class="lottery-main">
          <section class="uw-card panel">
            <div class="tabs" role="tablist" aria-label="抽签操作">
              <button
                type="button"
                role="tab"
                class="tab"
                :class="{ active: activeTab === 'draw' }"
                :aria-selected="activeTab === 'draw'"
                @click="activeTab = 'draw'"
              >
                我要抽签
              </button>
              <button
                type="button"
                role="tab"
                class="tab"
                :class="{ active: activeTab === 'query' }"
                :aria-selected="activeTab === 'query'"
                @click="activeTab = 'query'"
              >
                查询结果
              </button>
            </div>

            <div v-if="activeTab === 'draw'" class="form-area">
              <p v-if="statusNow === 'not_started'" class="uw-notice">
                抽签尚未开始，开始后即可抽取。开始时间：{{
                  formatDateTime(meta.startAt)
                }}
              </p>
              <p v-else-if="statusNow === 'ended'" class="uw-notice">
                抽签已截止，未抽取的选手已由系统自动分配，请切换到「查询结果」查看。
              </p>
              <div class="uw-field">
                <label class="uw-label" for="lottery-name">
                  选手姓名<span class="uw-req">*</span>
                </label>
                <input
                  id="lottery-name"
                  v-model="identity.name"
                  class="uw-input"
                  type="text"
                  placeholder="请输入报名时填写的姓名"
                  autocomplete="name"
                  maxlength="40"
                />
              </div>
              <div class="uw-field">
                <label class="uw-label" for="lottery-id-card">
                  证件号<span class="uw-req">*</span>
                </label>
                <input
                  id="lottery-id-card"
                  v-model="identity.idCard"
                  class="uw-input"
                  type="text"
                  placeholder="请输入身份证号或护照号"
                  autocomplete="off"
                  maxlength="40"
                />
              </div>
              <p class="uw-hint">
                同一选手报名多个舞种时，系统会提示选择舞种后抽取。
              </p>
              <button
                class="uw-btn uw-btn--primary uw-btn--block"
                type="button"
                :disabled="!canSubmit"
                @click="submitDraw('')"
              >
                {{ submitting ? "抽签中…" : "立即抽签" }}
              </button>
            </div>

            <div v-else class="form-area">
              <div class="uw-field">
                <label class="uw-label" for="lottery-query-id-card">
                  证件号<span class="uw-req">*</span>
                </label>
                <input
                  id="lottery-query-id-card"
                  v-model="queryIdCard"
                  class="uw-input"
                  type="text"
                  placeholder="请输入身份证号或护照号查询全部记录"
                  autocomplete="off"
                  maxlength="40"
                />
              </div>
              <button
                class="uw-btn uw-btn--primary uw-btn--block"
                type="button"
                :disabled="submitting"
                @click="submitQuery()"
              >
                {{ submitting ? "查询中…" : "查询抽签结果" }}
              </button>
            </div>

            <div v-if="errorText" class="uw-error error-banner">
              {{ errorText }}
            </div>
          </section>

          <section v-if="resultEntries.length" class="result-section">
            <div class="result-head">
              <div>
                <h2>抽签结果</h2>
                <p v-if="resultMessage">{{ resultMessage }}</p>
              </div>
              <button
                type="button"
                class="uw-link-btn"
                @click="clearIdentity"
              >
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
                  <span class="uw-tag uw-tag--yellow">{{
                    entry.genreLabel
                  }}</span>
                  <span class="uw-tag uw-tag--muted">{{ entry.ageGroup }}</span>
                  <span v-if="entry.autoDrawn" class="uw-tag uw-tag--soft">
                    系统自动分配
                  </span>
                </div>
                <div class="entry-name">{{ entry.name }}</div>
                <div v-if="entry.drawnAt" class="entry-meta">
                  抽签时间：{{ formatDateTime(entry.drawnAt) }}
                </div>
              </div>
              <div class="entry-slot">
                <span class="slot-caption">出场顺序</span>
                <template v-if="entry.drawn && entry.slot">
                  <span class="slot-code">{{ slotText(entry) }}</span>
                  <button
                    type="button"
                    class="uw-btn uw-btn--secondary uw-btn--sm"
                    :disabled="posterLoading"
                    @click="openPoster(entry)"
                  >
                    保存图片
                  </button>
                </template>
                <template v-else>
                  <span class="slot-pending">待抽签</span>
                </template>
              </div>
            </div>

            <button
              type="button"
              class="uw-btn uw-btn--secondary uw-btn--block clear-btn"
              @click="clearIdentity"
            >
              不是我，清除本机记住的信息
            </button>
          </section>

          <p class="uw-foot">
            抽签将记录操作人的微信身份（openid / 昵称 / 头像），仅用于身份追溯；请勿转发专属链接。
          </p>
        </div>
      </div>
    </div>

    <!-- 舞种选择 -->
    <div
      v-if="showGenreSheet"
      class="uw-modal-mask"
      @click.self="showGenreSheet = false"
    >
      <div class="uw-modal-panel" role="dialog" aria-modal="true">
        <h3 class="modal-title">请选择抽签舞种</h3>
        <p class="modal-desc">
          该选手报名了多个舞种，请选择本次要抽取的舞种：
        </p>
        <div class="choice-list">
          <button
            v-for="choice in choices"
            :key="choice.key || choice.label || ''"
            type="button"
            class="uw-btn uw-btn--secondary uw-btn--block"
            @click="chooseGenre(choice)"
          >
            {{ choice.label }}
          </button>
        </div>
        <button
          type="button"
          class="uw-btn uw-btn--block"
          @click="showGenreSheet = false"
        >
          取消
        </button>
      </div>
    </div>

    <!-- 结果图片 -->
    <div
      v-if="posterImage"
      class="uw-modal-mask"
      @click.self="posterImage = ''"
    >
      <div class="uw-modal-panel poster-panel" role="dialog" aria-modal="true">
        <img :src="posterImage" alt="抽签结果图片" class="poster-img" />
        <p class="poster-tip">长按图片保存到相册，或点击下方按钮保存</p>
        <div class="poster-actions">
          <a
            :href="posterImage"
            download="抽签结果.png"
            class="uw-btn uw-btn--primary"
          >
            保存图片
          </a>
          <button
            type="button"
            class="uw-btn uw-btn--secondary"
            @click="posterImage = ''"
          >
            关闭
          </button>
        </div>
      </div>
    </div>

    <div v-if="toastMessage" class="uw-toast" role="status">
      {{ toastMessage }}
    </div>
  </div>
</template>

<style scoped>
.page-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 16px;
}

.auth-badge {
  margin-bottom: 12px;
}

.auth-tip {
  margin-top: 16px;
  font-size: 12px;
  color: var(--uw-muted);
}

.lottery-layout {
  display: grid;
  gap: 16px;
  align-items: start;
}

@media (min-width: 900px) {
  .lottery-layout {
    grid-template-columns: 340px minmax(0, 1fr);
    gap: 24px;
  }
}

@media (min-width: 1200px) {
  .lottery-layout {
    grid-template-columns: 380px minmax(0, 1fr);
  }
}

.hero {
  padding: 20px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  color: var(--uw-ink);
}

@media (min-width: 768px) {
  .hero {
    padding: 24px;
  }
}

@media (min-width: 900px) {
  .hero {
    position: sticky;
    top: 24px;
  }
}

.hero-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}

.hero-top .uw-kicker {
  color: rgba(18, 18, 23, 0.65);
}

.hero-title {
  margin: 0 0 16px;
  font-size: 26px;
  font-weight: 800;
  line-height: 1.25;
  word-break: break-word;
}

@media (min-width: 768px) {
  .hero-title {
    font-size: 32px;
  }
}

.countdown {
  display: inline-flex;
  align-items: baseline;
  gap: 10px;
  margin-bottom: 16px;
  padding: 10px 14px;
  background: var(--uw-ink);
  color: var(--uw-yellow);
}

.countdown-label {
  color: rgba(255, 255, 255, 0.72);
  font-size: 12px;
  font-weight: 700;
}

.countdown-value {
  font-size: 18px;
  font-variant-numeric: tabular-nums;
  letter-spacing: 1px;
  line-height: 1.2;
}

.hero-info {
  display: grid;
  gap: 8px;
  margin-bottom: 14px;
  padding-top: 14px;
  border-top: 2px solid var(--uw-ink);
}

.info-line {
  display: flex;
  gap: 10px;
  font-size: 14px;
  line-height: 1.6;
}

.info-label {
  flex: none;
  color: rgba(18, 18, 23, 0.65);
  font-weight: 700;
}

.info-value {
  font-weight: 600;
  word-break: break-all;
}

.genre-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.genre-tag {
  background: var(--uw-white);
}

.lottery-main {
  display: grid;
  gap: 16px;
  min-width: 0;
}

.panel {
  display: grid;
  gap: 18px;
}

.tabs {
  display: grid;
  grid-template-columns: 1fr 1fr;
  border: 2px solid var(--uw-ink);
  background: var(--uw-white);
}

.tab {
  min-height: 46px;
  padding: 8px 12px;
  border: 0;
  background: transparent;
  color: var(--uw-muted);
  font-family: inherit;
  font-size: 15px;
  font-weight: 700;
  cursor: pointer;
  transition:
    background-color 0.15s ease,
    color 0.15s ease;
}

.tab + .tab {
  border-left: 2px solid var(--uw-ink);
}

.tab.active {
  background: var(--uw-yellow);
  color: var(--uw-ink);
}

.tab:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: -3px;
}

.form-area {
  display: grid;
  gap: 16px;
}

.error-banner {
  margin-top: 4px;
}

.result-section {
  display: grid;
  gap: 12px;
}

.result-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.result-head h2 {
  margin: 0 0 4px;
  font-size: 20px;
  font-weight: 800;
  line-height: 1.3;
}

.result-head p {
  margin: 0;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.5;
}

.entry-card {
  display: flex;
  justify-content: space-between;
  align-items: stretch;
  gap: 14px;
  padding: 16px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-card);
}

.entry-card.is-drawn {
  border-left-width: 8px;
  border-left-color: var(--uw-purple);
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

.entry-name {
  margin-bottom: 6px;
  font-size: 20px;
  font-weight: 800;
  line-height: 1.3;
  word-break: break-word;
}

.entry-meta {
  color: var(--uw-muted);
  font-size: 12px;
  line-height: 1.6;
  word-break: break-all;
}

.entry-slot {
  flex: none;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-width: 96px;
  text-align: center;
}

.slot-caption {
  color: var(--uw-muted);
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 1px;
}

.slot-code {
  display: inline-block;
  min-width: 80px;
  padding: 6px 10px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  color: var(--uw-ink);
  font-size: 30px;
  font-weight: 800;
  letter-spacing: 1px;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}

.slot-pending {
  padding: 8px 12px;
  border: 1px dashed rgba(18, 18, 23, 0.35);
  color: var(--uw-muted);
  font-size: 13px;
  font-weight: 700;
}

.clear-btn {
  margin-top: 4px;
}

.modal-title {
  margin: 0 0 8px;
  font-size: 20px;
  font-weight: 800;
  line-height: 1.3;
  text-align: center;
}

.modal-desc {
  margin: 0 0 16px;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.6;
  text-align: center;
}

.choice-list {
  display: grid;
  gap: 10px;
  margin-bottom: 12px;
}

.poster-panel {
  max-width: 400px;
}

.poster-img {
  display: block;
  width: 100%;
  border: 2px solid var(--uw-ink);
}

.poster-tip {
  margin: 12px 0;
  color: var(--uw-muted);
  font-size: 12px;
  line-height: 1.5;
  text-align: center;
}

.poster-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
</style>
