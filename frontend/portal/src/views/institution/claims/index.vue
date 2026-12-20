<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import {
  services,
  type institutionv1_InstitutionClaimableEvent,
  type institutionv1_InstitutionStudentClaim
} from "@/services";
import { errorTextOf, usePagedList } from "@/composables/usePagedList";
import { useToast } from "@/composables/useToast";
import { useInstitutionStore } from "@/store/modules/institution";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import ConfirmDialog from "@/views/institution/components/ConfirmDialog.vue";
import { formatTime } from "@/utils/format";
import {
  CLAIM_STATUS_LABELS,
  ID_TYPE_LABELS,
  labelOf,
  statusTagClass,
  toOptions
} from "@/utils/institutionLabels";

const store = useInstitutionStore();
const { toastMessage, toast } = useToast();
const canOperate = computed(() => store.institution?.status === "active");

const status = ref("");
const eventId = ref("");
const claimableEvents = ref<institutionv1_InstitutionClaimableEvent[]>([]);
const eventsLoading = ref(false);
const eventsError = ref("");

function eventName(id?: string | null): string {
  if (!id) return "-";
  const found = claimableEvents.value.find(item => item.id === id);
  return found?.name || id;
}

function eventOptionLabel(item: institutionv1_InstitutionClaimableEvent): string {
  const dateText = formatTime(item.eventDate || item.startAt);
  return dateText && dateText !== "-" ? `${item.name}（${dateText}）` : item.name || "";
}

async function loadClaimableEvents() {
  if (!canOperate.value) return;
  eventsLoading.value = true;
  eventsError.value = "";
  try {
    const res =
      await services.institutionClaim.ListInstitutionClaimableEvents({});
    claimableEvents.value = res.events ?? [];
  } catch (e) {
    claimableEvents.value = [];
    eventsError.value = errorTextOf(e, "可认领赛事加载失败，请稍后重试");
  } finally {
    eventsLoading.value = false;
  }
}

const { rows, loading, loadingMore, error, nextToken, reload, loadMore } =
  usePagedList<institutionv1_InstitutionStudentClaim>(async pageToken => {
    const res = await services.institutionClaim.ListInstitutionClaims({
      pageSize: 20,
      pageToken,
      status: status.value || undefined,
      eventId: eventId.value.trim() || undefined
    });
    return { items: res.claims ?? [], nextToken: res.nextPageToken };
  });

function resetFilters() {
  status.value = "";
  eventId.value = "";
  reload();
}

const applyOpen = ref(false);
const applying = ref(false);
const applyError = ref("");
const applyForm = reactive({
  eventId: "",
  playerName: "",
  idCard: "",
  idType: "id_card"
});

function openApply() {
  applyError.value = "";
  applyForm.eventId = "";
  applyForm.playerName = "";
  applyForm.idCard = "";
  applyForm.idType = "id_card";
  if (!claimableEvents.value.length) {
    loadClaimableEvents();
  }
  applyOpen.value = true;
}

async function submitApply() {
  applyError.value = "";
  if (!canOperate.value) {
    applyError.value = "机构当前状态不可提交认领申请";
    return;
  }
  const eventIdValue = applyForm.eventId.trim();
  const playerName = applyForm.playerName.trim();
  const idCard = applyForm.idCard.trim();
  if (!eventIdValue) {
    applyError.value = "请选择已结束的赛事";
    return;
  }
  if (!playerName) {
    applyError.value = "请输入选手姓名";
    return;
  }
  if (!idCard) {
    applyError.value = "请输入证件号";
    return;
  }
  if (applying.value) return;
  applying.value = true;
  try {
    await services.institutionClaim.ApplyInstitutionStudentClaim({
      eventId: eventIdValue,
      playerName,
      idCard,
      idType: applyForm.idType
    });
    applyOpen.value = false;
    toast("已提交认领申请，等待平台审核");
    await reload();
  } catch (e) {
    applyError.value = errorTextOf(e, "提交失败，请稍后重试");
  } finally {
    applying.value = false;
  }
}

