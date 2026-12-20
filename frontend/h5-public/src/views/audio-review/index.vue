<script setup lang="ts">
import type { audioreviewv1_H5AudioReviewEntry } from '@/services'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { services } from '@/services'
import { ApiError, apiAssetUrl } from '@/utils/http'

defineOptions({ name: 'AudioReviewH5' })

const route = useRoute()
const token = computed(() => String(route.params.token || '').trim())

const eventName = ref('')
const entries = ref<audioreviewv1_H5AudioReviewEntry[]>([])
const keyword = ref('')
const loading = ref(true)
const keywordLoading = ref(false)
const errorMessage = ref('')

const audioRef = ref<HTMLAudioElement | null>(null)
const currentIndex = ref(-1)
const isPlaying = ref(false)
const currentTime = ref(0)
const duration = ref(0)
const seeking = ref(false)
const playbackRate = ref(1)
const audioError = ref('')
let searchTimer: number | undefined

const entryCountText = computed(() => `共 ${entries.value.length} 条音频`)

function errorTextOf(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    if (error.reason === 'AUDIO_REVIEW_LINK_DISABLED') return '音频核对链接已停用，请联系赛事组委会。'
    if (error.status === 404) return '音频核对链接不存在或已失效，请联系赛事组委会。'
    return error.message || fallback
  }
  return fallback
}

function formatTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '00:00'
  const total = Math.floor(seconds)
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

function formatDateTime(value?: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getMonth() + 1}月${date.getDate()}日 ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function stopAudio() {
  const el = audioRef.value
  if (el) {
    el.pause()
    el.removeAttribute('src')
    el.load()
  }
  currentIndex.value = -1
  isPlaying.value = false
  currentTime.value = 0
  duration.value = 0
  audioError.value = ''
}

async function loadList(silent = false) {
  if (!silent) {
    loading.value = true
  } else {
    keywordLoading.value = true
  }
  errorMessage.value = ''
  try {
    const res = await services.audioReview.GetH5AudioReview({ token: token.value, keyword: keyword.value.trim() })
    eventName.value = res.eventName || ''
    entries.value = res.entries || []
    if (eventName.value) document.title = `${eventName.value} · 音频核对`
    stopAudio()
  } catch (error) {
    entries.value = []
    errorMessage.value = errorTextOf(error, '音频列表加载失败，请稍后重试。')
    stopAudio()
  } finally {
    loading.value = false
    keywordLoading.value = false
  }
}

function togglePlay(index: number) {
  const el = audioRef.value
  const entry = entries.value[index]
  if (!el || !entry) return
  if (currentIndex.value === index) {
    if (el.paused) {
      if (el.ended || currentTime.value >= duration.value - 0.1) {
        el.currentTime = 0
      }
      void el.play().catch(() => {
        audioError.value = '播放失败，请点击重试'
      })
    } else {
      el.pause()
    }
    return
  }
  audioError.value = ''
  currentIndex.value = index
  currentTime.value = 0
  duration.value = 0
  el.src = apiAssetUrl(entry.audioUrl || '')
  el.playbackRate = playbackRate.value
  el.load()
  void el.play().catch(() => {
    audioError.value = '播放失败，请点击播放按钮重试'
  })
}

function jumpAudio(index: number, delta: number) {
  const el = audioRef.value
  if (!el || currentIndex.value !== index) return
  const next = Math.min(Math.max((el.currentTime || 0) + delta, 0), el.duration || 0)
  el.currentTime = next
  currentTime.value = next
}

function onSeek(index: number, event: Event) {
  const el = audioRef.value
  if (!el || currentIndex.value !== index || !duration.value) return
  const value = Number((event.target as HTMLInputElement).value)
  el.currentTime = value
  currentTime.value = value
}

function cycleRate() {
  const rates = [1, 1.25, 1.5, 0.8]
  const idx = rates.indexOf(playbackRate.value)
  playbackRate.value = rates[(idx + 1) % rates.length]
  if (audioRef.value) audioRef.value.playbackRate = playbackRate.value
}

