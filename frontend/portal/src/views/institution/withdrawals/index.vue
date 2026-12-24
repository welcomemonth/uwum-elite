<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import {
  services,
  type institutionv1_InstitutionBalance,
  type institutionv1_InstitutionPayoutAccount,
  type institutionv1_InstitutionWithdrawal
} from "@/services";
import { errorTextOf, usePagedList } from "@/composables/usePagedList";
import { useToast } from "@/composables/useToast";
import { useInstitutionStore } from "@/store/modules/institution";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import { formatMoney, formatTime, yuanToCents } from "@/utils/format";
import {
  PAYOUT_CHANNEL_LABELS,
  WITHDRAWAL_STATUS_LABELS,
  labelOf,
  statusTagClass,
  toOptions
} from "@/utils/institutionLabels";

const store = useInstitutionStore();
const { toastMessage, toast } = useToast();
const canOperate = computed(() => store.institution?.status === "active");

const statusFilter = ref("");
const balance = ref<institutionv1_InstitutionBalance | null>(null);
const accounts = ref<institutionv1_InstitutionPayoutAccount[]>([]);

const usableAccounts = computed(() =>
  [...accounts.value]
    .filter(item => item.status === "active" && item.verified)
    .sort((a, b) => Number(!!b.isDefault) - Number(!!a.isDefault))
);

const { rows, loading, loadingMore, error, nextToken, reload, loadMore } =
  usePagedList<institutionv1_InstitutionWithdrawal>(async pageToken => {
    const res =
      await services.institutionWithdrawal.ListMyInstitutionWithdrawals({
        pageSize: 20,
        pageToken,
        filter: undefined,
        orderBy: "created_at desc",
        institutionId: undefined,
        status: statusFilter.value || undefined
      });
    return { items: res.withdrawals ?? [], nextToken: res.nextPageToken };
  });

async function loadBalance() {
  try {
    balance.value = await services.institutionBalance.GetMyInstitutionBalance(
      {}
    );
  } catch {
    // 余额展示失败不阻塞提现记录查看
  }
}

async function loadAccounts() {
  try {
    const res =
      await services.institutionPayoutAccount.ListMyInstitutionPayoutAccounts({
        pageSize: 100,
        pageToken: undefined,
        filter: undefined,
        orderBy: "created_at desc"
      });
    accounts.value = res.accounts ?? [];
  } catch {
    accounts.value = [];
  }
}

function accountLabel(item: institutionv1_InstitutionPayoutAccount): string {
  const channel = labelOf(PAYOUT_CHANNEL_LABELS, item.channel);
  const info =
    item.channel === "wx_transfer"
      ? `${item.payeeNameMasked || "-"} · ${item.wxOpenidMasked || "-"}`
      : `${item.bankName || "-"} · ${item.bankAccountMasked || "-"}`;
  return `${channel} · ${info}${item.isDefault ? " · 默认" : ""}`;
}

const formOpen = ref(false);
const submitting = ref(false);
const formError = ref("");
const form = reactive({
  amount: "",
  payoutAccountId: "",
  remark: "",
  requestId: ""
});

