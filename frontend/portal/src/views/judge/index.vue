<script setup lang="ts">
import type {
  judgev1_H5JudgeMetaResponse,
  judgev1_H5JudgePerformer,
  judgev1_H5JudgeState
} from "@/services";
import { computed, onBeforeUnmount, onMounted, reactive, ref } from "vue";
import { useRoute } from "vue-router";
import { ApiError, services } from "@/services";

defineOptions({ name: "JudgeH5" });

type Scope = {
  danceType: "classical" | "folk";
  level: "U11" | "U13" | "U15";
  round: "regular" | "final";
};

const route = useRoute();
const token = computed(() => String(route.params.token || "").trim());

const DANCE_OPTIONS: Array<{ value: Scope["danceType"]; label: string }> = [
  { value: "classical", label: "古典舞" },
  { value: "folk", label: "民族民间舞" }
];
const LEVEL_OPTIONS: Array<{ value: Scope["level"]; label: string }> = [
  { value: "U11", label: "U11" },
  { value: "U13", label: "U13" },
  { value: "U15", label: "U15" }
];
const ROUND_OPTIONS: Array<{ value: Scope["round"]; label: string }> = [
  { value: "regular", label: "初赛" },
  { value: "final", label: "决赛" }
];

const DEVICE_KEY = "uwum:judge:device_id";

function loadOrCreateDeviceId(): string {
  try {
    const existing = localStorage.getItem(DEVICE_KEY);
    if (existing) return existing;
    const generated =
      typeof crypto !== "undefined" && "randomUUID" in crypto
        ? crypto.randomUUID()
        : `dev-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
    localStorage.setItem(DEVICE_KEY, generated);
    return generated;
  } catch {
    return `dev-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
  }
}

const deviceId = loadOrCreateDeviceId();
const scopeStorageKey = computed(() => `uwum:judge:${token.value}:scope`);

const meta = ref<judgev1_H5JudgeMetaResponse | null>(null);
const state = ref<judgev1_H5JudgeState | null>(null);
const loading = ref(true);
const busy = ref(false);
const fatalMessage = ref("");
const actionError = ref("");
const scoreError = ref("");
const scoreInput = ref("");
const confirmOpen = ref(false);
const locked = ref(false);
const lockPressing = ref(false);
const isFullscreen = ref(false);
const toastMessage = ref("");

const selected = reactive<Scope>({
  danceType: "classical",
  level: "U11",
  round: "regular"
});

let toastTimer: number | undefined;
let pollTimer: number | undefined;
let polling = false;
let destroyed = false;
let lockTimer: number | undefined;
let wakeLock: { release?: () => Promise<void> } | null = null;

const statusText = computed(() => {
  switch (meta.value?.status) {
    case "not_started":
      return "未到比赛日，暂未开放";
    case "ended":
      return "评分已结束";
    case "disabled":
      return "评分链接已停用";
    default:
      return "";
  }
});

const inScope = computed(() => Boolean(state.value?.inScope));
const currentPlayer = computed<judgev1_H5JudgePerformer | null>(
  () => state.value?.current || null
);
const completed = computed(() => Boolean(state.value?.completed));
const pendingSync = computed(() => Boolean(state.value?.pending));
const lotteryWaiting = computed(
  () => inScope.value && state.value?.lotteryReady === false
);
const canInput = computed(
  () => Boolean(state.value?.canScore) && !busy.value && !locked.value
);
const scoreValue = computed(() => Number(scoreInput.value));
const scoreValid = computed(() => {
  const raw = scoreInput.value.trim();
  if (!/^\d{1,3}(\.\d)?$/.test(raw)) return false;
  const value = Number(raw);
  return value >= 1 && value <= 100;
});
const progressText = computed(() => {
  const s = state.value;
  if (!s || !s.total) return "";
  const shown = s.completed ? s.total : Math.min(Math.max(s.currentIndex || 0, 1), s.total);
  return `${shown} / ${s.total}`;
});
const selectedScopeValid = computed(
  () =>
    DANCE_OPTIONS.some(o => o.value === selected.danceType) &&
    LEVEL_OPTIONS.some(o => o.value === selected.level) &&
    ROUND_OPTIONS.some(o => o.value === selected.round)
);

function showToast(message: string) {
  toastMessage.value = message;
  if (toastTimer) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toastMessage.value = "";
  }, 2600);
}

