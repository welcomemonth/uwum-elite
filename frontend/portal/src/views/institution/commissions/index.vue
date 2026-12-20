<script setup lang="ts">
import { onMounted, ref } from "vue";
import {
  services,
  type institutionv1_InstitutionCommission
} from "@/services";
import { usePagedList } from "@/composables/usePagedList";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import { formatMoney, formatRate, formatTime } from "@/utils/format";
import {
  COMMISSION_STATUS_LABELS,
  labelOf,
  statusTagClass,
  toOptions
} from "@/utils/institutionLabels";

const status = ref("");
const eventId = ref("");
const orderId = ref("");

const { rows, loading, loadingMore, error, nextToken, reload, loadMore } =
  usePagedList<institutionv1_InstitutionCommission>(async pageToken => {
    const res =
      await services.institutionCommission.ListMyInstitutionCommissions({
        pageSize: 20,
        pageToken,
        filter: undefined,
        orderBy: "created_at desc",
        institutionId: undefined,
        eventId: eventId.value.trim() || undefined,
        status: status.value || undefined,
        orderId: orderId.value.trim() || undefined
      });
    return { items: res.commissions ?? [], nextToken: res.nextPageToken };
  });

function resetFilters() {
  status.value = "";
  eventId.value = "";
  orderId.value = "";
  reload();
}

onMounted(reload);
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="佣金明细"
      subtitle="订单支付成功并产生有效归属后自动计提返点佣金。"
    />

    <section class="uw-card">
      <div class="uw-toolbar">
        <div class="uw-field">
          <label class="uw-label" for="commission-status">佣金状态</label>
          <select id="commission-status" v-model="status" class="uw-select">
            <option value="">全部状态</option>
            <option
              v-for="item in toOptions(COMMISSION_STATUS_LABELS)"
              :key="item.value"
              :value="item.value"
            >
              {{ item.label }}
            </option>
          </select>
        </div>
        <div class="uw-field">
          <label class="uw-label" for="commission-event">赛事 ID</label>
          <input
            id="commission-event"
            v-model="eventId"
            class="uw-input"
            type="text"
            placeholder="可选，输入赛事 UUID"
            autocomplete="off"
            @keyup.enter="reload"
          />
        </div>
        <div class="uw-field">
          <label class="uw-label" for="commission-order">订单 ID</label>
          <input
            id="commission-order"
            v-model="orderId"
            class="uw-input"
            type="text"
            placeholder="可选，输入订单 UUID"
            autocomplete="off"
            @keyup.enter="reload"
          />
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
      <p>正在加载佣金明细…</p>
    </div>

    <div v-else-if="!rows.length && !error" class="uw-state uw-error-state">
      <div class="uw-state-icon">佣</div>
      <h1>暂无佣金记录</h1>
      <p>学员归属生效并完成订单支付后，平台会自动生成对应的返点佣金。</p>
    </div>

    <template v-else-if="rows.length">
      <section class="uw-list">
        <article v-for="item in rows" :key="item.id" class="uw-item">
          <div class="uw-item-head">
            <div class="uw-item-title">
              {{ item.playerNameSnapshot || "佣金记录" }}
              <span class="commission-amount uw-mono">
                {{ formatMoney(item.commissionAmount) }}
              </span>
            </div>
            <span class="uw-tag" :class="statusTagClass(item.status)">
              {{ labelOf(COMMISSION_STATUS_LABELS, item.status) }}
            </span>
          </div>
          <div class="uw-item-grid">
            <div class="uw-kv">
              <span class="uw-kv-label">计佣基数</span>
              <span class="uw-kv-value uw-mono uw-kv-value--strong">
                {{ formatMoney(item.baseAmount) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">返点比例</span>
              <span class="uw-kv-value uw-mono">
                {{ formatRate(item.commissionRate) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">应计佣金</span>
              <span class="uw-kv-value uw-mono uw-kv-value--strong">
                {{ formatMoney(item.commissionAmount) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">已冲正</span>
              <span class="uw-kv-value uw-mono">
                {{ formatMoney(item.reversedAmount) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">赛事 ID</span>
              <span class="uw-kv-value uw-break">{{ item.eventId || "-" }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">订单 ID</span>
              <span class="uw-kv-value uw-break">{{ item.orderId || "-" }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">创建时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.createdAt) }}
              </span>
            </div>
            <div v-if="item.settledAt" class="uw-kv">
              <span class="uw-kv-label">结算时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.settledAt) }}
              </span>
            </div>
            <div v-if="item.canceledAt" class="uw-kv">
              <span class="uw-kv-label">取消时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.canceledAt) }}
              </span>
            </div>
            <div v-if="item.cancelReason" class="uw-kv">
              <span class="uw-kv-label">取消原因</span>
              <span class="uw-kv-value">{{ item.cancelReason }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">佣金 ID</span>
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
.commission-amount {
  padding: 2px 8px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  font-size: 14px;
  font-weight: 800;
}
</style>
