<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import {
  services,
  type institutionv1_InstitutionBalance
} from "@/services";
import { errorTextOf } from "@/composables/usePagedList";
import { useToast } from "@/composables/useToast";
import { useInstitutionStore } from "@/store/modules/institution";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import BalanceCards from "@/views/institution/components/BalanceCards.vue";
import { formatRate, formatTime } from "@/utils/format";
import {
  ACCOUNT_STATUS_LABELS,
  INSTITUTION_STATUS_LABELS,
  labelOf,
  statusTagClass
} from "@/utils/institutionLabels";

const store = useInstitutionStore();
const { toastMessage, toast } = useToast();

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

onMounted(loadBalance);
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
        <p class="uw-hint account-hint">
          账号手机号与密码由赛事组委会统一维护，如需变更请联系组委会。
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

.account-hint {
  margin-top: 16px;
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
