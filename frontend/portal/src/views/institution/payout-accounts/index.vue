<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  services,
  type institutionv1_InstitutionPayoutAccount,
  type institutionv1_InstitutionWechatAuthorization
} from "@/services";
import { errorTextOf, usePagedList } from "@/composables/usePagedList";
import { useToast } from "@/composables/useToast";
import { useInstitutionStore } from "@/store/modules/institution";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import ConfirmDialog from "@/views/institution/components/ConfirmDialog.vue";
import WechatQrDialog from "@/views/institution/components/WechatQrDialog.vue";
import { formatTime } from "@/utils/format";
import {
  PAYOUT_CHANNEL_LABELS,
  PAYOUT_STATUS_LABELS,
  labelOf,
  statusTagClass,
  toOptions
} from "@/utils/institutionLabels";
import {
  isWechatBrowser,
  wechatErrorMessage,
  type WechatFlowStatus
} from "@/utils/institutionWechat";

const route = useRoute();
const router = useRouter();
const store = useInstitutionStore();
const { toastMessage, toast } = useToast();
const canOperate = computed(() => store.institution?.status === "active");

const WX_INTENT_KEY = "institution:payout:wx_intent";

const statusFilter = ref("");
const authorizations = ref<institutionv1_InstitutionWechatAuthorization[]>([]);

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

async function loadAuthorizations() {
  if (!canOperate.value) {
    authorizations.value = [];
    return;
  }
  try {
    const res = await services.institutionAccount.ListMyWechatAuthorizations({});
    authorizations.value = res.authorizations ?? [];
  } catch {
    authorizations.value = [];
  }
}

const formOpen = ref(false);
const editing = ref<institutionv1_InstitutionPayoutAccount | null>(null);
const saving = ref(false);
const authorizing = ref(false);
const formError = ref("");
const qrDialog = reactive({
  open: false,
  title: "微信收款账号授权",
  description: "请使用微信扫一扫，授权收款微信账号",
  authorizeUrl: "",
  flowId: ""
});
const form = reactive({
  channel: "wx_transfer",
  wxAuthId: "",
  payeeName: "",
  bankName: "",
  bankAccount: "",
  bankHolder: "",
  isDefault: false
});

const selectedAuth = computed(
  () => authorizations.value.find(item => item.id === form.wxAuthId) || null
);

function resetForm() {
  form.channel = "wx_transfer";
  form.wxAuthId = "";
  form.payeeName = "";
  form.bankName = "";
  form.bankAccount = "";
  form.bankHolder = "";
  form.isDefault = false;
}

function openCreate(prefillAuthId = "") {
  editing.value = null;
  resetForm();
  form.wxAuthId =
    prefillAuthId || authorizations.value[0]?.id || "";
  formError.value = "";
  formOpen.value = true;
}

function openEdit(
  item: institutionv1_InstitutionPayoutAccount,
  prefillAuthId = ""
) {
  editing.value = item;
  resetForm();
  form.channel = item.channel || "wx_transfer";
  form.wxAuthId = prefillAuthId || "";
  form.bankName = item.bankName || "";
  form.isDefault = !!item.isDefault;
  formError.value = "";
  formOpen.value = true;
}

async function startPayoutAuthorize() {
  if (!canOperate.value || authorizing.value) return;
  formError.value = "";
  authorizing.value = true;
  const useQr = !isWechatBrowser();
  try {
    sessionStorage.setItem(
      WX_INTENT_KEY,
      editing.value?.id ? `edit:${editing.value.id}` : "create"
    );
    const res =
      await services.institutionAccount.StartPayoutWechatAuthorize({
        redirectPath: "/institution/payout-accounts",
        qr: useQr
      });
    if (!res.authorizeUrl) {
      formError.value = "未获取到微信授权地址，请稍后重试";
      authorizing.value = false;
      return;
    }
    if (useQr) {
      if (!res.flowId) {
        sessionStorage.removeItem(WX_INTENT_KEY);
        formError.value = "未获取到授权流程标识，请稍后重试";
        authorizing.value = false;
        return;
      }
      qrDialog.title = "微信收款账号授权";
      qrDialog.description = "请使用微信扫一扫，授权收款微信账号";
      qrDialog.authorizeUrl = res.authorizeUrl;
      qrDialog.flowId = res.flowId;
      qrDialog.open = true;
      formOpen.value = false;
      authorizing.value = false;
      return;
    }
    window.location.href = res.authorizeUrl;
  } catch (e) {
    sessionStorage.removeItem(WX_INTENT_KEY);
    formError.value = errorTextOf(e, "发起微信授权失败，请稍后重试");
    authorizing.value = false;
  }
}

/** OAuth / 扫码授权成功后恢复原表单弹窗并预选最新授权账号。 */
async function restoreFormAfterAuthorize() {
  await loadAuthorizations();
  const intent = sessionStorage.getItem(WX_INTENT_KEY) || "";
  sessionStorage.removeItem(WX_INTENT_KEY);
  const latest = authorizations.value[0];
  if (intent === "create") {
    openCreate(latest?.id);
  } else if (intent.startsWith("edit:")) {
    const id = intent.slice(5);
    const item = rows.value.find(row => row.id === id);
    if (item) openEdit(item, latest?.id);
  }
}

async function handlePayoutQrSuccess(_payload: WechatFlowStatus) {
  qrDialog.open = false;
  toast("微信收款账号授权成功");
  await restoreFormAfterAuthorize();
}

function handlePayoutQrError(code: string) {
  qrDialog.open = false;
  sessionStorage.removeItem(WX_INTENT_KEY);
  toast(wechatErrorMessage(code));
}