function onTimeUpdate() {
  if (!seeking.value && audioRef.value) currentTime.value = audioRef.value.currentTime || 0
}

function onLoadedMetadata() {
  if (audioRef.value) duration.value = Number.isFinite(audioRef.value.duration) ? audioRef.value.duration : 0
}

function onEnded() {
  isPlaying.value = false
  if (audioRef.value) audioRef.value.currentTime = 0
  currentTime.value = 0
  if (audioRef.value && currentIndex.value >= 0) audioRef.value.pause()
}

function onAudioError() {
  if (currentIndex.value >= 0) audioError.value = '音频加载失败，请稍后重试'
  isPlaying.value = false
}

watch(keyword, () => {
  if (searchTimer) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => {
    loadList(true)
  }, 280)
})

onMounted(() => {
  loadList()
})

onBeforeUnmount(() => {
  if (searchTimer) window.clearTimeout(searchTimer)
  stopAudio()
})
</script>

<template>
  <div class="h5-page audio-review-page">
    <section class="audio-header">
      <div class="audio-top">
        <span class="audio-brand">优舞盟 · 音频核对</span>
        <span class="audio-count">{{ entryCountText }}</span>
      </div>
      <h1>{{ eventName || '音频核对' }}</h1>
      <p class="audio-sub">请核对选手姓名与舞蹈音频是否匹配，如发现问题请联系赛事组委会。</p>
      <div class="search-box">
        <svg class="search-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
          <circle cx="11" cy="11" r="7" />
          <path d="m20 20-3.2-3.2" stroke-linecap="round" />
        </svg>
        <input
          v-model="keyword"
          class="search-input"
          type="search"
          placeholder="搜索选手姓名 / 剧目 / 文件名"
          autocomplete="off"
        >
        <button v-if="keyword" type="button" class="search-clear" @click="keyword = ''">
          清空
        </button>
      </div>
    </section>

    <div v-if="loading" class="loading-card">
      <div class="spinner" />
      <p>正在加载音频列表…</p>
    </div>

    <div v-else-if="errorMessage" class="empty-card">
      <div class="empty-icon">♪</div>
      <h1>无法打开音频核对页面</h1>
      <p>{{ errorMessage }}</p>
      <button class="primary-btn" type="button" @click="loadList()">
        重新加载
      </button>
    </div>

    <template v-else>
      <div v-if="keywordLoading" class="search-loading">正在搜索…</div>

      <div v-if="!entries.length" class="empty-card list-empty">
        <div class="empty-icon">♪</div>
        <h1>{{ keyword ? '未找到匹配的音频' : '暂无可核对的音频' }}</h1>
        <p>{{ keyword ? '请更换关键词重试，或清空搜索查看全部音频。' : '请等待组委会上传音频后再来核对。' }}</p>
        <button v-if="keyword" type="button" class="ghost-btn" @click="keyword = ''">
          查看全部音频
        </button>
      </div>

      <section v-else class="audio-list">
        <article
          v-for="(entry, index) in entries"
          :key="`${entry.audioUrl}-${index}`"
          class="audio-card"
          :class="{ active: currentIndex === index }"
        >
          <div class="audio-row">
            <div class="audio-index">{{ index + 1 }}</div>
            <div class="audio-info">
              <div class="audio-player-name">
                {{ entry.playerName || '未填写姓名' }}
                <span v-if="entry.programName" class="audio-program">{{ entry.programName }}</span>
              </div>
              <div class="audio-meta">
                <span v-if="entry.originalFilename">{{ entry.originalFilename }}</span>
                <span v-if="entry.originalFilename && entry.updatedAt"> · </span>
                <span v-if="entry.updatedAt">{{ formatDateTime(entry.updatedAt) }}</span>
              </div>
            </div>
            <button
              type="button"
              class="play-circle"
              :class="{ playing: currentIndex === index && isPlaying }"
              :aria-label="currentIndex === index && isPlaying ? '暂停' : '播放'"
              @click="togglePlay(index)"
            >
              <svg v-if="currentIndex === index && isPlaying" viewBox="0 0 24 24" fill="currentColor">
                <rect x="6" y="5" width="4" height="14" rx="1" />
                <rect x="14" y="5" width="4" height="14" rx="1" />
              </svg>
              <svg v-else viewBox="0 0 24 24" fill="currentColor">
                <path d="M7 5.4v13.2c0 .8.9 1.3 1.6.8l9.5-6.6a1 1 0 0 0 0-1.6L8.6 4.6A1 1 0 0 0 7 5.4Z" />
              </svg>
            </button>
          </div>

          <div v-if="currentIndex === index" class="player-panel">
            <div class="progress-row">
              <span class="time-text">{{ formatTime(currentTime) }}</span>
              <input
                class="progress-range"
                type="range"
                min="0"
                :max="duration || 0"
                step="0.1"
                :value="currentTime"
                :style="{ '--progress': `${duration ? Math.min(100, (currentTime / duration) * 100) : 0}%` }"
                @mousedown="seeking = true"
                @touchstart="seeking = true"
                @input="onSeek(index, $event)"
                @change="seeking = false"
                @mouseup="seeking = false"
                @touchend="seeking = false"
              >
              <span class="time-text">{{ formatTime(duration) }}</span>
            </div>
            <div class="player-controls">
              <button type="button" class="ctrl-btn" @click="jumpAudio(index, -10)">
                后退10s
              </button>
              <button type="button" class="ctrl-btn main" @click="togglePlay(index)">
                {{ isPlaying ? '暂停' : '播放' }}
              </button>
              <button type="button" class="ctrl-btn" @click="jumpAudio(index, 10)">
                前进10s
              </button>
              <button type="button" class="ctrl-btn rate" @click="cycleRate">
                {{ playbackRate }}x
              </button>
            </div>
            <p v-if="audioError" class="audio-error">{{ audioError }}</p>
          </div>
        </article>
      </section>

      <p class="audio-foot">
        建议佩戴耳机在安静环境下核对；音频版权归赛事组委会所有，请勿外传。
      </p>
    </template>

    <audio
      ref="audioRef"
      preload="metadata"
      playsinline
      class="native-audio"
      @play="isPlaying = true"
      @pause="isPlaying = false"
      @timeupdate="onTimeUpdate"
      @loadedmetadata="onLoadedMetadata"
      @ended="onEnded"
      @error="onAudioError"
    />
  </div>
