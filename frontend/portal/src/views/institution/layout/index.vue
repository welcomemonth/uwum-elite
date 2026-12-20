<script setup lang="ts">
import { onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ApiError } from "@/services";
import { errorTextOf } from "@/composables/usePagedList";
import { useInstitutionStore } from "@/store/modules/institution";
import {
  INSTITUTION_STATUS_LABELS,
  labelOf,
  statusTagClass
} from "@/utils/institutionLabels";

const route = useRoute();
const router = useRouter();
const store = useInstitutionStore();

const drawerOpen = ref(false);
const loadError = ref("");
const loggingOut = ref(false);

const navItems = [
  { path: "/institution/overview", label: "机构概览", hint: "Overview" },
  { path: "/institution/attributions", label: "学员归属", hint: "Attributions" },
  { path: "/institution/claims", label: "学生认领", hint: "Claims" },
  { path: "/institution/commissions", label: "佣金明细", hint: "Commissions" },
  { path: "/institution/balance", label: "余额与流水", hint: "Balance" },
  { path: "/institution/withdrawals", label: "提现管理", hint: "Withdrawals" },
  {
    path: "/institution/payout-accounts",
    label: "收款账户",
    hint: "Payout accounts"
  }
];

async function init() {
  loadError.value = "";
  try {
    await store.fetchCurrent(true);
  } catch (error) {
    // 401 已由请求拦截器清理 token 并跳转登录页
    if (error instanceof ApiError && error.status === 401) return;
    loadError.value = errorTextOf(error, "无法获取机构信息，请稍后重试");
  }
}

async function handleLogout() {
  if (loggingOut.value) return;
  loggingOut.value = true;
  try {
    await store.logout();
    drawerOpen.value = false;
    await router.replace("/institution/login");
  } finally {
    loggingOut.value = false;
  }
}

watch(
  () => route.path,
  () => {
    drawerOpen.value = false;
  }
);

onMounted(init);
</script>

<template>
  <div class="uw-page inst-shell">
    <div
      v-if="drawerOpen"
      class="inst-mask"
      @click="drawerOpen = false"
    />

    <aside class="inst-side" :class="{ open: drawerOpen }">
      <div class="side-brand">
        <span class="uw-brand">
          <span class="uw-brand-mark">优</span>
          优舞盟 · 机构端
        </span>
      </div>

      <div class="side-inst">
        <p class="side-inst-name">
          {{ store.institution?.name || "机构端" }}
        </p>
        <span
          v-if="store.institution?.status"
          class="uw-tag"
          :class="statusTagClass(store.institution.status)"
        >
          {{ labelOf(INSTITUTION_STATUS_LABELS, store.institution.status) }}
        </span>
      </div>

      <nav class="side-nav" aria-label="机构端导航">
        <router-link
          v-for="item in navItems"
          :key="item.path"
          :to="item.path"
          class="nav-link"
          :class="{ active: route.path === item.path }"
        >
          <span class="nav-label">{{ item.label }}</span>
          <span class="nav-hint">{{ item.hint }}</span>
        </router-link>
      </nav>

      <div class="side-foot">
        <div class="side-account">
          <span class="account-name">
            {{ store.account?.displayName || "机构账号" }}
          </span>
          <span class="account-meta">
            {{ store.account?.loginPhoneMasked || "" }}
          </span>
        </div>
        <button
          type="button"
          class="uw-btn uw-btn--secondary uw-btn--sm"
          :disabled="loggingOut"
          @click="handleLogout"
        >
          {{ loggingOut ? "退出中…" : "退出登录" }}
        </button>
      </div>
    </aside>

    <div class="inst-main">
      <header class="inst-topbar">
        <button
          type="button"
          class="menu-btn"
          aria-label="打开导航"
          @click="drawerOpen = true"
        >
          <svg
            viewBox="0 0 24 24"
            width="22"
            height="22"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            stroke-linecap="square"
            aria-hidden="true"
          >
            <path d="M4 6h16M4 12h16M4 18h16" />
          </svg>
        </button>
        <span class="uw-brand">
          <span class="uw-brand-mark">优</span>
          机构端
        </span>
        <span class="topbar-inst">
          {{ store.institution?.name || "" }}
        </span>
      </header>

      <main class="inst-content">
        <div v-if="loadError" class="uw-state uw-error-state">
          <div class="uw-state-icon">!</div>
          <h1>无法加载机构信息</h1>
          <p>{{ loadError }}</p>
          <button
            type="button"
            class="uw-btn uw-btn--primary"
            @click="init"
          >
            重新加载
          </button>
        </div>

        <div v-else-if="!store.loaded" class="uw-state uw-error-state">
          <div class="uw-spinner" />
          <p>正在加载机构信息…</p>
        </div>

        <template v-else>
          <div
            v-if="store.institution?.status && store.institution.status !== 'active'"
            class="uw-notice uw-notice--purple inst-banner"
          >
            <template v-if="store.institution.status === 'pending'">
              机构正在等待平台审核，审核通过前无法使用学生认领、收款账户与提现等功能。
            </template>
            <template v-else>
              机构已停用，业务功能暂不可用，请联系赛事组委会。
            </template>
          </div>
          <router-view />
        </template>
      </main>
    </div>
  </div>
