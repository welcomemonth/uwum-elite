<script setup lang="ts">
import type { audioreviewv1_H5AudioReviewEntry } from "@/services";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ApiError, apiAssetUrl, services } from "@/services";
import { setupWechatShare } from "@/utils/wechatShare";

defineOptions({ name: "AudioReviewH5" });

const route = useRoute();
const token = computed(() => String(route.params.token || "").trim());

const eventName = ref("");
const entries = ref<audioreviewv1_H5AudioReviewEntry[]>([]);
const keyword = ref("");
const loading = ref(true);
const keywordLoading = ref(false);
const errorMessage = ref("");

const audioRef = ref<HTMLAudioElement | null>(null);
const currentIndex = ref(-1);
const isPlaying = ref(false);
const currentTime = ref(0);
const duration = ref(0);
const seeking = ref(false);
const playbackRate = ref(1);
const audioError = ref("");
let searchTimer: number | undefined;

const entryCountText = computed(() => `共 ${entries.value.length} 条音频`);

function errorTextOf(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    if (error.reason === "AUDIO_REVIEW_LINK_DISABLED")
      return "音频核对链接已停用，请联系赛事组委会。";
    if (error.status === 404)
      return "音频核对链接不存在或已失效，请联系赛事组委会。";
    return error.message || fallback;
  }
  return fallback;
}

function formatTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "00:00";
  const total = Math.floor(seconds);
  const m = Math.floor(total / 60);
  const s = total % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

function formatDateTime(value?: string | null): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getMonth() + 1}月${date.getDate()}日 ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function stopAudio() {
  const el = audioRef.value;
  if (el) {
    el.pause();
    el.removeAttribute("src");
    el.load();
  }
  currentIndex.value = -1;
  isPlaying.value = false;
  currentTime.value = 0;
  duration.value = 0;
  audioError.value = "";
}

async function loadList(silent = false) {
  if (!silent) {
    loading.value = true;
  } else {
    keywordLoading.value = true;
  }
  errorMessage.value = "";
  try {
    const res = await services.audioReview.GetH5AudioReview({
      token: token.value,
      keyword: keyword.value.trim()
    });
    eventName.value = res.eventName || "";
    entries.value = res.entries || [];
    if (eventName.value) document.title = `${eventName.value} · 音频核对`;
    stopAudio();
  } catch (error) {
    entries.value = [];
    errorMessage.value = errorTextOf(error, "音频列表加载失败，请稍后重试。");
    stopAudio();
  } finally {
    loading.value = false;
    keywordLoading.value = false;
  }
}

function togglePlay(index: number) {
  const el = audioRef.value;
  const entry = entries.value[index];
  if (!el || !entry) return;
  if (currentIndex.value === index) {
    if (el.paused) {
      if (el.ended || currentTime.value >= duration.value - 0.1) {
        el.currentTime = 0;
      }
      void el.play().catch(() => {
        audioError.value = "播放失败，请点击重试";
      });
    } else {
      el.pause();
    }
    return;
  }
  audioError.value = "";
  currentIndex.value = index;
  currentTime.value = 0;
  duration.value = 0;
  el.src = apiAssetUrl(entry.audioUrl || "");
  el.playbackRate = playbackRate.value;
  el.load();
  void el.play().catch(() => {
    audioError.value = "播放失败，请点击播放按钮重试";
  });
}

function jumpAudio(index: number, delta: number) {
  const el = audioRef.value;
  if (!el || currentIndex.value !== index) return;
  const next = Math.min(
    Math.max((el.currentTime || 0) + delta, 0),
    el.duration || 0
  );
  el.currentTime = next;
  currentTime.value = next;
}

function onSeek(index: number, event: Event) {
  const el = audioRef.value;
  if (!el || currentIndex.value !== index || !duration.value) return;
  const value = Number((event.target as HTMLInputElement).value);
  el.currentTime = value;
  currentTime.value = value;
}

function cycleRate() {
  const rates = [1, 1.25, 1.5, 0.8];
  const idx = rates.indexOf(playbackRate.value);
  playbackRate.value = rates[(idx + 1) % rates.length];
  if (audioRef.value) audioRef.value.playbackRate = playbackRate.value;
}

