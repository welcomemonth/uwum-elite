import { defineStore } from "pinia";
import { ref } from "vue";
import {
  clearServiceToken,
  getServiceToken,
  services,
  setServiceToken,
  type institutionv1_Institution,
  type institutionv1_InstitutionAccount
} from "@/services";

/** 机构端登录态：Bearer token 由 services/request 统一读写。 */
export const useInstitutionStore = defineStore("institution", () => {
  const account = ref<institutionv1_InstitutionAccount | null>(null);
  const institution = ref<institutionv1_Institution | null>(null);
  const loading = ref(false);
  const loaded = ref(false);

  function applyLoginResponse(res: {
    token?: string;
    account?: institutionv1_InstitutionAccount;
    institution?: institutionv1_Institution;
  }) {
    if (res.token) setServiceToken(res.token);
    account.value = res.account ?? null;
    institution.value = res.institution ?? null;
    loaded.value = true;
  }

  async function login(loginPhone: string, password: string) {
    const res = await services.institutionAccount.Login({
      loginPhone,
      password
    });
    applyLoginResponse(res);
    return res;
  }

  /** 微信登录回调后使用一次性票据兑换登录态。 */
  async function exchangeWechatLogin(ticket: string) {
    const res = await services.institutionAccount.WechatLoginExchange({
      ticket
    });
    applyLoginResponse(res);
    return res;
  }

  /** 拉取当前登录身份；已有缓存时默认复用，force 强制刷新。 */
  async function fetchCurrent(force = false) {
    if (!getServiceToken()) {
      reset();
      return null;
    }
    if (loaded.value && !force) {
      return { account: account.value, institution: institution.value };
    }
    loading.value = true;
    try {
      const res = await services.institutionAccount.Current({});
      account.value = res.account ?? null;
      institution.value = res.institution ?? null;
      loaded.value = true;
      return res;
    } finally {
      loading.value = false;
    }
  }

  async function logout() {
    try {
      if (getServiceToken()) {
        await services.institutionAccount.Logout({});
      }
    } catch {
      // 登出接口失败不阻塞本地清理
    }
    clearServiceToken();
    reset();
  }

  function reset() {
    account.value = null;
    institution.value = null;
    loaded.value = false;
  }

  return {
    account,
    institution,
    loading,
    loaded,
    login,
    exchangeWechatLogin,
    fetchCurrent,
    logout,
    reset
  };
});