function newRequestId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) {
    return crypto.randomUUID();
  }
  return `wd-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

async function openCreate() {
  formError.value = "";
  await Promise.all([loadBalance(), loadAccounts()]);
  form.amount = "";
  form.remark = "";
  form.requestId = newRequestId();
  const defaultAccount =
    usableAccounts.value.find(item => item.isDefault) ||
    usableAccounts.value[0];
  form.payoutAccountId = defaultAccount?.id || "";
  formOpen.value = true;
}

async function submitWithdrawal() {
  formError.value = "";
  if (!canOperate.value) {
    formError.value = "机构当前状态不可申请提现";
    return;
  }
  // type="number" 的 v-model 会自动把输入转成 number，这里统一转回字符串再校验
  const rawAmount = String(form.amount ?? "").trim();
  const amountYuan = Number(rawAmount);
  if (!rawAmount || Number.isNaN(amountYuan) || amountYuan <= 0) {
    formError.value = "请输入正确的提现金额";
    return;
  }
  const amount = yuanToCents(amountYuan);
  const available = Number(balance.value?.availableAmount ?? 0);
  if (amount > available) {
    formError.value = "提现金额超过可提现余额";
    return;
  }
  if (!form.payoutAccountId) {
    formError.value = "请选择已核验的收款账户";
    return;
  }
  if (submitting.value) return;
  submitting.value = true;
  try {
    await services.institutionWithdrawal.CreateMyInstitutionWithdrawal({
      amount,
      requestId: form.requestId,
      payoutAccountId: form.payoutAccountId,
      remark: form.remark.trim() || undefined
    });
    formOpen.value = false;
    toast("提现申请已提交，等待平台审核");
    await Promise.all([reload(), loadBalance()]);
  } catch (e) {
    formError.value = errorTextOf(e, "提交失败，请稍后重试");
  } finally {
    submitting.value = false;
  }
}

function payoutDetail(item: institutionv1_InstitutionWithdrawal): string {
  if (item.payoutChannel === "wx_transfer") {
    return `${item.payoutNameMasked || "-"} · ${item.payoutOpenidMasked || "-"}`;
  }
  if (!item.payoutInfo) return item.payoutNameMasked || "-";
  try {
    const info = JSON.parse(item.payoutInfo) as Record<string, string>;
    return [
      info.bank_name,
      info.bank_holder,
      info.bank_account,
      item.payoutNameMasked
    ]
      .filter(Boolean)
      .join(" · ");
  } catch {
    return item.payoutInfo;
  }
}

function resetFilters() {
  statusFilter.value = "";
  reload();
}

onMounted(() => {
  loadBalance();
  loadAccounts();
  reload();
});
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="提现管理"
      subtitle="申请提现并跟踪平台审核与打款进度；提现申请提交后立即冻结对应余额。"
    >
      <template #actions>
        <button
          type="button"
          class="uw-btn uw-btn--primary"
          :disabled="!canOperate"
          @click="openCreate"
        >
          申请提现
        </button>
      </template>
    </PageHeader>

    <section class="uw-card withdraw-summary">
      <div class="summary-item">
        <span class="uw-kv-label">可提现余额</span>
        <strong class="summary-value uw-mono">
          {{ formatMoney(balance?.availableAmount) }}
        </strong>
      </div>
      <div class="summary-item">
        <span class="uw-kv-label">提现中</span>
        <strong class="summary-value summary-value--sm uw-mono">
          {{ formatMoney(balance?.withdrawingAmount) }}
        </strong>
      </div>
      <p class="uw-hint summary-hint">
        收款账户需先经平台核验通过；提现申请提交后进入平台审核，审核通过并打款成功后将计入累计提现。
      </p>
    </section>

    <section class="uw-card">
      <div class="uw-toolbar">
        <div class="uw-field">
          <label class="uw-label" for="withdrawal-status">提现状态</label>
          <select id="withdrawal-status" v-model="statusFilter" class="uw-select">
            <option value="">全部状态</option>
            <option
              v-for="item in toOptions(WITHDRAWAL_STATUS_LABELS)"
              :key="item.value"
              :value="item.value"
            >
              {{ item.label }}
            </option>
          </select>
        </div>
        <button
          type="button"
          class="uw-btn uw-btn--primary"
          :disabled="loading"
          @click="reload"
        >
          {{ loading ? "查询中…" : "查询" }}
        </button>
        <button
          type="button"
          class="uw-btn uw-btn--secondary"
          :disabled="loading"
          @click="resetFilters"
        >
          重置
        </button>
      </div>
    </section>

    <div v-if="error" class="uw-error">{{ error }}</div>

    <div v-if="loading" class="uw-state uw-error-state">
      <div class="uw-spinner" />
      <p>正在加载提现记录…</p>
    </div>

    <div v-else-if="!rows.length && !error" class="uw-state uw-error-state">
      <div class="uw-state-icon">提</div>
      <h1>暂无提现记录</h1>
      <p>可提现余额大于 0 且已有核验通过的收款账户时，即可申请提现。</p>
    </div>

    <template v-else-if="rows.length">
      <section class="uw-list">
        <article v-for="item in rows" :key="item.id" class="uw-item">
          <div class="uw-item-head">
            <div class="uw-item-title">
              {{ item.withdrawalNo || "提现申请" }}
              <span class="withdraw-amount uw-mono">
                {{ formatMoney(item.amount) }}
              </span>
            </div>
            <span class="uw-tag" :class="statusTagClass(item.status)">
              {{ labelOf(WITHDRAWAL_STATUS_LABELS, item.status) }}
            </span>
          </div>
          <div class="uw-item-grid">
            <div class="uw-kv">
              <span class="uw-kv-label">申请金额</span>
              <span class="uw-kv-value uw-mono uw-kv-value--strong">
                {{ formatMoney(item.amount) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">手续费</span>
              <span class="uw-kv-value uw-mono">
                {{ formatMoney(item.fee) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">实际到账</span>
              <span class="uw-kv-value uw-mono uw-kv-value--strong">
                {{ formatMoney(item.actualAmount) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">收款渠道</span>
              <span class="uw-kv-value">
                {{ labelOf(PAYOUT_CHANNEL_LABELS, item.payoutChannel) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">收款信息</span>
              <span class="uw-kv-value uw-break">
                {{ payoutDetail(item) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">提交时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.createdAt) }}
              </span>
            </div>
            <div v-if="item.approvedAt" class="uw-kv">
              <span class="uw-kv-label">审核时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.approvedAt) }}
              </span>
            </div>
            <div v-if="item.paidAt" class="uw-kv">
              <span class="uw-kv-label">到账时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.paidAt) }}
              </span>
            </div>
            <div v-if="item.failedAt" class="uw-kv">
              <span class="uw-kv-label">失败时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.failedAt) }}
              </span>
            </div>
            <div v-if="item.rejectReason" class="uw-kv">
              <span class="uw-kv-label">驳回原因</span>
              <span class="uw-kv-value">{{ item.rejectReason }}</span>
            </div>
            <div v-if="item.failReason" class="uw-kv">
              <span class="uw-kv-label">失败原因</span>
              <span class="uw-kv-value">{{ item.failReason }}</span>
            </div>
            <div v-if="item.remark" class="uw-kv">
              <span class="uw-kv-label">备注</span>
              <span class="uw-kv-value">{{ item.remark }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">提现单 ID</span>
              <span class="uw-kv-value uw-break">{{ item.id || "-" }}</span>
            </div>
          </div>
        </article>
      </section>

      <div v-if="nextToken" class="uw-list-foot">
        <button
          type="button"
          class="uw-btn uw-btn--secondary"
          :disabled="loadingMore"
          @click="loadMore"
        >
          {{ loadingMore ? "加载中…" : "加载更多" }}
        </button>
      </div>
    </template>

    <div
      v-if="formOpen"
      class="uw-modal-mask"
      @click.self="!submitting && (formOpen = false)"
    >
      <div class="uw-modal-panel" role="dialog" aria-modal="true">
        <h3 class="modal-title">申请提现</h3>
        <p class="modal-desc">
          当前可提现余额：{{ formatMoney(balance?.availableAmount) }}
        </p>

        <div v-if="!usableAccounts.length" class="uw-notice uw-notice--purple">
          暂无已核验的收款账户，请先前往
          <router-link
            to="/institution/payout-accounts"
            class="notice-link"
            @click="formOpen = false"
          >
            收款账户
          </router-link>
          页面添加并等待平台核验。
        </div>

        <form class="withdraw-form" @submit.prevent="submitWithdrawal">
          <div class="uw-field">
            <label class="uw-label" for="withdraw-amount">
              提现金额（元）<span class="uw-req">*</span>
            </label>
            <input
              id="withdraw-amount"
              v-model="form.amount"
              class="uw-input uw-mono"
              type="number"
              inputmode="decimal"
              min="0.01"
              step="0.01"
              placeholder="例如 100.00"
            />
            <p class="uw-hint">
              实际到账 = 提现金额 - 平台手续费（以平台显示与审核为准）。按微信商家转账规则，单笔实际转账金额满
              2000 元时需校验收款人真实姓名，请确保收款账户填写的姓名与微信实名一致。
            </p>
          </div>

          <div class="uw-field">
            <label class="uw-label" for="withdraw-account">
              收款账户<span class="uw-req">*</span>
            </label>
            <select
              id="withdraw-account"
              v-model="form.payoutAccountId"
              class="uw-select"
              :disabled="!usableAccounts.length"
            >
              <option value="" disabled>请选择已核验的收款账户</option>
              <option
                v-for="account in usableAccounts"
                :key="account.id"
                :value="account.id"
              >
                {{ accountLabel(account) }}
              </option>
            </select>
          </div>

          <div class="uw-field">
            <label class="uw-label" for="withdraw-remark">备注</label>
            <textarea
              id="withdraw-remark"
              v-model="form.remark"
              class="uw-textarea"
              placeholder="可选，填写提现说明"
              maxlength="200"
            />
          </div>

          <div v-if="formError" class="uw-error">{{ formError }}</div>
          <div class="modal-actions">
            <button
              type="button"
              class="uw-btn uw-btn--secondary"
              :disabled="submitting"
              @click="formOpen = false"
            >
              取消
            </button>
            <button
              type="submit"
              class="uw-btn uw-btn--primary"
              :disabled="submitting || !usableAccounts.length"
            >
              {{ submitting ? "提交中…" : "提交申请" }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <div v-if="toastMessage" class="uw-toast" role="status">
      {{ toastMessage }}
    </div>
  </div>
</template>

<style scoped>
.withdraw-summary {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 20px;
  align-items: start;
}

@media (min-width: 768px) {
  .withdraw-summary {
    grid-template-columns: repeat(2, minmax(0, 200px)) minmax(0, 1fr);
    align-items: center;
  }
}

.summary-item {
  display: grid;
  gap: 4px;
}

.summary-value {
  font-size: 24px;
  font-weight: 800;
  line-height: 1.2;
  word-break: break-all;
}

.summary-value--sm {
  font-size: 18px;
}

.summary-hint {
  grid-column: 1 / -1;
}

@media (min-width: 768px) {
  .summary-hint {
    grid-column: auto;
  }
}

.withdraw-amount {
  padding: 2px 8px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  font-size: 14px;
  font-weight: 800;
}

.modal-title {
  margin: 0 0 8px;
  font-size: 20px;
  font-weight: 800;
  line-height: 1.3;
}

.modal-desc {
  margin: 0 0 16px;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.6;
}

.notice-link {
  color: var(--uw-purple);
  font-weight: 700;
  text-decoration: underline;
  text-underline-offset: 3px;
}

.withdraw-form {
  display: grid;
  gap: 16px;
  margin-top: 16px;
}

.modal-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
</style>
