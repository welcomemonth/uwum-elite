<script setup lang="ts">
import { onMounted, ref } from "vue";
import {
  services,
  type institutionv1_InstitutionBalance,
  type institutionv1_InstitutionBalanceLog
} from "@/services";
import { errorTextOf, usePagedList } from "@/composables/usePagedList";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import BalanceCards from "@/views/institution/components/BalanceCards.vue";
import { changeText, formatMoney, formatTime } from "@/utils/format";
import {
  BALANCE_LOG_TYPE_LABELS,
  REF_TYPE_LABELS,
  labelOf,
  toOptions
} from "@/utils/institutionLabels";

const balance = ref<institutionv1_InstitutionBalance | null>(null);
const balanceLoading = ref(true);
const balanceError = ref("");
const logType = ref("");

const { rows, loading, loadingMore, error, nextToken, reload, loadMore } =
  usePagedList<institutionv1_InstitutionBalanceLog>(async pageToken => {
    const res =
      await services.institutionBalance.ListMyInstitutionBalanceLogs({
        pageSize: 20,
        pageToken,
        filter: undefined,
        orderBy: "created_at desc",
        institutionId: undefined,
        type: logType.value || undefined,
        refType: undefined,
        refId: undefined
      });
    return { items: res.logs ?? [], nextToken: res.nextPageToken };
  });

async function loadBalance() {
  balanceLoading.value = true;
  balanceError.value = "";
  try {
    balance.value = await services.institutionBalance.GetMyInstitutionBalance(
      {}
    );
  } catch (e) {
    balanceError.value = errorTextOf(e, "余额加载失败，请稍后重试");
  } finally {
    balanceLoading.value = false;
  }
}

function resetFilters() {
  logType.value = "";
  reload();
}

onMounted(() => {
  loadBalance();
  reload();
});
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="余额与流水"
      subtitle="查看机构三桶余额及全部资金变动流水。"
    />

    <section class="uw-card balance-section">
      <div class="section-head">
        <h2 class="uw-section-title">当前余额</h2>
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

    <section class="uw-card">
      <div class="uw-toolbar">
        <div class="uw-field">
          <label class="uw-label" for="balance-log-type">流水类型</label>
          <select id="balance-log-type" v-model="logType" class="uw-select">
            <option value="">全部类型</option>
            <option
              v-for="item in toOptions(BALANCE_LOG_TYPE_LABELS)"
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
      <p>正在加载余额流水…</p>
    </div>

    <div v-else-if="!rows.length && !error" class="uw-state uw-error-state">
      <div class="uw-state-icon">流</div>
      <h1>暂无余额流水</h1>
      <p>佣金计提、结算、冲正与提现操作产生的资金变动会记录在这里。</p>
    </div>

    <template v-else-if="rows.length">
      <section class="uw-list">
        <article v-for="item in rows" :key="item.id" class="uw-item">
          <div class="uw-item-head">
            <div class="uw-item-title">
              <span class="uw-tag uw-tag--soft">
                {{ labelOf(BALANCE_LOG_TYPE_LABELS, item.type) }}
              </span>
              <span class="log-amount uw-mono">
                {{ formatMoney(item.amount) }}
              </span>
            </div>
            <span class="uw-kv-value uw-muted uw-mono">
              {{ formatTime(item.createdAt) }}
            </span>
          </div>
          <div class="uw-item-grid">
            <div class="uw-kv">
              <span class="uw-kv-label">变动金额</span>
              <span class="uw-kv-value uw-mono uw-kv-value--strong">
                {{ formatMoney(item.amount) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">可提现余额</span>
              <span class="uw-kv-value uw-mono">
                {{ changeText(item.availableBefore, item.availableAfter) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">待结算佣金</span>
              <span class="uw-kv-value uw-mono">
                {{ changeText(item.pendingBefore, item.pendingAfter) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">提现中</span>
              <span class="uw-kv-value uw-mono">
                {{ changeText(item.withdrawingBefore, item.withdrawingAfter) }}
              </span>
            </div>
            <div v-if="item.refType" class="uw-kv">
              <span class="uw-kv-label">关联类型</span>
              <span class="uw-kv-value">
                {{ labelOf(REF_TYPE_LABELS, item.refType) }}
              </span>
            </div>
            <div v-if="item.refId" class="uw-kv">
              <span class="uw-kv-label">关联 ID</span>
              <span class="uw-kv-value uw-break">{{ item.refId }}</span>
            </div>
            <div v-if="item.remark" class="uw-kv">
              <span class="uw-kv-label">备注</span>
              <span class="uw-kv-value">{{ item.remark }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">流水 ID</span>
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
  </div>
</template>

<style scoped>
.balance-section {
  display: grid;
  gap: 16px;
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
}

.balance-loading {
  padding: 20px 0;
}

.log-amount {
  font-size: 16px;
  font-weight: 800;
}
</style>
