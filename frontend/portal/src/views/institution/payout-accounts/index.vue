<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import {
  services,
  type institutionv1_InstitutionPayoutAccount
} from "@/services";
import { errorTextOf, usePagedList } from "@/composables/usePagedList";
import { useToast } from "@/composables/useToast";
import { useInstitutionStore } from "@/store/modules/institution";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import ConfirmDialog from "@/views/institution/components/ConfirmDialog.vue";
import { formatTime } from "@/utils/format";
import {
  PAYOUT_CHANNEL_LABELS,
  PAYOUT_STATUS_LABELS,
  labelOf,
  statusTagClass,
  toOptions
} from "@/utils/institutionLabels";

const store = useInstitutionStore();
const { toastMessage, toast } = useToast();
const canOperate = computed(() => store.institution?.status === "active");

const statusFilter = ref("");

const { rows, loading, loadingMore, error, nextToken, reload, loadMore } =
  usePagedList<institutionv1_InstitutionPayoutAccount>(async pageToken => {
    const clauses: string[] = [];
    if (statusFilter.value) clauses.push(`status="${statusFilter.value}"`);
    const res =
      await services.institutionPayoutAccount.ListMyInstitutionPayoutAccounts({
        pageSize: 20,
        pageToken,
        filter: clauses.length ? clauses.join(" AND ") : undefined,
        orderBy: "created_at desc"
      });
    return { items: res.accounts ?? [], nextToken: res.nextPageToken };
  });

const formOpen = ref(false);
const editing = ref<institutionv1_InstitutionPayoutAccount | null>(null);
const saving = ref(false);
const formError = ref("");
const form = reactive({
  channel: "wx_transfer",
  wxAppId: "",
  wxOpenid: "",
  payeeName: "",
  bankName: "",
  bankAccount: "",
  bankHolder: "",
  isDefault: false
});

function resetForm() {
  form.channel = "wx_transfer";
  form.wxAppId = "";
  form.wxOpenid = "";
  form.payeeName = "";
  form.bankName = "";
  form.bankAccount = "";
  form.bankHolder = "";
  form.isDefault = false;
}

function openCreate() {
  editing.value = null;
  resetForm();
  formError.value = "";
  formOpen.value = true;
}

function openEdit(item: institutionv1_InstitutionPayoutAccount) {
  editing.value = item;
  resetForm();
  form.channel = item.channel || "wx_transfer";
  form.wxAppId = item.wxAppId || "";
  form.bankName = item.bankName || "";
  form.isDefault = !!item.isDefault;
  formError.value = "";
  formOpen.value = true;
}

function buildAccountPayload(): institutionv1_InstitutionPayoutAccount {
  return {
    id: undefined,
    institutionId: undefined,
    channel: form.channel,
    wxAppId:
      form.channel === "wx_transfer" ? form.wxAppId.trim() : undefined,
    wxOpenid:
      form.channel === "wx_transfer" ? form.wxOpenid.trim() : undefined,
    wxOpenidMasked: undefined,
    payeeName: form.payeeName.trim(),
    payeeNameMasked: undefined,
    bankName:
      form.channel === "bank_transfer" ? form.bankName.trim() : undefined,
    bankAccount:
      form.channel === "bank_transfer" ? form.bankAccount.trim() : undefined,
    bankAccountMasked: undefined,
    bankHolder:
      form.channel === "bank_transfer" ? form.bankHolder.trim() : undefined,
    bankHolderMasked: undefined,
    verified: undefined,
    isDefault: form.isDefault,
    status: undefined,
    createdAt: undefined,
    updatedAt: undefined
  };
}

