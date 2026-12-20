<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  services,
  type institutionv1_InstitutionBalance
} from "@/services";
import { errorTextOf } from "@/composables/usePagedList";
import { useToast } from "@/composables/useToast";
import { useInstitutionStore } from "@/store/modules/institution";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import BalanceCards from "@/views/institution/components/BalanceCards.vue";
import ConfirmDialog from "@/views/institution/components/ConfirmDialog.vue";
import WechatQrDialog from "@/views/institution/components/WechatQrDialog.vue";
import { formatRate, formatTime } from "@/utils/format";
import {
  isWechatBrowser,
  wechatErrorMessage,
  type WechatFlowStatus
} from "@/utils/institutionWechat";
import {
  ACCOUNT_STATUS_LABELS,
  INSTITUTION_STATUS_LABELS,
  labelOf,
  statusTagClass
} from "@/utils/institutionLabels";

const route = useRoute();
const router = useRouter();
const store = useInstitutionStore();
const { toastMessage, toast } = useToast();

const bindLoading = ref(false);
const unbindConfirmOpen = ref(false);
const unbinding = ref(false);
const qrDialog = reactive({
  open: false,
  title: "绑定微信",
  description: "请使用微信扫一扫绑定当前机构账号",
  authorizeUrl: "",
  flowId: ""
});

const balance = ref<institutionv1_InstitutionBalance | null>(null);
const balanceLoading = ref(true);
const balanceError = ref("");

const institution = computed(() => store.institution);
const account = computed(() => store.account);

const quickLinks = [
  {
    to: "/institution/attributions",
    title: "学员归属",
    desc: "查看本机构在各项赛事中的生效归属"
  },
  {
    to: "/institution/claims",
    title: "学生认领",
    desc: "提交认领申请，把学员关联到本机构"
  },
  {
    to: "/institution/commissions",
    title: "佣金明细",
    desc: "查看逐笔订单的返点佣金与结算状态"
  },
  {
    to: "/institution/balance",
    title: "余额与流水",
    desc: "查看三桶余额与全部资金流水"
  },
  {
    to: "/institution/withdrawals",
    title: "提现管理",
    desc: "申请提现并跟踪审核与打款进度"
  },
  {
    to: "/institution/payout-accounts",
    title: "收款账户",
    desc: "维护微信转账 / 对公收款账户"
  }
];

async function loadBalance() {
  balanceLoading.value = true;
  balanceError.value = "";
  try {
    balance.value = await services.institutionBalance.GetMyInstitutionBalance(
      {}
    );
  } catch (error) {
    balanceError.value = errorTextOf(error, "余额加载失败，请稍后重试");
  } finally {
    balanceLoading.value = false;
  }
}

async function copyReferral() {
  const code = institution.value?.referralCode;
  if (!code) return;
  try {
    await navigator.clipboard.writeText(code);
    toast("已复制推荐码");
  } catch {
    toast("复制失败，请手动选择复制");
  }
}

async function startWechatBind() {
  if (bindLoading.value) return;
  bindLoading.value = true;
  const useQr = !isWechatBrowser();
  try {
    const res = await services.institutionAccount.StartWechatBind({
      redirectPath: "/institution/overview",
      qr: useQr
    });
    if (!res.authorizeUrl) {
      toast("未获取到微信授权地址，请稍后重试");
      bindLoading.value = false;
      return;
    }
    if (useQr) {
      if (!res.flowId) {
        toast("未获取到授权流程标识，请稍后重试");
        bindLoading.value = false;
        return;
      }
      qrDialog.title = "微信扫码绑定";
      qrDialog.description = "请使用微信扫一扫绑定当前机构账号";
      qrDialog.authorizeUrl = res.authorizeUrl;
      qrDialog.flowId = res.flowId;
      qrDialog.open = true;
      bindLoading.value = false;
      return;
    }
    window.location.href = res.authorizeUrl;
  } catch (error) {
    toast(errorTextOf(error, "发起微信绑定失败，请稍后重试"));
    bindLoading.value = false;
  }
}

async function handleBindQrSuccess(_payload: WechatFlowStatus) {
  qrDialog.open = false;
  try {
    await store.fetchCurrent(true);
    toast("微信绑定成功，现在可以使用微信登录");
  } catch (error) {
    toast(errorTextOf(error, "刷新机构信息失败，请稍后重试"));
  }
}

function handleBindQrError(code: string) {
  qrDialog.open = false;
  toast(wechatErrorMessage(code));
}

