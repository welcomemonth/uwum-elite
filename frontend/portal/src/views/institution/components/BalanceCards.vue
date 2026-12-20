<script setup lang="ts">
import type { institutionv1_InstitutionBalance } from "@/services";
import { formatMoney } from "@/utils/format";

defineProps<{
  balance: institutionv1_InstitutionBalance | null;
}>();
</script>

<template>
  <section class="balance-grid" aria-label="机构余额">
    <div class="stat stat--primary">
      <span class="stat-label">可提现余额</span>
      <strong class="stat-value">{{ formatMoney(balance?.availableAmount) }}</strong>
      <span class="stat-hint">结算后可用于提现</span>
    </div>
    <div class="stat">
      <span class="stat-label">待结算佣金</span>
      <strong class="stat-value">{{ formatMoney(balance?.pendingAmount) }}</strong>
      <span class="stat-hint">冻结中，暂不可提现</span>
    </div>
    <div class="stat">
      <span class="stat-label">提现中</span>
      <strong class="stat-value">{{ formatMoney(balance?.withdrawingAmount) }}</strong>
      <span class="stat-hint">审核 / 转账中冻结</span>
    </div>
    <div class="stat">
      <span class="stat-label">累计收入</span>
      <strong class="stat-value">{{ formatMoney(balance?.totalEarned) }}</strong>
      <span class="stat-hint">已结算生效佣金净额</span>
    </div>
    <div class="stat">
      <span class="stat-label">累计提现</span>
      <strong class="stat-value">{{ formatMoney(balance?.totalWithdrawn) }}</strong>
      <span class="stat-hint">累计已到账金额</span>
    </div>
  </section>
</template>

<style scoped>
.balance-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

@media (min-width: 768px) {
  .balance-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (min-width: 1100px) {
  .balance-grid {
    grid-template-columns: repeat(5, minmax(0, 1fr));
  }
}

.stat {
  display: grid;
  gap: 4px;
  padding: 16px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-card);
  align-content: start;
}

.stat--primary {
  background: var(--uw-yellow);
}

.stat-label {
  color: var(--uw-muted);
  font-size: 12px;
  font-weight: 700;
  line-height: 1.4;
}

.stat--primary .stat-label,
.stat--primary .stat-hint {
  color: rgba(18, 18, 23, 0.68);
}

.stat-value {
  color: var(--uw-ink);
  font-size: 24px;
  font-weight: 800;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
  word-break: break-all;
}

@media (min-width: 1100px) {
  .stat-value {
    font-size: 22px;
  }
}

.stat-hint {
  color: var(--uw-muted);
  font-size: 11px;
  line-height: 1.4;
}
</style>