async function submitForm() {
  formError.value = "";
  if (!canOperate.value) {
    formError.value = "机构当前状态不可维护收款账户";
    return;
  }
  if (form.channel === "wx_transfer") {
    if (!form.wxAppId.trim()) {
      formError.value = "请填写微信 AppID";
      return;
    }
    if (!form.wxOpenid.trim()) {
      formError.value = "请填写收款人微信 OpenID";
      return;
    }
    if (!form.payeeName.trim()) {
      formError.value = "请填写收款人姓名";
      return;
    }
  } else {
    if (!form.payeeName.trim()) {
      formError.value = "请填写收款人姓名";
      return;
    }
    if (!form.bankName.trim()) {
      formError.value = "请填写开户行";
      return;
    }
    if (!form.bankHolder.trim()) {
      formError.value = "请填写对公户名";
      return;
    }
    if (!form.bankAccount.trim()) {
      formError.value = "请填写银行账号";
      return;
    }
  }
  if (saving.value) return;
  saving.value = true;
  try {
    const payload = buildAccountPayload();
    if (editing.value?.id) {
      await services.institutionPayoutAccount.UpdateMyInstitutionPayoutAccount({
        id: editing.value.id,
        account: payload,
        updateMask: undefined
      });
      toast("收款账户已更新，需等待平台重新核验");
    } else {
      await services.institutionPayoutAccount.CreateMyInstitutionPayoutAccount({
        account: payload
      });
      toast("收款账户已添加，等待平台核验");
    }
    formOpen.value = false;
    await reload();
  } catch (e) {
    formError.value = errorTextOf(e, "保存失败，请稍后重试");
  } finally {
    saving.value = false;
  }
}

const actionTarget = ref<{
  kind: "default" | "disable";
  item: institutionv1_InstitutionPayoutAccount;
} | null>(null);
const actionLoading = ref(false);

function askSetDefault(item: institutionv1_InstitutionPayoutAccount) {
  actionTarget.value = { kind: "default", item };
}

function askDisable(item: institutionv1_InstitutionPayoutAccount) {
  actionTarget.value = { kind: "disable", item };
}

const actionDialog = computed(() => {
  const target = actionTarget.value;
  if (!target) {
    return { title: "", message: "", confirmText: "确认", danger: false };
  }
  if (target.kind === "default") {
    return {
      title: "设为默认收款账户",
      message: "设为默认后，发起提现时未指定账户将默认使用该收款账户。",
      confirmText: "设为默认",
      danger: false
    };
  }
  return {
    title: "停用收款账户",
    message: "停用后该收款账户不可用于提现，且无法恢复；如仍需使用请重新添加。",
    confirmText: "停用",
    danger: true
  };
});

async function confirmAction() {
  const target = actionTarget.value;
  if (!target?.item.id || actionLoading.value) return;
  actionLoading.value = true;
  try {
    if (target.kind === "default") {
      await services.institutionPayoutAccount.SetDefaultMyInstitutionPayoutAccount(
        { id: target.item.id }
      );
      toast("已设为默认收款账户");
    } else {
      await services.institutionPayoutAccount.DisableMyInstitutionPayoutAccount(
        { id: target.item.id }
      );
      toast("已停用收款账户");
    }
    actionTarget.value = null;
    await reload();
  } catch (e) {
    toast(errorTextOf(e, "操作失败，请稍后重试"));
  } finally {
    actionLoading.value = false;
  }
}

function resetFilter() {
  statusFilter.value = "";
  reload();
}