async function unbindWechat() {
  if (unbinding.value) return;
  unbinding.value = true;
  try {
    await services.institutionAccount.UnbindWechat({});
    await store.fetchCurrent(true);
    unbindConfirmOpen.value = false;
    toast("已解绑微信");
  } catch (error) {
    toast(errorTextOf(error, "解绑微信失败，请稍后重试"));
  } finally {
    unbinding.value = false;
  }
}

async function handleWechatCallback() {
  const bindResult = String(route.query.wx_bind || "");
  const wxError = String(route.query.wx_error || "");
  if (!bindResult && !wxError) return;
  if (bindResult === "success") {
    await store.fetchCurrent(true);
    toast("微信绑定成功，现在可以使用微信登录");
  } else if (wxError) {
    toast(wechatErrorMessage(wxError));
  }
  const query = { ...route.query };
  delete query.wx_bind;
  delete query.wx_error;
  await router.replace({ path: route.path, query });
}

onMounted(() => {
  loadBalance();
  handleWechatCallback();
});
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="机构概览"
      subtitle="查看机构资料、推荐码与账户余额概览。"
    />

    <section class="uw-card overview-section">
      <div class="section-head">
        <h2 class="uw-section-title">资金概览</h2>
        <button
          type="button"
          class="uw-btn uw-btn--secondary uw-btn--sm"
          :disabled="balanceLoading"
          @click="loadBalance"
        >
          {{ balanceLoading ? "刷新中…" : "刷新" }}
        </button>
      </div>
      <div v-if="balanceError" class="uw-error">{{ balanceError }}</div>
      <div v-else-if="balanceLoading" class="balance-loading">
        <div class="uw-spinner" />
      </div>
      <BalanceCards v-else :balance="balance" />
    </section>

    <div class="overview-grid">
      <section class="uw-card">
        <div class="section-head">
          <h2 class="uw-section-title">机构资料</h2>
          <span
            v-if="institution?.status"
            class="uw-tag"
            :class="statusTagClass(institution.status)"
          >
            {{ labelOf(INSTITUTION_STATUS_LABELS, institution.status) }}
          </span>
        </div>
        <div class="info-grid">
          <div class="uw-kv">
            <span class="uw-kv-label">机构名称</span>
            <span class="uw-kv-value">{{ institution?.name || "-" }}</span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">机构简称</span>
            <span class="uw-kv-value">{{ institution?.shortName || "-" }}</span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">推荐码</span>
            <span class="uw-kv-value referral-value">
              <span>{{ institution?.referralCode || "-" }}</span>
              <button
                v-if="institution?.referralCode"
                type="button"
                class="uw-btn uw-btn--secondary uw-btn--sm copy-btn"
                @click="copyReferral"
              >
                复制
              </button>
            </span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">默认返点比例</span>
            <span class="uw-kv-value uw-mono">
              {{ formatRate(institution?.commissionRate) }}
            </span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">联系人</span>
            <span class="uw-kv-value">{{ institution?.contactName || "-" }}</span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">联系电话</span>
            <span class="uw-kv-value uw-mono">
              {{ institution?.contactPhone || "-" }}
            </span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">创建时间</span>
            <span class="uw-kv-value uw-mono">
              {{ formatTime(institution?.createdAt) }}
            </span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">机构 ID</span>
            <span class="uw-kv-value uw-break">
              {{ institution?.id || "-" }}
            </span>
          </div>
        </div>
      </section>

      <section class="uw-card">
        <div class="section-head">
          <h2 class="uw-section-title">登录账号</h2>
          <span
            v-if="account?.status"
            class="uw-tag"
            :class="statusTagClass(account.status)"
          >
            {{ labelOf(ACCOUNT_STATUS_LABELS, account.status) }}
          </span>
        </div>
        <div class="info-grid">
          <div class="uw-kv">
            <span class="uw-kv-label">显示名称</span>
            <span class="uw-kv-value">{{ account?.displayName || "-" }}</span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">登录手机号</span>
            <span class="uw-kv-value uw-mono">
              {{ account?.loginPhoneMasked || "-" }}
            </span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">最近登录</span>
            <span class="uw-kv-value uw-mono">
              {{ formatTime(account?.lastLoginAt) }}
            </span>
          </div>
          <div class="uw-kv">
            <span class="uw-kv-label">账号 ID</span>
            <span class="uw-kv-value uw-break">{{ account?.id || "-" }}</span>
          </div>
        </div>
        <div class="wechat-bind-row">
          <div class="wechat-info">
            <img
              v-if="account?.wechatBound && account?.wechatAvatarUrl"
              :src="account.wechatAvatarUrl"
              alt="微信头像"
              class="wechat-avatar"
            />
            <div v-else class="wechat-avatar wechat-avatar--empty">微</div>
            <div class="wechat-text">
              <span class="uw-kv-label">微信绑定</span>
              <span v-if="account?.wechatBound" class="uw-kv-value">
                {{ account.wechatNickname || "已绑定微信" }}
              </span>
              <span v-else class="uw-kv-value uw-muted">未绑定微信</span>
            </div>
          </div>
          <button
            v-if="!account?.wechatBound"
            type="button"
            class="uw-btn uw-btn--primary uw-btn--sm"
            :disabled="bindLoading"
            @click="startWechatBind"
          >
            {{ bindLoading ? "跳转中…" : "绑定微信" }}
          </button>
          <button
            v-else
            type="button"
            class="uw-btn uw-btn--secondary uw-btn--sm"
            :disabled="unbinding"
            @click="unbindConfirmOpen = true"
          >
            解绑微信
          </button>
        </div>
        <p class="uw-hint account-hint">
          账号手机号与密码由赛事组委会统一维护；绑定微信公众号后，可在登录页直接使用微信登录。
        </p>
      </section>
    </div>

    <section>
      <h2 class="uw-section-title quick-title">快捷入口</h2>
      <div class="quick-grid">
        <router-link
          v-for="item in quickLinks"
          :key="item.to"
          :to="item.to"
          class="quick-link"
        >
          <span class="quick-title-text">{{ item.title }}</span>
          <span class="quick-desc">{{ item.desc }}</span>
          <span class="quick-arrow" aria-hidden="true">→</span>
        </router-link>
      </div>
    </section>

    <WechatQrDialog
      :open="qrDialog.open"
      :title="qrDialog.title"
      :description="qrDialog.description"
      :authorize-url="qrDialog.authorizeUrl"
      :flow-id="qrDialog.flowId"
      @success="handleBindQrSuccess"
      @error="handleBindQrError"
      @cancel="qrDialog.open = false"
    />

    <ConfirmDialog
      :open="unbindConfirmOpen"
      title="解绑微信"
      message="解绑后将无法使用该微信登录当前机构账号，确定继续吗？"
      confirm-text="解绑"
      :danger="true"
      :loading="unbinding"
      @confirm="unbindWechat"
      @cancel="unbindConfirmOpen = false"
    />

    <div v-if="toastMessage" class="uw-toast" role="status">
      {{ toastMessage }}
    </div>
  </div>