function errorTextOf(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    switch (error.reason) {
      case "JUDGE_DEVICE_LIMIT_REACHED":
        return "当前评分设备数已达上限（3 台），请联系管理员。";
      case "JUDGE_LINK_DISABLED":
        return "评委评分链接已停用，请联系赛事组委会。";
      case "JUDGE_NOT_STARTED":
        return "未到比赛日，暂未开放。";
      case "JUDGE_ENDED":
        return "评分已结束。";
      case "JUDGE_DEVICE_NOT_FOUND":
        return "评分设备已离线，请重新进入。";
      case "JUDGE_SCORING_LINK_NOT_FOUND":
        return "评委评分链接不存在或已失效，请联系赛事组委会。";
      case "JUDGE_LOTTERY_NOT_READY":
        return "抽签尚未完成，暂不能打分。";
      case "JUDGE_SCORE_ALREADY_SUBMITTED":
        return "已提交过当前选手的评分。";
      case "JUDGE_STATE_CONFLICT":
        return "当前选手已变化，请刷新后重试。";
      default:
        if (error.status === 404) {
          return "评委评分链接不存在或已失效，请联系赛事组委会。";
        }
        return error.message || fallback;
    }
  }
  return fallback;
}

function saveScope(scope: Scope) {
  try {
    localStorage.setItem(scopeStorageKey.value, JSON.stringify(scope));
  } catch {
    // 忽略本地存储异常
  }
}

function loadSavedScope(): Scope | null {
  try {
    const raw = localStorage.getItem(scopeStorageKey.value);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<Scope>;
    if (
      (parsed.danceType === "classical" || parsed.danceType === "folk") &&
      (parsed.level === "U11" || parsed.level === "U13" || parsed.level === "U15") &&
      (parsed.round === "regular" || parsed.round === "final")
    ) {
      return {
        danceType: parsed.danceType,
        level: parsed.level,
        round: parsed.round
      };
    }
  } catch {
    // 忽略损坏的本地缓存
  }
  return null;
}

function clearSavedScope() {
  try {
    localStorage.removeItem(scopeStorageKey.value);
  } catch {
    // ignore
  }
}

function applySavedScope(scope: Scope) {
  selected.danceType = scope.danceType;
  selected.level = scope.level;
  selected.round = scope.round;
}

function applyState(next: judgev1_H5JudgeState | undefined, resetScore = true) {
  const prevPlayer = state.value?.current?.playerId;
  const prevIndex = state.value?.currentIndex;
  state.value = next || null;
  if (next?.inScope) {
    selected.level = (next.level || selected.level) as Scope["level"];
    selected.danceType = (next.danceType || selected.danceType) as Scope["danceType"];
    selected.round = (next.round || selected.round) as Scope["round"];
    saveScope({
      level: selected.level,
      danceType: selected.danceType,
      round: selected.round
    });
  }
  const nextPlayer = next?.current?.playerId;
  if (resetScore && (prevPlayer !== nextPlayer || prevIndex !== next?.currentIndex)) {
    scoreInput.value = "";
    scoreError.value = "";
  }
}

async function recoverDevice() {
  try {
    const st = await services.judge.RegisterH5JudgeDevice({
      token: token.value,
      deviceId
    });
    applyState(st);
    if (!st.inScope) {
      const saved = loadSavedScope();
      if (saved) {
        await enterScope(saved, true);
      }
    }
  } catch (error) {
    fatalMessage.value = errorTextOf(error, "评分设备已离线，请重新进入。");
  }
}

async function init() {
  loading.value = true;
  fatalMessage.value = "";
  actionError.value = "";
  try {
    const m = await services.judge.GetH5JudgeMeta({ token: token.value });
    meta.value = m;
    if (m.eventName) document.title = `${m.eventName} · 评委评分`;
    if (m.status !== "open") {
      loading.value = false;
      return;
    }
    const st = await services.judge.RegisterH5JudgeDevice({
      token: token.value,
      deviceId
    });
    applyState(st);
    if (!st.inScope) {
      const saved = loadSavedScope();
      if (saved) {
        applySavedScope(saved);
        await enterScope(saved, true);
      }
    }
  } catch (error) {
    fatalMessage.value = errorTextOf(error, "加载失败，请稍后重试。");
  } finally {
    loading.value = false;
    startPolling();
    void acquireWakeLock();
  }
}