function buildAccountPayload(): institutionv1_InstitutionPayoutAccount {
  return {
    id: undefined,
    institutionId: undefined,
    channel: form.channel,
    wxAppId: undefined,
    wxOpenid: undefined,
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
    updatedAt: undefined,
    wxAuthId:
      form.channel === "wx_transfer" && form.wxAuthId
        ? form.wxAuthId
        : undefined
  };
}

async function submitForm() {
  formError.value = "";
  if (!canOperate.value) {
    formError.value = "机构当前状态不可维护收款账户";
    return;
  }
  if (form.channel === "wx_transfer") {
    if (!editing.value && !form.wxAuthId) {
      formError.value = "请先授权并选择微信收款账号";
      return;
    }
    if (!form.payeeName.trim()) {
      formError.value = "请填写收款人真实姓名";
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
        updateMask:
          form.channel === "wx_transfer"
            ? "payeeName"
            : "payeeName,bankName,bankAccount,bankHolder"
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

async function handleOAuthResult() {
  const authResult = String(route.query.wx_auth || "");
  const wxError = String(route.query.wx_error || "");
  if (!authResult && !wxError) return;
  if (authResult === "success") {
    toast("微信收款账号授权成功");
    await restoreFormAfterAuthorize();
  } else if (wxError) {
    sessionStorage.removeItem(WX_INTENT_KEY);
    toast(wechatErrorMessage(wxError));
  }
  const query = { ...route.query };
  delete query.wx_auth;
  delete query.wx_error;
  await router.replace({ path: route.path, query });
}

function resetFilter() {
  statusFilter.value = "";
  reload();
}

onMounted(async () => {
  await Promise.all([reload(), loadAuthorizations()]);
  await handleOAuthResult();
});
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
          @click="openCreate()"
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
        @click="openCreate()"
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

          <div v-if="item.status === 'active'" class="uw-actions-row">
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
              ? "修改收款信息后需平台重新核验；敏感信息仅展示脱敏结果。"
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
            <div class="wx-auth-box">
              <div class="uw-field">
                <label class="uw-label" for="payout-wx-auth">
                  微信收款账号<span class="uw-req">*</span>
                </label>
                <select
                  id="payout-wx-auth"
                  v-model="form.wxAuthId"
                  class="uw-select"
                  :disabled="!authorizations.length"
                >
                  <option v-if="editing" value="">
                    保持当前微信账号（{{ editing.wxOpenidMasked || "-" }}）
                  </option>
                  <option v-else value="" disabled>
                    {{
                      authorizations.length
                        ? "请选择已授权的微信账号"
                        : "尚未授权微信账号"
                    }}
                  </option>
                  <option
                    v-for="auth in authorizations"
                    :key="auth.id"
                    :value="auth.id"
                  >
                    {{ auth.nickname || "微信用户" }} · {{ auth.openidMasked }}
                  </option>
                </select>
              </div>

              <div v-if="selectedAuth" class="wx-auth-preview">
                <img
                  v-if="selectedAuth.avatarUrl"
                  :src="selectedAuth.avatarUrl"
                  alt="微信头像"
                  class="wx-auth-avatar"
                />
                <div v-else class="wx-auth-avatar wx-auth-avatar--empty">微</div>
                <div class="wx-auth-preview-text">
                  <strong>{{ selectedAuth.nickname || "微信用户" }}</strong>
                  <span class="uw-hint">
                    OpenID：{{ selectedAuth.openidMasked || "-" }}
                  </span>
                </div>
              </div>

              <div class="wx-auth-actions">
                <button
                  type="button"
                  class="uw-btn uw-btn--secondary uw-btn--sm"
                  :disabled="authorizing"
                  @click="startPayoutAuthorize"
                >
                  {{
                    authorizing
                      ? "正在跳转微信…"
                      : authorizations.length
                        ? "授权新的微信账号"
                        : "微信授权收款账号"
                  }}
                </button>
                <span class="uw-hint">
                  通过微信公众号授权获取 OpenID，无需手动填写 AppID / OpenID。
                </span>
              </div>

              <p
                v-if="!authorizations.length && !editing"
                class="uw-notice uw-notice--purple"
              >
                暂无已授权的微信收款账号，请先点击「微信授权收款账号」完成授权后再保存。
              </p>
            </div>

            <div class="uw-field">
              <label class="uw-label" for="payout-wx-payee">
                收款人真实姓名<span class="uw-req">*</span>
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
              <p class="uw-hint">
                需与收款微信的实名认证姓名一致。按微信商家转账规则，单笔转账金额满
                2000 元时必须校验收款人真实姓名，请务必准确填写。
              </p>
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

    <WechatQrDialog
      :open="qrDialog.open"
      :title="qrDialog.title"
      :description="qrDialog.description"
      :authorize-url="qrDialog.authorizeUrl"
      :flow-id="qrDialog.flowId"
      @success="handlePayoutQrSuccess"
      @error="handlePayoutQrError"
      @cancel="qrDialog.open = false"
    />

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

.wx-auth-box {
  display: grid;
  gap: 12px;
  padding: 14px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-bg);
}

.wx-auth-preview {
  display: flex;
  align-items: center;
  gap: 10px;
}

.wx-auth-avatar {
  flex: none;
  width: 40px;
  height: 40px;
  border: 2px solid var(--uw-ink);
  object-fit: cover;
}

.wx-auth-avatar--empty {
  display: grid;
  place-items: center;
  background: var(--uw-yellow);
  color: var(--uw-ink);
  font-size: 16px;
  font-weight: 800;
}

.wx-auth-preview-text {
  display: grid;
  gap: 2px;
  min-width: 0;
  word-break: break-word;
}

.wx-auth-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
}

.wx-auth-actions .uw-hint {
  flex: 1 1 180px;
}

.modal-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
</style>