</template>

<style scoped>
.audio-review-page {
  padding-top: 16px;
}

.audio-header {
  position: relative;
  overflow: hidden;
  border-radius: 22px;
  padding: 20px 18px 18px;
  color: #fff;
  background: linear-gradient(135deg, #14233c 0%, #25426f 60%, #a98854 100%);
  box-shadow: 0 16px 38px rgba(23, 36, 61, 0.24);
}

.audio-header::after {
  content: "";
  position: absolute;
  right: -50px;
  top: -70px;
  width: 180px;
  height: 180px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.08);
}

.audio-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}

.audio-brand {
  font-size: 12px;
  letter-spacing: 2px;
  opacity: 0.8;
}

.audio-count {
  padding: 3px 10px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.16);
  font-size: 12px;
}

.audio-header h1 {
  margin: 0 0 8px;
  font-size: 22px;
  line-height: 1.4;
}

.audio-sub {
  margin: 0 0 16px;
  font-size: 12px;
  line-height: 1.7;
  opacity: 0.78;
}

.search-box {
  position: relative;
  display: flex;
  align-items: center;
  background: #fff;
  border-radius: 14px;
  padding: 0 12px;
  height: 46px;
  box-shadow: 0 8px 18px rgba(0, 0, 0, 0.12);
}

.search-icon {
  width: 18px;
  height: 18px;
  flex: none;
  color: #94a0b5;
  margin-right: 8px;
}

.search-input {
  flex: 1;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--ink);
  font-size: 15px;
  height: 100%;
}

