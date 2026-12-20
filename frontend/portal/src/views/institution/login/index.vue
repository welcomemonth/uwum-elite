<script setup lang="ts">
import { onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ApiError, getServiceToken } from "@/services";
import { errorTextOf } from "@/composables/usePagedList";
import { useInstitutionStore } from "@/store/modules/institution";

defineOptions({ name: "InstitutionLogin" });

const route = useRoute();
const router = useRouter();
const store = useInstitutionStore();

const form = reactive({ phone: "", password: "" });
const showPassword = ref(false);
const submitting = ref(false);
const checking = ref(false);
const errorText = ref("");

function resolveRedirect(): string {
  const redirect = String(route.query.redirect || "");
  if (
    redirect.startsWith("/institution") &&
    !redirect.startsWith("/institution/login")
  ) {
    return redirect;
  }
  return "/institution/overview";
}

async function submit() {
  errorText.value = "";
  const phone = form.phone.trim();
  if (!phone) {
    errorText.value = "请输入登录手机号";
    return;
  }
  if (!form.password) {
    errorText.value = "请输入登录密码";
    return;
  }
  if (submitting.value) return;
  submitting.value = true;
  try {
    await store.login(phone, form.password);
    await router.replace(resolveRedirect());
  } catch (error) {
    if (error instanceof ApiError) {
      errorText.value = error.message || "登录失败，请检查手机号与密码";
    } else {
      errorText.value = errorTextOf(error, "登录失败，请稍后重试");
    }
  } finally {
    submitting.value = false;
  }
}

onMounted(async () => {
  if (!getServiceToken()) return;
  checking.value = true;
  try {
    await store.fetchCurrent(true);
    await router.replace(resolveRedirect());
  } catch {
    // 无效 / 过期 token 由请求拦截器清理，留在登录页
  } finally {
    checking.value = false;
  }
});
</script>

<template>
  <div class="uw-page inst-login-page">
    <div class="login-wrap">
      <header class="login-top">
        <span class="uw-brand">
          <span class="uw-brand-mark">优</span>
          优舞盟
        </span>
        <span class="uw-tag uw-tag--purple">机构端</span>
      </header>

      <div v-if="checking" class="uw-state login-state">
        <div class="uw-spinner" />
        <p>正在检查登录状态…</p>
      </div>

      <div v-else class="login-grid">
        <section class="login-hero">
          <div>
            <p class="uw-kicker hero-kicker">INSTITUTION PORTAL</p>
            <h1 class="hero-title">
              机构合作<br />
              管理平台
            </h1>
            <p class="hero-desc">
              面向合作机构的学员归属、认领审核与佣金结算工作台。
            </p>
          </div>
          <ul class="hero-list">
            <li>学员归属查询</li>
            <li>学生认领申请</li>
            <li>佣金与余额流水</li>
            <li>收款账户与提现</li>
          </ul>
        </section>

        <section class="uw-card login-card">
          <h2 class="login-title">机构账号登录</h2>
          <p class="login-sub">使用赛事组委会开通的手机号与密码登录</p>

          <form class="login-form" @submit.prevent="submit">
            <div class="uw-field">
              <label class="uw-label" for="inst-login-phone">
                登录手机号<span class="uw-req">*</span>
              </label>
              <input
                id="inst-login-phone"
                v-model="form.phone"
                class="uw-input"
                type="tel"
                inputmode="tel"
                autocomplete="username"
                placeholder="请输入手机号"
                maxlength="20"
              />
            </div>

            <div class="uw-field">
              <label class="uw-label" for="inst-login-password">
                登录密码<span class="uw-req">*</span>
              </label>
              <div class="password-wrap">
                <input
                  id="inst-login-password"
                  v-model="form.password"
                  class="uw-input password-input"
                  :type="showPassword ? 'text' : 'password'"
                  autocomplete="current-password"
                  placeholder="请输入密码"
                  maxlength="64"
                />
                <button
                  type="button"
                  class="password-toggle"
                  :aria-label="showPassword ? '隐藏密码' : '显示密码'"
                  @click="showPassword = !showPassword"
                >
                  {{ showPassword ? "隐藏" : "显示" }}
                </button>
              </div>
            </div>

            <div v-if="errorText" class="uw-error">{{ errorText }}</div>

            <button
              type="submit"
              class="uw-btn uw-btn--primary uw-btn--block"
              :disabled="submitting"
            >
              {{ submitting ? "登录中…" : "登录" }}
            </button>
          </form>

          <p class="login-foot">
            如忘记密码或账号尚未开通，请联系赛事组委会。
          </p>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.login-wrap {
  width: 100%;
  max-width: 1040px;
  margin: 0 auto;
  padding: 20px clamp(20px, 4vw, 40px) 40px;
}

@media (min-width: 768px) {
  .login-wrap {
    padding-top: 36px;
  }
}

.login-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 24px;
}

.login-state {
  margin-top: 12vh;
}

.login-grid {
  display: grid;
  gap: 16px;
}

@media (min-width: 900px) {
  .login-grid {
    grid-template-columns: minmax(0, 1fr) minmax(0, 420px);
    gap: 24px;
    align-items: stretch;
  }
}

.login-hero {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 24px;
  padding: 24px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
}

@media (min-width: 768px) {
  .login-hero {
    padding: 32px;
  }
}

.hero-kicker {
  color: rgba(18, 18, 23, 0.65);
}

.hero-title {
  margin: 8px 0 12px;
  font-size: 30px;
  font-weight: 800;
  line-height: 1.15;
}

@media (min-width: 768px) {
  .hero-title {
    font-size: 40px;
  }
}

.hero-desc {
  margin: 0;
  color: rgba(18, 18, 23, 0.72);
  font-size: 14px;
  line-height: 1.7;
}

.hero-list {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.hero-list li {
  position: relative;
  padding-left: 16px;
  font-size: 14px;
  font-weight: 700;
  line-height: 1.5;
}

.hero-list li::before {
  position: absolute;
  top: 0.5em;
  left: 0;
  width: 8px;
  height: 8px;
  background: var(--uw-ink);
  content: "";
}

@media (max-width: 639px) {
  .hero-list {
    display: none;
  }
}

.login-card {
  padding: 24px;
}

@media (min-width: 768px) {
  .login-card {
    padding: 32px;
  }
}

.login-title {
  margin: 0 0 6px;
  font-size: 24px;
  font-weight: 800;
  line-height: 1.25;
}

.login-sub {
  margin: 0 0 22px;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.6;
}

.login-form {
  display: grid;
  gap: 16px;
}

.password-wrap {
  position: relative;
}

.password-input {
  padding-right: 76px;
}

.password-toggle {
  position: absolute;
  top: 2px;
  right: 2px;
  bottom: 2px;
  width: 68px;
  padding: 0;
  border: 0;
  border-left: 2px solid var(--uw-ink);
  background: transparent;
  color: var(--uw-ink);
  font-family: inherit;
  font-size: 13px;
  font-weight: 700;
  cursor: pointer;
}

.password-toggle:hover {
  background: var(--uw-yellow-soft);
}

.password-toggle:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: -3px;
}

.login-foot {
  margin: 18px 0 0;
  color: var(--uw-muted);
  font-size: 12px;
  line-height: 1.6;
}
</style>