async function enterScope(scope: Scope, silent = false) {
  if (!selectedScopeValid.value || busy.value) return;
  busy.value = true;
  actionError.value = "";
  scoreError.value = "";
  try {
    const st = await services.judge.EnterH5JudgeScope({
      token: token.value,
      deviceId,
      level: scope.level,
      danceType: scope.danceType,
      round: scope.round
    });
    applyState(st);
    scoreInput.value = "";
  } catch (error) {
    const message = errorTextOf(error, "进入评分页失败，请重试。");
    if (silent) {
      fatalMessage.value = message;
    } else {
      actionError.value = message;
    }
  } finally {
    busy.value = false;
  }
}

async function leaveScope() {
  if (busy.value) return;
  busy.value = true;
  actionError.value = "";
  try {
    await services.judge.LeaveH5JudgeScope({ token: token.value, deviceId });
    clearSavedScope();
    scoreInput.value = "";
    const st = await services.judge.GetH5JudgeState({
      token: token.value,
      deviceId
    });
    applyState(st);
  } catch (error) {
    actionError.value = errorTextOf(error, "返回选择页失败，请重试。");
  } finally {
    busy.value = false;
  }
}

async function poll() {
  if (polling || destroyed || !meta.value || meta.value.status !== "open") return;
  if (!state.value) return;
  polling = true;
  try {
    const st = await services.judge.GetH5JudgeState({
      token: token.value,
      deviceId
    });
    applyState(st);
  } catch (error) {
    if (error instanceof ApiError) {
      if (error.reason === "JUDGE_DEVICE_NOT_FOUND") {
        await recoverDevice();
      } else if (
        error.reason === "JUDGE_LINK_DISABLED" ||
        error.reason === "JUDGE_ENDED" ||
        error.reason === "JUDGE_NOT_STARTED" ||
        error.reason === "JUDGE_SCORING_LINK_NOT_FOUND"
      ) {
        fatalMessage.value = errorTextOf(error, "评分不可用。");
      }
    }
    // 网络抖动导致的轮询失败静默忽略，下次轮询重试
  } finally {
    polling = false;
  }
}

function startPolling() {
  if (pollTimer) window.clearInterval(pollTimer);
  pollTimer = window.setInterval(() => {
    void poll();
  }, 2500);
}

function stopPolling() {
  if (pollTimer) {
    window.clearInterval(pollTimer);
    pollTimer = undefined;
  }
}

function onScoreInput(event: Event) {
  const input = event.target as HTMLInputElement;
  let value = input.value.replace(/[^\d.]/g, "");
  const dot = value.indexOf(".");
  if (dot >= 0) {
    value = `${value.slice(0, dot)}.${value.slice(dot + 1).replace(/\./g, "")}`;
  }
  const match = value.match(/^(\d{0,3})(?:\.(\d?))?/);
  let normalized = match ? match[0] : "";
  if (Number(normalized) > 100) normalized = "100";
  scoreInput.value = normalized;
  input.value = normalized;
  scoreError.value = "";
}

function adjustScore(delta: number) {
  if (!canInput.value) return;
  const current = Number.isFinite(scoreValue.value) ? scoreValue.value : 1;
  const base = scoreInput.value.trim() === "" ? 1 : current;
  const next = Math.min(100, Math.max(1, Math.round((base + delta) * 10) / 10));
  scoreInput.value = next.toFixed(1);
}

function openConfirm() {
  if (!canInput.value || !scoreValid.value || !currentPlayer.value) return;
  confirmOpen.value = true;
}

async function submitScore() {
  const player = currentPlayer.value;
  if (!player?.playerId || !scoreValid.value || busy.value) return;
  busy.value = true;
  scoreError.value = "";
  try {
    const st = await services.judge.SubmitH5JudgeScore({
      token: token.value,
      deviceId,
      playerId: player.playerId,
      score: scoreValue.value
    });
    confirmOpen.value = false;
    scoreInput.value = "";
    applyState(st, false);
  } catch (error) {
    confirmOpen.value = false;
    if (
      error instanceof ApiError &&
      (error.reason === "JUDGE_STATE_CONFLICT" ||
        error.reason === "JUDGE_SCORE_ALREADY_SUBMITTED")
    ) {
      showToast(errorTextOf(error, "当前选手已变化，请重试。"));
      try {
        const st = await services.judge.GetH5JudgeState({
          token: token.value,
          deviceId
        });
        applyState(st);
      } catch {
        // 忽略刷新失败
      }
    } else {
      scoreError.value = errorTextOf(error, "提交失败，请重试。");
    }
  } finally {
    busy.value = false;
  }
}