function onTimeUpdate() {
  if (!seeking.value && audioRef.value)
    currentTime.value = audioRef.value.currentTime || 0;
}

function onLoadedMetadata() {
  if (audioRef.value)
    duration.value = Number.isFinite(audioRef.value.duration)
      ? audioRef.value.duration
      : 0;
}

function onEnded() {
  isPlaying.value = false;
  if (audioRef.value) audioRef.value.currentTime = 0;
  currentTime.value = 0;
  if (audioRef.value && currentIndex.value >= 0) audioRef.value.pause();
}

function onAudioError() {
  if (currentIndex.value >= 0) audioError.value = "音频加载失败，请稍后重试";
  isPlaying.value = false;
}

watch(keyword, () => {
  if (searchTimer) window.clearTimeout(searchTimer);
  searchTimer = window.setTimeout(() => {
    loadList(true);
  }, 280);
});

onMounted(() => {
  loadList();
  void setupWechatShare(token.value);
});

onBeforeUnmount(() => {
  if (searchTimer) window.clearTimeout(searchTimer);
  stopAudio();
});
</script>

<template>
  <div class="uw-page audio-review-page">
    <div class="uw-shell">
      <header class="page-top">
        <span class="uw-brand">
          <span class="uw-brand-mark">优</span>
          优舞盟 · 音频核对
        </span>
      </header>

      <section class="audio-header">
        <div class="audio-header-main">
          <div class="audio-top">
            <p class="uw-kicker">AUDIO CHECK · 音频核对</p>
            <span class="uw-tag count-tag">{{ entryCountText }}</span>
          </div>
          <h1 class="audio-title">{{ eventName || "音频核对" }}</h1>
          <p class="audio-sub">
            请核对选手姓名与舞蹈音频是否匹配，如发现问题请联系赛事组委会。
          </p>
        </div>

        <div class="search-box">
          <svg
            class="search-icon"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            aria-hidden="true"
          >
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.2-3.2" stroke-linecap="round" />
          </svg>
          <input
            v-model="keyword"
            class="search-input"
            type="search"
            placeholder="搜索选手姓名 / 剧目 / 文件名"
            autocomplete="off"
            aria-label="搜索音频"
          />
          <button
            v-if="keyword"
            type="button"
            class="search-clear"
            @click="keyword = ''"
          >
            清空
          </button>
        </div>
      </section>

      <div v-if="loading" class="uw-state">
        <div class="uw-spinner" />
        <p>正在加载音频列表…</p>
      </div>

      <div v-else-if="errorMessage" class="uw-state">
        <div class="uw-state-icon">♪</div>
        <h1>无法打开音频核对页面</h1>
        <p>{{ errorMessage }}</p>
        <button class="uw-btn uw-btn--primary" type="button" @click="loadList()">
          重新加载
        </button>
      </div>

      <template v-else>
        <div v-if="keywordLoading" class="search-loading">正在搜索…</div>

        <div v-if="!entries.length" class="uw-state list-empty">
          <div class="uw-state-icon">♪</div>
          <h1>{{ keyword ? "未找到匹配的音频" : "暂无可核对的音频" }}</h1>
          <p>
            {{
              keyword
                ? "请更换关键词重试，或清空搜索查看全部音频。"
                : "请等待组委会上传音频后再来核对。"
            }}
          </p>
          <button
            v-if="keyword"
            type="button"
            class="uw-btn uw-btn--secondary"
            @click="keyword = ''"
          >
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
                  <span class="player-name-text">{{
                    entry.playerName || "未填写姓名"
                  }}</span>
                  <span v-if="entry.programName" class="uw-tag uw-tag--soft">
                    {{ entry.programName }}
                  </span>
                </div>
                <div class="audio-meta">
                  <span v-if="entry.originalFilename">{{
                    entry.originalFilename
                  }}</span>
                  <span v-if="entry.originalFilename && entry.updatedAt">
                    ·
                  </span>
                  <span v-if="entry.updatedAt">{{
                    formatDateTime(entry.updatedAt)
                  }}</span>
                </div>
              </div>
              <button
                type="button"
                class="play-btn"
                :class="{ playing: currentIndex === index && isPlaying }"
                :aria-label="
                  currentIndex === index && isPlaying ? '暂停' : '播放'
                "
                @click="togglePlay(index)"
              >
                <svg
                  v-if="currentIndex === index && isPlaying"
                  viewBox="0 0 24 24"
                  fill="currentColor"
                  aria-hidden="true"
                >
                  <rect x="6" y="5" width="4" height="14" rx="1" />
                  <rect x="14" y="5" width="4" height="14" rx="1" />
                </svg>
                <svg v-else viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                  <path
                    d="M7 5.4v13.2c0 .8.9 1.3 1.6.8l9.5-6.6a1 1 0 0 0 0-1.6L8.6 4.6A1 1 0 0 0 7 5.4Z"
                  />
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
                  :style="{
                    '--progress': `${duration ? Math.min(100, (currentTime / duration) * 100) : 0}%`
                  }"
                  :aria-label="`播放进度 ${formatTime(currentTime)} / ${formatTime(duration)}`"
                  @mousedown="seeking = true"
                  @touchstart="seeking = true"
                  @input="onSeek(index, $event)"
                  @change="seeking = false"
                  @mouseup="seeking = false"
                  @touchend="seeking = false"
                />
                <span class="time-text">{{ formatTime(duration) }}</span>
              </div>
              <div class="player-controls">
                <button
                  type="button"
                  class="uw-btn uw-btn--secondary uw-btn--sm ctrl-btn"
                  @click="jumpAudio(index, -10)"
                >
                  后退10s
                </button>
                <button
                  type="button"
                  class="uw-btn uw-btn--primary uw-btn--sm ctrl-btn main"
                  @click="togglePlay(index)"
                >
                  {{ isPlaying ? "暂停" : "播放" }}
                </button>
                <button
                  type="button"
                  class="uw-btn uw-btn--secondary uw-btn--sm ctrl-btn"
                  @click="jumpAudio(index, 10)"
                >
                  前进10s
                </button>
                <button
                  type="button"
                  class="uw-btn uw-btn--secondary uw-btn--sm ctrl-btn rate"
                  @click="cycleRate"
                >
                  {{ playbackRate }}x
                </button>
              </div>
              <p v-if="audioError" class="audio-error">{{ audioError }}</p>
            </div>
          </article>
        </section>

        <p class="uw-foot">
          建议佩戴耳机在安静环境下核对；音频版权归赛事组委会所有，请勿外传。
        </p>
      </template>
    </div>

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
.page-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 16px;
}