const cancelTarget = ref<institutionv1_InstitutionStudentClaim | null>(null);
const cancelling = ref(false);

function askCancel(item: institutionv1_InstitutionStudentClaim) {
  cancelTarget.value = item;
}

async function confirmCancel() {
  const target = cancelTarget.value;
  if (!target?.id || cancelling.value) return;
  cancelling.value = true;
  try {
    await services.institutionClaim.CancelInstitutionStudentClaim({
      id: target.id
    });
    cancelTarget.value = null;
    toast("已取消认领申请");
    await reload();
  } catch (e) {
    toast(errorTextOf(e, "取消失败，请稍后重试"));
  } finally {
    cancelling.value = false;
  }
}

onMounted(() => {
  loadClaimableEvents();
  reload();
});
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="学生认领"
      subtitle="提交认领申请，平台审核通过后会建立学员归属并计入返点佣金。"
    >
      <template #actions>
        <button
          type="button"
          class="uw-btn uw-btn--primary"
          :disabled="!canOperate"
          @click="openApply"
        >
          提交认领申请
        </button>
      </template>
    </PageHeader>

    <section class="uw-card">
      <div class="uw-toolbar">
        <div class="uw-field">
          <label class="uw-label" for="claim-status">审核状态</label>
          <select id="claim-status" v-model="status" class="uw-select">
            <option value="">全部状态</option>
            <option
              v-for="item in toOptions(CLAIM_STATUS_LABELS)"
              :key="item.value"
              :value="item.value"
            >
              {{ item.label }}
            </option>
          </select>
        </div>
        <div class="uw-field">
          <label class="uw-label" for="claim-event">赛事</label>
          <select
            id="claim-event"
            v-model="eventId"
            class="uw-select"
            :disabled="eventsLoading"
          >
            <option value="">全部已结束赛事</option>
            <option
              v-for="item in claimableEvents"
              :key="item.id"
              :value="item.id"
            >
              {{ eventOptionLabel(item) }}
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

    <p class="uw-notice">
      仅<strong>比赛已结束</strong>的赛事可申请认领，请从赛事列表中选择；赛事结束后会自动出现在可选项中。
    </p>
    <div v-if="eventsError" class="uw-error">{{ eventsError }}</div>
    <div v-if="error" class="uw-error">{{ error }}</div>

    <div v-if="loading" class="uw-state uw-error-state">
      <div class="uw-spinner" />
      <p>正在加载认领申请…</p>
    </div>

    <div v-else-if="!rows.length && !error" class="uw-state uw-error-state">
      <div class="uw-state-icon">认</div>
      <h1>暂无认领申请</h1>
      <p>点击右上角「提交认领申请」，填写赛事与选手信息后等待平台审核。</p>
    </div>

    <template v-else-if="rows.length">
      <section class="uw-list">
        <article v-for="item in rows" :key="item.id" class="uw-item">
          <div class="uw-item-head">
            <div class="uw-item-title">
              {{ item.nameSnapshot || "认领申请" }}
            </div>
            <span class="uw-tag" :class="statusTagClass(item.status)">
              {{ labelOf(CLAIM_STATUS_LABELS, item.status) }}
            </span>
          </div>
          <div class="uw-item-grid">
            <div class="uw-kv">
              <span class="uw-kv-label">赛事</span>
              <span class="uw-kv-value uw-break">
                {{ eventName(item.eventId) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">选手 ID</span>
              <span class="uw-kv-value uw-break">
                {{ item.playerId || "-" }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">提交时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.createdAt) }}
              </span>
            </div>
            <div v-if="item.reviewedAt" class="uw-kv">
              <span class="uw-kv-label">审核时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.reviewedAt) }}
              </span>
            </div>
            <div v-if="item.rejectReason" class="uw-kv">
              <span class="uw-kv-label">驳回原因</span>
              <span class="uw-kv-value">{{ item.rejectReason }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">申请 ID</span>
              <span class="uw-kv-value uw-break">{{ item.id || "-" }}</span>
            </div>
          </div>
          <div v-if="item.status === 'pending'" class="uw-actions-row">
            <button
              type="button"
              class="uw-btn uw-btn--secondary uw-btn--sm"
              :disabled="!canOperate"
              @click="askCancel(item)"
            >
              取消申请
            </button>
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
      v-if="applyOpen"
      class="uw-modal-mask"
      @click.self="!applying && (applyOpen = false)"
    >
      <div class="uw-modal-panel" role="dialog" aria-modal="true">
        <h3 class="modal-title">提交认领申请</h3>
        <p class="modal-desc">
          证件号仅用于匹配已有选手档案；提交后需等待平台审核。
        </p>
        <form class="apply-form" @submit.prevent="submitApply">
          <div class="uw-field">
            <label class="uw-label" for="apply-event">
              选择赛事（仅已结束赛事）<span class="uw-req">*</span>
            </label>
            <select
              id="apply-event"
              v-model="applyForm.eventId"
              class="uw-select"
              :disabled="eventsLoading || !claimableEvents.length"
            >
              <option value="" disabled>
                {{
                  eventsLoading
                    ? "正在加载赛事…"
                    : claimableEvents.length
                      ? "请选择赛事"
                      : "暂无可认领的已结束赛事"
                }}
              </option>
              <option
                v-for="item in claimableEvents"
                :key="item.id"
                :value="item.id"
              >
                {{ eventOptionLabel(item) }}
              </option>
            </select>
            <p v-if="!eventsLoading && !claimableEvents.length" class="uw-hint">
              只有比赛结束的赛事才可申请认领，请等待赛事结束后再试。
            </p>
          </div>
          <div class="uw-form-grid">
            <div class="uw-field">
              <label class="uw-label" for="apply-id-type">证件类型</label>
              <select id="apply-id-type" v-model="applyForm.idType" class="uw-select">
                <option
                  v-for="item in toOptions(ID_TYPE_LABELS)"
                  :key="item.value"
                  :value="item.value"
                >
                  {{ item.label }}
                </option>
              </select>
            </div>
            <div class="uw-field">
              <label class="uw-label" for="apply-name">
                选手姓名<span class="uw-req">*</span>
              </label>
              <input
                id="apply-name"
                v-model="applyForm.playerName"
                class="uw-input"
                type="text"
                placeholder="需与报名档案完全一致"
                autocomplete="off"
                maxlength="40"
              />
            </div>
            <div class="uw-field span-2">
              <label class="uw-label" for="apply-id-card">
                证件号<span class="uw-req">*</span>
              </label>
              <input
                id="apply-id-card"
                v-model="applyForm.idCard"
                class="uw-input"
                type="text"
                placeholder="请输入身份证号 / 护照号等证件号"
                autocomplete="off"
                maxlength="40"
              />
            </div>
          </div>
          <p class="uw-hint">
            提示：请确保选手已在平台建档，且姓名与证件号对应档案完全一致。
          </p>
          <div v-if="applyError" class="uw-error">{{ applyError }}</div>
          <div class="modal-actions">
            <button
              type="button"
              class="uw-btn uw-btn--secondary"
              :disabled="applying"
              @click="applyOpen = false"
            >
              取消
            </button>
            <button
              type="submit"
              class="uw-btn uw-btn--primary"
              :disabled="applying"
            >
              {{ applying ? "提交中…" : "提交申请" }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <ConfirmDialog
      :open="!!cancelTarget"
      title="取消认领申请"
      :message="`确定取消「${cancelTarget?.nameSnapshot || ''}」的认领申请吗？取消后需重新提交。`"
      confirm-text="取消申请"
      cancel-text="再想想"
      :danger="true"
      :loading="cancelling"
      @confirm="confirmCancel"
      @cancel="cancelTarget = null"
    />

    <div v-if="toastMessage" class="uw-toast" role="status">
      {{ toastMessage }}
    </div>
  </div>
</template>

<style scoped>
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

.apply-form {
  display: grid;
  gap: 16px;
}

.modal-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
</style>