function updateFullscreenState() {
  isFullscreen.value = Boolean(document.fullscreenElement);
}

async function toggleFullscreen() {
  try {
    if (document.fullscreenElement) {
      await document.exitFullscreen();
    } else if (document.documentElement.requestFullscreen) {
      await document.documentElement.requestFullscreen();
    } else {
      showToast("当前浏览器不支持全屏，可添加到主屏幕后全屏使用。");
    }
  } catch {
    showToast("当前浏览器不支持全屏，可添加到主屏幕后全屏使用。");
  }
}

async function acquireWakeLock() {
  try {
    const nav = navigator as Navigator & {
      wakeLock?: { request: (type: "screen") => Promise<{ release?: () => Promise<void> }> };
    };
    if (!nav.wakeLock || wakeLock) return;
    const sentinel = await nav.wakeLock.request("screen");
    wakeLock = sentinel;
    const releasable = sentinel as { addEventListener?: (type: string, fn: () => void) => void };
    releasable.addEventListener?.("release", () => {
      if (wakeLock === sentinel) wakeLock = null;
    });
  } catch {
    wakeLock = null;
  }
}

function releaseWakeLock() {
  try {
    void wakeLock?.release?.();
  } catch {
    // ignore
  }
  wakeLock = null;
}

function lockScreen() {
  if (locked.value) return;
  locked.value = true;
  lockPressing.value = false;
  try {
    history.pushState({ judgeLocked: true }, "");
  } catch {
    // ignore
  }
}

function unlockScreen() {
  locked.value = false;
  lockPressing.value = false;
  if (lockTimer) {
    window.clearTimeout(lockTimer);
    lockTimer = undefined;
  }
  try {
    if (history.state?.judgeLocked) history.back();
  } catch {
    // ignore
  }
}

function startLockPress() {
  if (!locked.value) return;
  if (lockTimer) window.clearTimeout(lockTimer);
  lockPressing.value = true;
  lockTimer = window.setTimeout(() => {
    lockTimer = undefined;
    unlockScreen();
  }, 2000);
}

function cancelLockPress() {
  lockPressing.value = false;
  if (lockTimer) {
    window.clearTimeout(lockTimer);
    lockTimer = undefined;
  }
}

function onPopState() {
  if (locked.value) {
    try {
      history.pushState({ judgeLocked: true }, "");
    } catch {
      // ignore
    }
  }
}

function onBeforeUnload(event: BeforeUnloadEvent) {
  if (locked.value) {
    event.preventDefault();
    event.returnValue = "";
  }
}

function onVisibilityChange() {
  if (document.visibilityState === "visible") {
    void acquireWakeLock();
    void poll();
  }
}

onMounted(() => {
  void init();
  document.addEventListener("fullscreenchange", updateFullscreenState);
  document.addEventListener("visibilitychange", onVisibilityChange);
  window.addEventListener("popstate", onPopState);
  window.addEventListener("beforeunload", onBeforeUnload);
});

onBeforeUnmount(() => {
  destroyed = true;
  stopPolling();
  if (toastTimer) window.clearTimeout(toastTimer);
  if (lockTimer) window.clearTimeout(lockTimer);
  releaseWakeLock();
  document.removeEventListener("fullscreenchange", updateFullscreenState);
  document.removeEventListener("visibilitychange", onVisibilityChange);
  window.removeEventListener("popstate", onPopState);
  window.removeEventListener("beforeunload", onBeforeUnload);
});
</script>