.audio-header {
  display: grid;
  gap: 16px;
  padding: 20px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  color: var(--uw-ink);
}

@media (min-width: 768px) {
  .audio-header {
    padding: 24px;
  }
}

@media (min-width: 900px) {
  .audio-header {
    grid-template-columns: minmax(0, 1fr) minmax(300px, 400px);
    align-items: end;
    gap: 28px;
    padding: 28px;
  }
}

.audio-header-main {
  min-width: 0;
}

.audio-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.audio-top .uw-kicker {
  color: rgba(18, 18, 23, 0.65);
}

.count-tag {
  background: var(--uw-white);
  white-space: nowrap;
}

.audio-title {
  margin: 0 0 8px;
  font-size: 26px;
  font-weight: 800;
  line-height: 1.25;
  word-break: break-word;
}

@media (min-width: 768px) {
  .audio-title {
    font-size: 32px;
  }
}

.audio-sub {
  margin: 0;
  color: rgba(18, 18, 23, 0.72);
  font-size: 14px;
  line-height: 1.7;
}

.search-box {
  display: flex;
  align-items: stretch;
  height: 48px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-white);
}

.search-box:focus-within {
  background: var(--uw-yellow-soft);
}

.search-icon {
  flex: none;
  align-self: center;
  width: 18px;
  height: 18px;
  margin: 0 8px 0 12px;
  color: var(--uw-muted);
}

.search-input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--uw-ink);
  font-family: inherit;
  font-size: 16px;
  -webkit-appearance: none;
  appearance: none;
}