.search-clear {
  border: 0;
  background: #f1f4f9;
  color: var(--muted);
  border-radius: 999px;
  padding: 4px 10px;
  font-size: 12px;
  cursor: pointer;
}

.loading-card {
  margin-top: 22px;
  background: #fff;
  border-radius: 18px;
  padding: 32px 20px;
  text-align: center;
  color: var(--muted);
  font-size: 14px;
  box-shadow: 0 10px 28px rgba(22, 35, 62, 0.06);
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

.list-empty {
  margin-top: 20px;
}

.search-loading {
  margin: 12px 4px 0;
  color: var(--muted);
  font-size: 12px;
  text-align: center;
}

.audio-list {
  margin-top: 16px;
  display: grid;
  gap: 12px;
}

.audio-card {
  background: #fff;
  border: 1px solid var(--line);
  border-radius: 18px;
  padding: 14px;
  box-shadow: 0 8px 22px rgba(22, 35, 62, 0.05);
  transition: border-color 0.2s, box-shadow 0.2s;
}

.audio-card.active {
  border-color: rgba(45, 74, 122, 0.45);
  box-shadow: 0 12px 26px rgba(45, 74, 122, 0.12);
}

.audio-row {
  display: flex;
  align-items: center;
  gap: 12px;
}

.audio-index {
  flex: none;
  width: 28px;
  height: 28px;
  line-height: 28px;
  border-radius: 50%;
  background: #f1f4f9;
  color: var(--muted);
  text-align: center;
  font-size: 12px;
  font-weight: 700;
}

.audio-info {
  flex: 1;
  min-width: 0;
}

.audio-player-name {
  font-size: 16px;
  font-weight: 700;
  color: var(--ink);
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 4px;
}

.audio-program {
  padding: 2px 8px;
  border-radius: 8px;
  background: #eef2f9;
  color: var(--blue);
  font-size: 12px;
  font-weight: 600;
}

.audio-meta {
  color: var(--muted);
  font-size: 12px;
  line-height: 1.5;
  word-break: break-all;
}

.play-circle {
  flex: none;
  width: 44px;
  height: 44px;
  border: 0;
  border-radius: 50%;
  background: linear-gradient(135deg, #22375d, #355587);
  color: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  box-shadow: 0 6px 14px rgba(34, 55, 93, 0.25);
}

.play-circle svg {
  width: 20px;
  height: 20px;
}

.play-circle.playing {
  background: linear-gradient(135deg, #a5834e, #c9a25d);
}

.player-panel {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px dashed var(--line);
}

.progress-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.time-text {
  flex: none;
  min-width: 40px;
  color: var(--muted);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.progress-range {
  flex: 1;
  height: 4px;
  appearance: none;
  -webkit-appearance: none;
  border-radius: 999px;
  background: linear-gradient(to right, #355587 var(--progress, 0%), #e6eaf2 var(--progress, 0%));
  outline: none;
}

.progress-range::-webkit-slider-thumb {
  appearance: none;
  -webkit-appearance: none;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: #fff;
  border: 3px solid #355587;
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.18);
}

.player-controls {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  margin-top: 12px;
}

.ctrl-btn {
  border: 1px solid var(--line);
  border-radius: 999px;
  padding: 7px 12px;
  background: #fff;
  color: var(--ink-soft);
  font-size: 12px;
  cursor: pointer;
}

.ctrl-btn.main {
  border: 0;
  padding: 8px 24px;
  background: linear-gradient(135deg, #22375d, #355587);
  color: #fff;
  font-size: 14px;
  font-weight: 600;
}

.ctrl-btn.rate {
  min-width: 52px;
  color: var(--blue);
  font-weight: 600;
}

.audio-error {
  margin: 10px 0 0;
  color: var(--danger);
  font-size: 12px;
  text-align: center;
}

.audio-foot {
  margin: 22px 6px 0;
  color: #9aa3b5;
  font-size: 11px;
  line-height: 1.7;
  text-align: center;
}

.native-audio {
  display: none;
}
</style>