onMounted(reload);
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="收款账户"
      subtitle="维护提现使用的微信转账 / 对公收款账户；账户需经平台核验后方可提现。"
    >
      <template #actions>
        <button
          type="button"
          class="uw-btn uw-btn--primary"
          :disabled="!canOperate"
          @click="openCreate"
        >
          新增收款账户
        </button>
      </template>
    </PageHeader>

    <section class="uw-card">
      <div class="uw-toolbar">
        <div class="uw-field">
          <label class="uw-label" for="payout-status">账户状态</label>
          <select id="payout-status" v-model="statusFilter" class="uw-select">
            <option value="">全部状态</option>
            <option
              v-for="item in toOptions(PAYOUT_STATUS_LABELS)"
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
          @click="resetFilter"
        >
          重置
        </button>
      </div>
    </section>

    <div v-if="error" class="uw-error">{{ error }}</div>

    <div v-if="loading" class="uw-state uw-error-state">
      <div class="uw-spinner" />
      <p>正在加载收款账户…</p>
    </div>

    <div v-else-if="!rows.length && !error" class="uw-state uw-error-state">
      <div class="uw-state-icon">收</div>
      <h1>暂无收款账户</h1>
      <p>添加收款账户并等待平台核验后，即可申请提现。</p>
      <button
        v-if="canOperate"
        type="button"
        class="uw-btn uw-btn--primary"
        @click="openCreate"
      >
        新增收款账户
      </button>
    </div>

    <template v-else-if="rows.length">
      <section class="uw-list">
        <article v-for="item in rows" :key="item.id" class="uw-item">
          <div class="uw-item-head">
            <div class="uw-item-title">
              {{ labelOf(PAYOUT_CHANNEL_LABELS, item.channel) }}
            </div>
            <div class="uw-item-tags">
              <span v-if="item.isDefault" class="uw-tag uw-tag--purple">
                默认
              </span>
              <span
                class="uw-tag"
                :class="item.verified ? 'uw-tag--success' : 'uw-tag--yellow'"
              >
                {{ item.verified ? "已核验" : "未核验" }}
              </span>
              <span class="uw-tag" :class="statusTagClass(item.status)">
                {{ labelOf(PAYOUT_STATUS_LABELS, item.status) }}
              </span>
            </div>
          </div>

          <div class="uw-item-grid">
            <template v-if="item.channel === 'wx_transfer'">
              <div class="uw-kv">
                <span class="uw-kv-label">微信 AppID</span>
                <span class="uw-kv-value uw-break">
                  {{ item.wxAppId || "-" }}
                </span>
              </div>
              <div class="uw-kv">
                <span class="uw-kv-label">收款人</span>
                <span class="uw-kv-value">
                  {{ item.payeeNameMasked || "-" }}
                </span>
              </div>
              <div class="uw-kv">
                <span class="uw-kv-label">微信 OpenID</span>
                <span class="uw-kv-value uw-break">
                  {{ item.wxOpenidMasked || "-" }}
                </span>
              </div>
            </template>
            <template v-else>
              <div class="uw-kv">
                <span class="uw-kv-label">开户行</span>
                <span class="uw-kv-value">{{ item.bankName || "-" }}</span>
              </div>
              <div class="uw-kv">
                <span class="uw-kv-label">对公户名</span>
                <span class="uw-kv-value">
                  {{ item.bankHolderMasked || "-" }}
                </span>
              </div>
              <div class="uw-kv">
                <span class="uw-kv-label">银行账号</span>
                <span class="uw-kv-value uw-mono">
                  {{ item.bankAccountMasked || "-" }}
                </span>
              </div>
              <div class="uw-kv">
                <span class="uw-kv-label">收款人</span>
                <span class="uw-kv-value">
                  {{ item.payeeNameMasked || "-" }}
                </span>
              </div>
            </template>
            <div class="uw-kv">
              <span class="uw-kv-label">创建时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.createdAt) }}
              </span>
            </div>
          </div>

          <div
            v-if="item.status === 'active'"
            class="uw-actions-row"
          >
            <button
              v-if="!item.isDefault"
              type="button"
              class="uw-btn uw-btn--secondary uw-btn--sm"
              :disabled="!canOperate"
              @click="askSetDefault(item)"
            >
              设为默认
            </button>
            <button
              type="button"
              class="uw-btn uw-btn--secondary uw-btn--sm"
              :disabled="!canOperate"
              @click="openEdit(item)"
            >
              编辑
            </button>
            <button
              type="button"
              class="uw-btn uw-btn--secondary uw-btn--sm"
              :disabled="!canOperate"
              @click="askDisable(item)"
            >
              停用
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
      v-if="formOpen"
      class="uw-modal-mask"
      @click.self="!saving && (formOpen = false)"
    >
      <div class="uw-modal-panel" role="dialog" aria-modal="true">
        <h3 class="modal-title">
          {{ editing ? "编辑收款账户" : "新增收款账户" }}
        </h3>
        <p class="modal-desc">
          {{
            editing
              ? "敏感信息仅展示脱敏结果，保存修改需重新填写完整收款信息；修改后需平台重新核验。"
              : "提交后需等待平台核验，核验通过后可用于提现。"
          }}
        </p>
        <form class="payout-form" @submit.prevent="submitForm">
          <div class="uw-field">
            <label class="uw-label" for="payout-channel">
              收款渠道<span class="uw-req">*</span>
            </label>
            <select
              id="payout-channel"
              v-model="form.channel"
              class="uw-select"
              :disabled="!!editing"
            >
              <option
                v-for="item in toOptions(PAYOUT_CHANNEL_LABELS)"
                :key="item.value"
                :value="item.value"
              >
                {{ item.label }}
              </option>
            </select>
          </div>

          <template v-if="form.channel === 'wx_transfer'">
            <div class="uw-field">
              <label class="uw-label" for="payout-wx-app-id">
                微信 AppID<span class="uw-req">*</span>
              </label>
              <input
                id="payout-wx-app-id"
                v-model="form.wxAppId"
                class="uw-input"
                type="text"
                placeholder="例如 wx1234567890abcdef"
                autocomplete="off"
                maxlength="64"
              />
            </div>
            <div class="uw-field">
              <label class="uw-label" for="payout-wx-openid">
                收款人微信 OpenID<span class="uw-req">*</span>
              </label>
              <input
                id="payout-wx-openid"
                v-model="form.wxOpenid"
                class="uw-input"
                type="text"
                :placeholder="
                  editing ? '请重新输入完整的微信 OpenID' : '请输入微信 OpenID'
                "
                autocomplete="off"
                maxlength="128"
              />
            </div>
            <div class="uw-field">
              <label class="uw-label" for="payout-wx-payee">
                收款人姓名<span class="uw-req">*</span>
              </label>
              <input
                id="payout-wx-payee"
                v-model="form.payeeName"
                class="uw-input"
                type="text"
                :placeholder="
                  editing ? '请重新输入收款人真实姓名' : '请输入收款人真实姓名'
                "
                autocomplete="off"
                maxlength="40"
              />
            </div>
          </template>

          <template v-else>
            <div class="uw-field">
              <label class="uw-label" for="payout-bank-name">
                开户行<span class="uw-req">*</span>
              </label>
              <input
                id="payout-bank-name"
                v-model="form.bankName"
                class="uw-input"
                type="text"
                placeholder="例如 招商银行北京分行"
                autocomplete="off"
                maxlength="80"
              />
            </div>
            <div class="uw-field">
              <label class="uw-label" for="payout-bank-holder">
                对公户名<span class="uw-req">*</span>
              </label>
              <input
                id="payout-bank-holder"
                v-model="form.bankHolder"
                class="uw-input"
                type="text"
                :placeholder="editing ? '请重新输入对公户名' : '请输入对公户名'"
                autocomplete="off"
                maxlength="80"
              />
            </div>
            <div class="uw-field">
              <label class="uw-label" for="payout-bank-account">
                银行账号<span class="uw-req">*</span>
              </label>
              <input
                id="payout-bank-account"
                v-model="form.bankAccount"
                class="uw-input uw-mono"
                type="text"
                :placeholder="editing ? '请重新输入完整银行账号' : '请输入银行账号'"
                autocomplete="off"
                inputmode="numeric"
                maxlength="40"
              />
            </div>
            <div class="uw-field">
              <label class="uw-label" for="payout-bank-payee">
                收款人姓名<span class="uw-req">*</span>
              </label>
              <input
                id="payout-bank-payee"
                v-model="form.payeeName"
                class="uw-input"
                type="text"
                :placeholder="
                  editing ? '请重新输入收款人真实姓名' : '请输入收款人真实姓名'
                "
                autocomplete="off"
                maxlength="40"
              />
            </div>
          </template>

          <label v-if="!editing" class="uw-check">
            <input v-model="form.isDefault" type="checkbox" />
            设为默认收款账户
          </label>
          <p v-else class="uw-hint">
            如需变更默认收款账户，请在列表中使用「设为默认」。
          </p>

          <div v-if="formError" class="uw-error">{{ formError }}</div>
          <div class="modal-actions">
            <button
              type="button"
              class="uw-btn uw-btn--secondary"
              :disabled="saving"
              @click="formOpen = false"
            >
              取消
            </button>
            <button
              type="submit"
              class="uw-btn uw-btn--primary"
              :disabled="saving"
            >
              {{ saving ? "保存中…" : "保存" }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <ConfirmDialog
      :open="!!actionTarget"
      :title="actionDialog.title"
      :message="actionDialog.message"
      :confirm-text="actionDialog.confirmText"
      :danger="actionDialog.danger"
      :loading="actionLoading"
      @confirm="confirmAction"
      @cancel="actionTarget = null"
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

.payout-form {
  display: grid;
  gap: 16px;
}

.modal-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
</style>