.search-input::placeholder {
  color: #9a9ab0;
}

.search-input::-webkit-search-cancel-button {
  display: none;
}

.search-clear {
  flex: none;
  min-width: 56px;
  border: 0;
  border-left: 2px solid var(--uw-ink);
  background: var(--uw-ink);
  color: var(--uw-white);
  font-family: inherit;
  font-size: 13px;
  font-weight: 700;
  cursor: pointer;
}

.search-clear:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: -3px;
}

.list-empty {
  margin-top: 20px;
}

.search-loading {
  margin: 16px 0 0;
  color: var(--uw-muted);
  font-size: 13px;
  text-align: center;
}

.audio-list {
  display: grid;
  gap: 14px;
  margin-top: 20px;
}

@media (min-width: 1100px) {
  .audio-list {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
  }
}

@media (min-width: 1100px) {
  .audio-card.active {
    grid-column: 1 / -1;
  }
}

.audio-card {
  padding: 14px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-card);
}

@media (min-width: 768px) {
  .audio-card {
    padding: 16px;
  }
}

.audio-card.active {
  border-left-width: 8px;
  border-left-color: var(--uw-purple);
}

.audio-row {
  display: flex;
  align-items: center;
  gap: 12px;
}

.audio-index {
  flex: none;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  color: var(--uw-ink);
  font-size: 14px;
  font-weight: 800;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}

.audio-info {
  flex: 1;
  min-width: 0;
}

.audio-player-name {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  margin-bottom: 4px;
  font-size: 17px;
  font-weight: 800;
  line-height: 1.35;
  color: var(--uw-ink);
}

.player-name-text {
  word-break: break-word;
}

.audio-meta {
  color: var(--uw-muted);
  font-size: 12px;
  line-height: 1.5;
  word-break: break-all;
}

.play-btn {
  flex: none;
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  padding: 0;
  border: 2px solid var(--uw-ink);
  border-radius: 0;
  background: var(--uw-ink);
  color: var(--uw-yellow);
  cursor: pointer;
  transition:
    background-color 0.15s ease,
    color 0.15s ease;
}

.play-btn svg {
  width: 22px;
  height: 22px;
}

.play-btn:hover {
  background: var(--uw-purple);
  color: var(--uw-white);
}

.play-btn.playing {
  background: var(--uw-purple);
  color: var(--uw-white);
}

.play-btn:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: 2px;
}

.player-panel {
  margin-top: 14px;
  padding-top: 14px;
  border-top: 2px solid var(--uw-line);
}

.progress-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.time-text {
  flex: none;
  min-width: 42px;
  color: var(--uw-muted);
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.time-text:last-child {
  text-align: right;
}

.progress-range {
  flex: 1;
  min-width: 0;
  height: 6px;
  margin: 0;
  border: 0;
  outline: none;
  background: linear-gradient(
    to right,
    var(--uw-purple) var(--progress, 0%),
    rgba(18, 18, 23, 0.15) var(--progress, 0%)
  );
  cursor: pointer;
  -webkit-appearance: none;
  appearance: none;
}

.progress-range:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: 4px;
}

.progress-range::-webkit-slider-thumb {
  width: 18px;
  height: 18px;
  border: 2px solid var(--uw-ink);
  border-radius: 0;
  background: var(--uw-yellow);
  cursor: pointer;
  -webkit-appearance: none;
  appearance: none;
}

.progress-range::-moz-range-thumb {
  width: 18px;
  height: 18px;
  border: 2px solid var(--uw-ink);
  border-radius: 0;
  background: var(--uw-yellow);
  cursor: pointer;
}

.player-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin-top: 12px;
}

.ctrl-btn {
  min-height: 44px;
  flex: 1 1 auto;
}

.ctrl-btn.main {
  flex: 1 1 110px;
}

.ctrl-btn.rate {
  flex: 0 0 auto;
  min-width: 60px;
  color: var(--uw-purple);
}

.audio-error {
  margin: 10px 0 0;
  color: var(--uw-purple);
  font-size: 13px;
  font-weight: 600;
  line-height: 1.5;
  text-align: center;
}

.native-audio {
  display: none;
}
</style>