</template>

<style scoped>
.inst-shell {
  display: block;
  position: relative;
}

.inst-side {
  display: flex;
  flex-direction: column;
  gap: 18px;
  padding: 20px 16px;
  border-right: 2px solid var(--uw-ink);
  background: var(--uw-card);
}

.inst-mask {
  position: fixed;
  inset: 0;
  z-index: 90;
  background: rgba(18, 18, 23, 0.55);
}

@media (max-width: 899px) {
  .inst-side {
    position: fixed;
    top: 0;
    left: 0;
    z-index: 100;
    width: 264px;
    max-width: 82vw;
    height: 100vh;
    overflow-y: auto;
    transform: translateX(-100%);
    transition: transform 0.2s ease;
  }

  .inst-side.open {
    transform: translateX(0);
  }
}

@media (min-width: 900px) {
  .inst-shell {
    display: grid;
    grid-template-columns: 240px minmax(0, 1fr);
  }

  .inst-side {
    position: sticky;
    top: 0;
    align-self: start;
    height: 100vh;
    overflow-y: auto;
    padding: 24px 18px;
  }

  .inst-mask {
    display: none;
  }
}

.side-brand {
  flex: none;
}

.side-inst {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 12px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-bg);
}

.side-inst-name {
  margin: 0;
  flex: 1 1 auto;
  min-width: 0;
  font-size: 15px;
  font-weight: 800;
  line-height: 1.35;
  word-break: break-word;
}

.side-nav {
  display: grid;
  gap: 6px;
  flex: 1 1 auto;
  align-content: start;
}

.nav-link {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border: 2px solid transparent;
  color: var(--uw-ink);
  text-decoration: none;
  transition:
    background-color 0.15s ease,
    border-color 0.15s ease;
}

.nav-link:hover {
  background: var(--uw-yellow-soft);
}

.nav-link.active {
  border-color: var(--uw-ink);
  background: var(--uw-yellow);
}

.nav-label {
  font-size: 15px;
  font-weight: 700;
  line-height: 1.3;
}

.nav-hint {
  color: var(--uw-muted);
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 1px;
  text-transform: uppercase;
}

.nav-link.active .nav-hint {
  color: rgba(18, 18, 23, 0.6);
}

.nav-link:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: 2px;
}

.side-foot {
  display: grid;
  gap: 10px;
  padding-top: 16px;
  border-top: 2px solid var(--uw-line);
}

.side-account {
  display: grid;
  gap: 2px;
  min-width: 0;
}

.account-name {
  font-size: 14px;
  font-weight: 700;
  line-height: 1.4;
  word-break: break-word;
}

.account-meta {
  color: var(--uw-muted);
  font-size: 12px;
  line-height: 1.4;
}

.inst-main {
  min-width: 0;
}

.inst-topbar {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  border-bottom: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
}

@media (min-width: 900px) {
  .inst-topbar {
    display: none;
  }
}

.menu-btn {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  padding: 0;
  border: 2px solid var(--uw-ink);
  border-radius: 0;
  background: var(--uw-white);
  color: var(--uw-ink);
  cursor: pointer;
}

.menu-btn:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: 2px;
}

.topbar-inst {
  margin-left: auto;
  max-width: 40vw;
  overflow: hidden;
  font-size: 13px;
  font-weight: 700;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.inst-content {
  padding: 20px 16px calc(32px + env(safe-area-inset-bottom));
}

@media (min-width: 768px) {
  .inst-content {
    padding: 28px clamp(20px, 3vw, 36px) 40px;
  }
}

.inst-banner {
  margin-bottom: 20px;
}

@media (min-width: 900px) {
  .inst-content {
    max-width: 1280px;
  }
}
</style>