<template>
  <div class="uw-page judge-page">
    <div class="uw-shell judge-shell">
      <header class="judge-top">
        <span class="uw-brand">
          <span class="uw-brand-mark">优</span>
          优舞盟 · 评委评分
        </span>
        <div class="top-actions">
          <button
            type="button"
            class="uw-btn uw-btn--secondary uw-btn--sm"
            @click="toggleFullscreen"
          >
            {{ isFullscreen ? "退出全屏" : "全屏" }}
          </button>
          <button
            type="button"
            class="uw-btn uw-btn--secondary uw-btn--sm"
            @click="lockScreen"
          >
            锁定
          </button>
        </div>
      </header>

      <div v-if="loading" class="uw-state">
        <div class="uw-spinner" />
        <p>正在加载评分页面…</p>
      </div>

      <div v-else-if="fatalMessage" class="uw-state">
        <div class="uw-state-icon">评</div>
        <h1>无法进入评分页面</h1>
        <p>{{ fatalMessage }}</p>
        <button class="uw-btn uw-btn--primary" type="button" @click="init">
          重新加载
        </button>
      </div>

      <div v-else-if="meta && meta.status !== 'open'" class="uw-state">
        <div class="uw-state-icon">评</div>
        <h1>{{ statusText }}</h1>
        <p v-if="meta.eventName">{{ meta.eventName }}</p>
        <p>如需协助，请联系赛事组委会。</p>
      </div>

      <!-- 组别/舞种/轮次选择 -->
      <template v-else-if="state && !inScope">
        <section class="judge-hero">
          <p class="uw-kicker">JUDGE SCORING · 评委评分</p>
          <h1 class="hero-title">{{ meta?.eventName || state.eventName }}</h1>
          <div class="hero-meta">
            <span class="uw-tag uw-tag--dark">评委 {{ state.judgeNo }}</span>
            <span class="uw-tag">
              在线设备 {{ state.onlineDevices }} / {{ state.maxDevices }}
            </span>
          </div>
        </section>

        <div v-if="actionError" class="uw-error action-error">{{ actionError }}</div>

        <section class="scope-card">
          <div class="scope-group">
            <h2 class="scope-title">舞种</h2>
            <div class="option-grid option-grid--2">
              <button
                v-for="opt in DANCE_OPTIONS"
                :key="opt.value"
                type="button"
                class="option-btn"
                :class="{ active: selected.danceType === opt.value }"
                @click="selected.danceType = opt.value"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <div class="scope-group">
            <h2 class="scope-title">组别</h2>
            <div class="option-grid option-grid--3">
              <button
                v-for="opt in LEVEL_OPTIONS"
                :key="opt.value"
                type="button"
                class="option-btn"
                :class="{ active: selected.level === opt.value }"
                @click="selected.level = opt.value"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <div class="scope-group">
            <h2 class="scope-title">轮次</h2>
            <div class="option-grid option-grid--2">
              <button
                v-for="opt in ROUND_OPTIONS"
                :key="opt.value"
                type="button"
                class="option-btn"
                :class="{ active: selected.round === opt.value }"
                @click="selected.round = opt.value"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <button
            type="button"
            class="uw-btn uw-btn--primary uw-btn--block scope-submit"
            :disabled="busy || !selectedScopeValid"
            @click="enterScope({ ...selected })"
          >
            {{ busy ? "正在进入…" : "进入评分" }}
          </button>
          <p class="uw-hint scope-hint">
            请确认舞种、组别和轮次与现场比赛一致，进入后自动按抽签顺序展示选手。
          </p>
        </section>
      </template>

      <!-- 评分页 -->
      <template v-else-if="state && inScope">
        <section class="scoring-head">
          <div class="scoring-head-main">
            <p class="uw-kicker">JUDGE SCORING · 评委评分</p>
            <h1 class="scoring-event">{{ meta?.eventName || state.eventName }}</h1>
            <div class="hero-meta">
              <span class="uw-tag uw-tag--dark">评委 {{ state.judgeNo }}</span>
              <span class="uw-tag">
                在线设备 {{ state.onlineDevices }} / {{ state.maxDevices }}
              </span>
              <span class="uw-tag uw-tag--soft">
                {{ DANCE_OPTIONS.find(o => o.value === selected.danceType)?.label }}
                · {{ selected.level }} ·
                {{ ROUND_OPTIONS.find(o => o.value === selected.round)?.label }}
              </span>
            </div>
          </div>
          <div class="scoring-head-side">
            <span class="uw-kicker">进度</span>
            <strong class="progress-text">{{ progressText || "0 / 0" }}</strong>
            <button
              type="button"
              class="uw-link-btn"
              :disabled="busy"
              @click="leaveScope"
            >
              返回选择
            </button>
          </div>
        </section>

        <div v-if="actionError" class="uw-error action-error">{{ actionError }}</div>

        <!-- 抽签未完成 -->
        <section v-if="lotteryWaiting" class="uw-state waiting-state">
          <div class="uw-spinner" />
          <h1>抽签尚未完成，暂不能打分</h1>
          <p>抽签完成后页面会自动刷新，请稍候。</p>
        </section>

        <!-- 本轮完成 -->
        <section v-else-if="completed" class="uw-state done-state">
          <div class="uw-state-icon">✓</div>
          <h1>本轮评分已完成</h1>
          <p>感谢您的评分，可选择其他舞种、组别或轮次继续评分。</p>
          <button
            class="uw-btn uw-btn--primary"
            type="button"
            :disabled="busy"
            @click="leaveScope"
          >
            返回选择
          </button>
        </section>

        <!-- 等待其他评委同步 -->
        <section v-else-if="pendingSync" class="uw-state waiting-state">
          <div class="uw-spinner" />
          <h1>已提交，等待其他评委同步</h1>
          <p>
            当前选手：
            <strong>{{ currentPlayer?.name || "-" }}</strong>
            （{{ progressText }}），其他设备追上后会自动进入下一位。
          </p>
        </section>

        <!-- 当前选手与打分 -->
        <template v-else-if="currentPlayer">
          <section class="performer-card">
            <div class="performer-top">
              <span class="order-badge">
                {{ currentPlayer.groupLetter }}-{{ currentPlayer.slotNo }}
              </span>
              <span class="uw-tag">第 {{ state.currentIndex }} 位 / 共 {{ state.total }} 位</span>
            </div>
            <div class="performer-name">{{ currentPlayer.name || "-" }}</div>
            <div class="performer-meta">
              <span v-if="currentPlayer.institution">
                机构：{{ currentPlayer.institution }}
              </span>
              <span v-if="currentPlayer.program">
                剧目：{{ currentPlayer.program }}
              </span>
            </div>
          </section>

          <section class="score-card">
            <label class="score-label" for="judge-score-input">评分</label>
            <div class="score-input-row">
              <button
                type="button"
                class="step-btn"
                :disabled="!canInput"
                aria-label="减 0.1 分"
                @click="adjustScore(-0.1)"
              >
                −0.1
              </button>
              <div class="score-input-wrap">
                <input
                  id="judge-score-input"
                  class="score-input"
                  :value="scoreInput"
                  type="text"
                  inputmode="decimal"
                  autocomplete="off"
                  placeholder="0.0"
                  :disabled="!canInput"
                  @input="onScoreInput"
                  @keydown.enter.prevent="openConfirm"
                />
                <span class="score-unit">分</span>
              </div>
              <button
                type="button"
                class="step-btn"
                :disabled="!canInput"
                aria-label="加 0.1 分"
                @click="adjustScore(0.1)"
              >
                +0.1
              </button>
            </div>
            <p class="uw-hint score-hint">
              评分范围 1.0 – 100.0，保留一位小数；确认提交后不可修改。
            </p>
            <p v-if="scoreError" class="uw-error score-error">{{ scoreError }}</p>
            <button
              type="button"
              class="uw-btn uw-btn--primary uw-btn--block submit-btn"
              :disabled="!canInput || !scoreValid || busy"
              @click="openConfirm"
            >
              {{ busy ? "提交中…" : "确认打分" }}
            </button>
          </section>
        </template>

        <section v-else class="uw-state waiting-state">
          <div class="uw-spinner" />
          <h1>正在同步评分进度…</h1>
          <p>请稍候，页面会自动刷新当前选手。</p>
        </section>
      </template>

      <p class="uw-foot">
        评分仅用于赛事现场评审，请勿将链接转发给无关人员。
      </p>
    </div>

    <!-- 二次确认 -->
    <div v-if="confirmOpen && currentPlayer" class="uw-modal-mask">
      <div class="uw-modal-panel confirm-panel">
        <p class="uw-kicker">CONFIRM · 确认打分</p>
        <h2 class="confirm-title">{{ currentPlayer.name || "-" }}</h2>
        <p class="confirm-meta">
          {{ currentPlayer.groupLetter }}-{{ currentPlayer.slotNo }} ·
          {{ DANCE_OPTIONS.find(o => o.value === selected.danceType)?.label }} ·
          {{ selected.level }} ·
          {{ ROUND_OPTIONS.find(o => o.value === selected.round)?.label }}
        </p>
        <div class="confirm-score">
          {{ scoreValue.toFixed(1) }} <span>分</span>
        </div>
        <p class="uw-notice confirm-notice">确认提交后不能修改，请核对分数。</p>
        <div class="confirm-actions">
          <button
            type="button"
            class="uw-btn uw-btn--secondary"
            :disabled="busy"
            @click="confirmOpen = false"
          >
            取消
          </button>
          <button
            type="button"
            class="uw-btn uw-btn--primary"
            :disabled="busy"
            @click="submitScore"
          >
            {{ busy ? "提交中…" : "确认提交" }}
          </button>
        </div>
      </div>
    </div>

    <!-- 防误触锁定层 -->
    <div v-if="locked" class="lock-overlay" @contextmenu.prevent>
      <div class="lock-box">
        <div class="lock-icon">锁</div>
        <h2>屏幕已锁定</h2>
        <p>防止误触返回或退出，长按下方按钮 2 秒解锁。</p>
        <button
          type="button"
          class="lock-unlock-btn"
          :class="{ pressing: lockPressing }"
          @pointerdown.prevent="startLockPress"
          @pointerup="cancelLockPress"
          @pointercancel="cancelLockPress"
          @pointerleave="cancelLockPress"
        >
          <span class="lock-unlock-fill" />
          <span class="lock-unlock-text">长按 2 秒解锁</span>
        </button>
      </div>
    </div>

    <div v-if="toastMessage" class="uw-toast">{{ toastMessage }}</div>
  </div>