</template>

<style scoped>
.overview-section {
  display: grid;
  gap: 16px;
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  margin-bottom: 14px;
}

.overview-section .section-head {
  margin-bottom: 0;
}

.balance-loading {
  padding: 20px 0;
}

.overview-grid {
  display: grid;
  gap: 16px;
}

@media (min-width: 900px) {
  .overview-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
  }
}

.info-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 16px;
}

.referral-value {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.copy-btn {
  min-height: 30px;
  padding: 0 10px;
  font-size: 12px;
}

.wechat-bind-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 12px;
  margin-top: 16px;
  padding: 12px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-bg);
}

.wechat-info {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.wechat-avatar {
  flex: none;
  width: 40px;
  height: 40px;
  border: 2px solid var(--uw-ink);
  object-fit: cover;
}

.wechat-avatar--empty {
  display: grid;
  place-items: center;
  background: var(--uw-yellow);
  color: var(--uw-ink);
  font-size: 16px;
  font-weight: 800;
}

.wechat-text {
  display: grid;
  gap: 2px;
  min-width: 0;
}

.account-hint {
  margin-top: 12px;
}

.quick-title {
  margin-bottom: 12px;
}

.quick-grid {
  display: grid;
  grid-template-columns: repeat(1, minmax(0, 1fr));
  gap: 12px;
}

@media (min-width: 640px) {
  .quick-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (min-width: 1100px) {
  .quick-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

.quick-link {
  position: relative;
  display: grid;
  gap: 4px;
  padding: 16px 40px 16px 16px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-card);
  color: var(--uw-ink);
  text-decoration: none;
  transition: background-color 0.15s ease;
}

.quick-link:hover {
  background: var(--uw-yellow-soft);
}

.quick-link:focus-visible {
  outline: 3px solid var(--uw-purple);
  outline-offset: 2px;
}

.quick-title-text {
  font-size: 16px;
  font-weight: 800;
  line-height: 1.35;
}

.quick-desc {
  color: var(--uw-muted);
  font-size: 12px;
  line-height: 1.5;
}

.quick-arrow {
  position: absolute;
  top: 50%;
  right: 16px;
  font-size: 18px;
  font-weight: 700;
  transform: translateY(-50%);
}
</style>