</template>

<style scoped>
.judge-page {
  background: var(--uw-bg);
}

.judge-shell {
  max-width: 900px;
}

.judge-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}

.top-actions {
  display: flex;
  gap: 8px;
}

.judge-hero,
.scoring-head {
  padding: 20px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
}

@media (min-width: 768px) {
  .judge-hero,
  .scoring-head {
    padding: 24px 28px;
  }
}

.hero-title,
.scoring-event {
  margin: 6px 0 12px;
  font-size: 26px;
  font-weight: 800;
  line-height: 1.25;
  word-break: break-word;
}

@media (min-width: 768px) {
  .hero-title,
  .scoring-event {
    font-size: 32px;
  }
}

.hero-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.scoring-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.scoring-head-main {
  min-width: 0;
  flex: 1 1 280px;
}

.scoring-head-side {
  display: grid;
  gap: 4px;
  justify-items: end;
  text-align: right;
}

.progress-text {
  font-size: 28px;
  font-weight: 800;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}

.action-error {
  margin-top: 16px;
}

.scope-card,
.performer-card,
.score-card {
  margin-top: 16px;
  padding: 20px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-card);
}

@media (min-width: 768px) {
  .scope-card,
  .performer-card,
  .score-card {
    padding: 24px;
  }
}

.scope-group + .scope-group {
  margin-top: 20px;
}

.scope-title {
  margin: 0 0 10px;
  font-size: 16px;
  font-weight: 800;
}

.option-grid {
  display: grid;
  gap: 10px;
}

.option-grid--2 {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.option-grid--3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.option-btn {
  min-height: 56px;
  padding: 8px 12px;
  border: 2px solid var(--uw-ink);
  border-radius: 0;
  background: var(--uw-white);
  color: var(--uw-ink);
  font-family: inherit;
  font-size: 17px;
  font-weight: 700;
  cursor: pointer;
  transition:
    background-color 0.15s ease,
    color 0.15s ease;
  -webkit-user-select: none;
  user-select: none;
}

.option-btn.active {
  background: var(--uw-ink);
  color: var(--uw-yellow);
}

.option-btn:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: 2px;
}

.scope-submit {
  margin-top: 24px;
  min-height: 56px;
  font-size: 18px;
}

.scope-hint {
  margin-top: 10px;
  text-align: center;
}

.performer-card {
  border-left: 8px solid var(--uw-purple);
}

.performer-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.order-badge {
  display: inline-grid;
  place-items: center;
  min-width: 64px;
  min-height: 40px;
  padding: 4px 10px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  font-size: 20px;
  font-weight: 800;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}

.performer-name {
  font-size: clamp(32px, 7vw, 48px);
  font-weight: 800;
  line-height: 1.15;
  word-break: break-word;
}

.performer-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 20px;
  margin-top: 10px;
  color: var(--uw-muted);
  font-size: 15px;
  line-height: 1.6;
  word-break: break-word;
}

.score-label {
  display: block;
  margin-bottom: 10px;
  font-size: 16px;
  font-weight: 800;
}

.score-input-row {
  display: flex;
  align-items: stretch;
  gap: 10px;
}

.step-btn {
  flex: 0 0 auto;
  min-width: 72px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-white);
  color: var(--uw-ink);
  font-family: inherit;
  font-size: 15px;
  font-weight: 700;
  cursor: pointer;
  -webkit-user-select: none;
  user-select: none;
}

.step-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.score-input-wrap {
  position: relative;
  flex: 1;
  min-width: 0;
}

.score-input {
  width: 100%;
  height: 84px;
  padding: 0 56px 0 16px;
  border: 2px solid var(--uw-ink);
  border-radius: 0;
  outline: none;
  background: var(--uw-white);
  color: var(--uw-ink);
  font-family: inherit;
  font-size: 44px;
  font-weight: 800;
  line-height: 1;
  text-align: center;
  font-variant-numeric: tabular-nums;
  -webkit-appearance: none;
  appearance: none;
}

.score-input:focus {
  background: var(--uw-yellow-soft);
}

.score-input:disabled {
  background: rgba(18, 18, 23, 0.05);
}

.score-unit {
  position: absolute;
  top: 50%;
  right: 18px;
  color: var(--uw-muted);
  font-size: 18px;
  font-weight: 700;
  transform: translateY(-50%);
  pointer-events: none;
}

.score-hint {
  margin-top: 10px;
}

.score-error {
  margin-top: 10px;
}

.submit-btn {
  margin-top: 18px;
  min-height: 64px;
  font-size: 20px;
}

.waiting-state,
.done-state {
  margin-top: 16px;
}

.confirm-panel {
  text-align: center;
}

.confirm-title {
  margin: 6px 0 4px;
  font-size: 28px;
  font-weight: 800;
  line-height: 1.25;
  word-break: break-word;
}

.confirm-meta {
  margin: 0 0 14px;
  color: var(--uw-muted);
  font-size: 14px;
}

.confirm-score {
  margin: 0 0 16px;
  font-size: 56px;
  font-weight: 800;
  line-height: 1.1;
  font-variant-numeric: tabular-nums;
}

.confirm-score span {
  font-size: 20px;
  color: var(--uw-muted);
}

.confirm-notice {
  text-align: left;
}

.confirm-actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin-top: 16px;
}

.lock-overlay {
  position: fixed;
  inset: 0;
  z-index: 4000;
  display: grid;
  place-items: center;
  padding: 24px;
  background: rgba(18, 18, 23, 0.96);
  color: var(--uw-white);
  -webkit-user-select: none;
  user-select: none;
  touch-action: none;
}

.lock-box {
  display: grid;
  justify-items: center;
  gap: 10px;
  max-width: 360px;
  text-align: center;
}

.lock-icon {
  display: grid;
  place-items: center;
  width: 64px;
  height: 64px;
  border: 2px solid var(--uw-yellow);
  background: var(--uw-ink);
  color: var(--uw-yellow);
  font-size: 24px;
  font-weight: 800;
}

.lock-box h2 {
  margin: 4px 0 0;
  font-size: 22px;
  font-weight: 800;
}

.lock-box p {
  margin: 0;
  color: rgba(255, 255, 255, 0.72);
  font-size: 14px;
  line-height: 1.6;
}

.lock-unlock-btn {
  position: relative;
  overflow: hidden;
  width: 100%;
  min-height: 56px;
  margin-top: 12px;
  padding: 0 20px;
  border: 2px solid var(--uw-yellow);
  border-radius: 0;
  background: var(--uw-ink);
  color: var(--uw-yellow);
  font-family: inherit;
  font-size: 17px;
  font-weight: 800;
  cursor: pointer;
  -webkit-user-select: none;
  user-select: none;
  touch-action: none;
}

.lock-unlock-fill {
  position: absolute;
  inset: 0;
  z-index: 0;
  background: var(--uw-yellow);
  transform: scaleX(0);
  transform-origin: left center;
}

.lock-unlock-btn.pressing .lock-unlock-fill {
  transform: scaleX(1);
  transition: transform 2s linear;
}

.lock-unlock-text {
  position: relative;
  z-index: 1;
}

.lock-unlock-btn.pressing .lock-unlock-text {
  color: var(--uw-ink);
}
</style>
