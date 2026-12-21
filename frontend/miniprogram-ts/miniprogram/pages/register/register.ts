import { DefineComponent, navigateTo, redirectTo, RootComponent } from "annil";

import { listAddOns } from "../../api/addons";
import { getEventDetail } from "../../api/events";
import { cancelOrder } from "../../api/orders";
import {
  getRegistrationDetail,
  listAllRegistrations,
  submitRegistration,
} from "../../api/registrations";
import { userStore } from "../../store/user";
import { ERROR_REASON } from "../../types/api";
import type { AddOnOption, DanceType, EventDetail } from "../../types/models";
import { isApiError } from "../../utils/api-error";
import {
  danceTypeText,
  eventLevelText,
  formatEventDate,
  formatEventDeadline,
  formatEventFee,
} from "../../utils/event";
import { groupForEvent, validateIdCard, type IdentityGroup } from "../../utils/identity";
import { createIdempotencyKey } from "../../utils/id";
import { payRegistration, PaymentError, waitForOrderPaid } from "../../utils/payment";
import { clearPendingOrder, savePendingOrder } from "../../utils/pending-order";
import type { $RegisterSuccess } from "../register-success/register-success";
import type { $Waitlist } from "../waitlist/waitlist";
import {
  addOnViewsOf,
  danceOptionsOf,
  groupTextOf,
  historyOptionsOf,
  selectedAddOnsOf,
  type AddOnView,
  type DanceOptionView,
  type HistoryOption,
} from "./register_view";

const PHONE_PATTERN = /^1[3-9][0-9]{9}$/;

const rootComponent = RootComponent()({
  isPage: true,
  properties: {
    eventId: { type: String, value: "" },
  },
  data: {
    event: null as EventDetail | null,
    loading: true,
    loadError: null as string | null,
    playerName: "",
    idCardNo: "",
    institution: "",
    contactPhone: "",
    useBoundPhone: !!userStore.profile?.phone,
    boundPhoneMasked: userStore.profile?.phone ?? "",
    danceType: "classical" as DanceType,
    submitting: false,
    submitKey: "",
    history: [] as HistoryOption[],
    registeredDances: [] as DanceType[],
    noIdModal: false,
    step: 1 as 1 | 2 | 3,
    addOns: [] as AddOnOption[],
    selectedAddOnIds: [] as string[],
    detailAddOnId: "",
  },
  computed: {
    eventTitle(): string {
      return this.data.event?.name ?? "";
    },
    levelText(): string {
      return this.data.event ? eventLevelText(this.data.event.level) : "";
    },
    dateText(): string {
      return this.data.event ? formatEventDate(this.data.event.event_date) : "";
    },
    feeText(): string {
      return this.data.event ? formatEventFee(this.data.event.fee) : "";
    },
    groupInfo(): IdentityGroup | null {
      return this.data.event && this.data.idCardNo
        ? groupForEvent(this.data.event, this.data.idCardNo)
        : null;
    },
    groupText(): string {
      return groupTextOf(this.data.groupInfo, this.data.idCardNo);
    },
    idCardError(): string {
      const value = this.data.idCardNo.trim().toUpperCase();
      if (value.length !== 18) {
        return "";
      }
      return validateIdCard(value) ?? "";
    },
    phoneText(): string {
      return this.data.useBoundPhone ? this.data.boundPhoneMasked : this.data.contactPhone;
    },
    groupShortText(): string {
      const info = this.data.groupInfo;
      return info ? info.level : "待判定组别";
    },
    danceTypeLabel(): string {
      return danceTypeText(this.data.danceType);
    },
    danceOptions(): DanceOptionView[] {
      return this.data.event
        ? danceOptionsOf(this.data.event, this.data.groupInfo, this.data.registeredDances)
        : [];
    },
    quotaFull(): boolean {
      const event = this.data.event;
      const info = this.data.groupInfo;
      if (!event || !info) {
        return false;
      }
      const group = event.groups.find(
        (item) => item.level === info.level && item.dance_type === this.data.danceType,
      );
      return !!group && group.enabled && group.remaining <= 0;
    },
    addOnViews(): AddOnView[] {
      return addOnViewsOf(
        this.data.addOns,
        this.data.selectedAddOnIds,
        this.data.detailAddOnId,
      );
    },
    selectedAddOns(): AddOnOption[] {
      return selectedAddOnsOf(this.data.addOns, this.data.selectedAddOnIds);
    },
    selectedAddOnNames(): string {
      return selectedAddOnsOf(this.data.addOns, this.data.selectedAddOnIds)
        .map((item) => item.name)
        .join("、");
    },
    addOnTotal(): number {
      return selectedAddOnsOf(this.data.addOns, this.data.selectedAddOnIds).reduce(
        (sum, item) => sum + item.price,
        0,
      );
    },
    addOnTotalText(): string {
      return `¥${Math.round(this.data.addOnTotal / 100)}`;
    },
    confirmTotalText(): string {
      return formatEventFee((this.data.event?.fee ?? 0) + this.data.addOnTotal);
    },
    submitText(): string {
      if (this.data.submitting) {
        return "提交中…";
      }
      if (this.data.quotaFull) {
        return "名额已满，提交候补";
      }
      const fee = (this.data.event?.fee ?? 0) + this.data.addOnTotal;
      return fee > 0 ? `提交并支付 ${formatEventFee(fee)}` : "提交报名";
    },
    hasHistory(): boolean {
      return this.data.history.length > 0;
    },
  },
  pageLifetimes: {
    onLoad(props) {
      if (!props.eventId) {
        this.setData({ loading: false, loadError: "赛事参数不正确" });
        return;
      }
      void this.loadEvent();
      void this.loadContext();
      void this.loadAddOns();
    },
    onShow() {
      // 用户可能在「我的」页刚刚授权/换绑手机号，回到本页时同步授权号。
      const phone = userStore.profile?.phone;
      if (phone && phone !== this.data.boundPhoneMasked) {
        this.setData({
          boundPhoneMasked: phone,
          useBoundPhone: this.data.useBoundPhone || !this.data.contactPhone,
        });
      }
    },
  },
  methods: {
    async loadEvent(): Promise<void> {
      this.setData({ loading: true, loadError: null });
      try {
        const event = await getEventDetail(this.data.eventId);
        this.setData({ event });
      } catch (error) {
        this.setData({ loadError: error instanceof Error ? error.message : "加载赛事失败" });
      } finally {
        this.setData({ loading: false });
      }
    },
    async loadAddOns(): Promise<void> {
      try {
        const addOns = await listAddOns();
        this.setData({ addOns });
      } catch {
        // 增值项目为演示数据，加载失败不阻塞报名主流程。
      }
    },
    async loadContext(): Promise<void> {
      try {
        const user = await userStore.ensureLogin();
        if (user.phone) {
          this.setData({
            boundPhoneMasked: user.phone,
            useBoundPhone: this.data.useBoundPhone || !this.data.contactPhone,
          });
        }
        const list = await listAllRegistrations();
        const registered = list
          .filter(
            (item) =>
              item.event_id === this.data.eventId &&
              (item.status === "paid" || item.status === "refunding"),
          )
          .map((item) => item.dance_type);
        const registeredDances = Array.from(new Set(registered));
        let danceType = this.data.danceType;
        if (registeredDances.includes(danceType)) {
          const other: DanceType = danceType === "classical" ? "folk" : "classical";
          if (!registeredDances.includes(other)) {
            danceType = other;
          }
        }
        this.setData({
          history: historyOptionsOf(list),
          registeredDances,
          danceType,
        });
      } catch {
        // 登录或历史数据加载失败不阻塞报名，提交时会再次登录。
      }
    },
    onRetry() {
      void this.loadEvent();
      void this.loadContext();
    },
    onPlayerInput(event: WechatMiniprogram.Input) {
      this.setData({ playerName: event.detail.value });
    },
    onIdCardInput(event: WechatMiniprogram.Input) {
      this.setData({ idCardNo: event.detail.value.toUpperCase() });
    },
    onInstitutionInput(event: WechatMiniprogram.Input) {
      this.setData({ institution: event.detail.value });
    },
    onPhoneInput(event: WechatMiniprogram.Input) {
      this.setData({
        contactPhone: event.detail.value.replace(/\D/g, "").slice(0, 11),
        useBoundPhone: false,
      });
    },
    onEditPhone() {
      this.setData({ useBoundPhone: false });
    },
    async onGetPhoneNumber(event: WechatMiniprogram.CustomEvent): Promise<void> {
      const detail = event.detail as { code?: string };
      if (!detail.code) {
        this.showToast("未获取到手机号授权，可手动填写");
        return;
      }
      try {
        await userStore.ensureLogin();
        const phone = await userStore.bindPhone(detail.code);
        this.setData({ useBoundPhone: true, boundPhoneMasked: phone, contactPhone: "" });
        this.showToast("已使用微信手机号", "success");
      } catch (error) {
        this.showError(error);
      }
    },
    onDanceTap(event: WechatMiniprogram.TouchEvent) {
      const value = String(event.currentTarget.dataset.value ?? "") as DanceType;
      if (value !== "classical" && value !== "folk") {
        return;
      }
      if (this.data.registeredDances.includes(value)) {
        this.showToast("该舞种已报名，请勿重复提交");
        return;
      }
      this.setData({ danceType: value });
    },
    onHistoryTap() {
      if (this.data.history.length === 0) {
        this.showToast("暂无历史报名");
        return;
      }
      wx.showActionSheet({
        itemList: this.data.history.map((item) => item.label),
        success: (result) => {
          const option = this.data.history[result.tapIndex];
          if (!option) {
            return;
          }
          this.setData({ playerName: option.playerName });
          void getRegistrationDetail(option.registrationId)
            .then((detail) => {
              if (detail.institution) {
                this.setData({ institution: detail.institution });
              }
            })
            .catch(() => undefined);
          this.showToast("已带出姓名与机构，请重新填写证件号");
        },
      });
    },
    onNoIdClose() {
      this.setData({ noIdModal: false });
    },
    onNextToAddOns() {
      if (this.validateAthlete()) {
        this.setData({ step: 2 });
      }
    },
    onNextToConfirm() {
      this.setData({ step: 3 });
    },
    onPrevStep() {
      this.setData({ step: this.data.step === 3 ? 2 : 1 });
    },
    onAddOnToggle(event: WechatMiniprogram.TouchEvent) {
      const id = String(event.currentTarget.dataset.id ?? "");
      if (!id) {
        return;
      }
      const selected = this.data.selectedAddOnIds;
      this.setData({
        selectedAddOnIds: selected.includes(id)
          ? selected.filter((item) => item !== id)
          : [...selected, id],
      });
    },
    onAddOnDetailTap(event: WechatMiniprogram.TouchEvent) {
      const id = String(event.currentTarget.dataset.id ?? "");
      if (!id) {
        return;
      }
      this.setData({ detailAddOnId: this.data.detailAddOnId === id ? "" : id });
    },
    onAddAthleteTap() {
      wx.showModal({
        title: "新增展演选手",
        content:
          "多选手报名接口尚在规划中。当前每位选手需要单独提交一次报名，多选手报名上线后可在此继续添加。",
        showCancel: false,
        confirmText: "我知道了",
      });
    },
    /** 校验联系电话：已授权微信手机号可直接使用，否则必须是合法的 11 位手机号。 */
    validateContactPhone(): boolean {
      if (this.data.useBoundPhone && this.data.boundPhoneMasked) {
        return true;
      }
      if (!PHONE_PATTERN.test(this.data.contactPhone.trim())) {
        this.showToast("请填写正确的 11 位联系电话");
        return false;
      }
      return true;
    },
    /** 校验当前选手信息；通过返回 true。名额已满时直接进入候补流程。 */
    validateAthlete(): boolean {
      const event = this.data.event;
      if (!event) {
        return false;
      }
      const playerName = this.data.playerName.trim();
      const idCardNo = this.data.idCardNo.trim().toUpperCase();
      if (!playerName) {
        this.showToast("请填写选手姓名");
        return false;
      }
      if (!idCardNo) {
        this.setData({ noIdModal: true });
        return false;
      }
      const idCardError = validateIdCard(idCardNo);
      if (idCardError) {
        this.showToast(idCardError);
        return false;
      }
      if (!this.validateContactPhone()) {
        return false;
      }
      const info = groupForEvent(event, idCardNo);
      if (!info) {
        wx.showModal({
          title: "年龄不符合要求",
          content: "该选手不符合本次赛事年龄要求（U11/U13/U15），无法报名。",
          showCancel: false,
          confirmText: "我知道了",
          success: () => this.goBackToEvents(),
        });
        return false;
      }
      if (this.data.registeredDances.includes(this.data.danceType)) {
        wx.showModal({
          title: "该舞种已报名",
          content: "该选手已报名本赛事该舞种，请勿重复提交；可为同组别选择另一舞种。",
          showCancel: false,
          confirmText: "返回修改",
        });
        return false;
      }
      const group = event.groups.find(
        (item) => item.level === info.level && item.dance_type === this.data.danceType,
      );
      if (!group) {
        this.showToast("该组别未开放，请选择其他舞种");
        return false;
      }
      if (!group.enabled) {
        this.showToast("该组别已关闭，请选择其他舞种");
        return false;
      }
      if (group.remaining <= 0) {
        void navigateTo<$Waitlist>({
          url: "/pages/waitlist/waitlist",
          data: {
            eventId: event.id,
            eventName: event.name,
            groupId: group.group_id,
            level: info.level,
            danceType: this.data.danceType,
            playerName,
            idCardNo,
            institutionText: this.data.institution.trim(),
          },
        });
        return false;
      }
      return true;
    },
    async onSubmit(): Promise<void> {
      if (this.data.submitting) {
        return;
      }
      const event = this.data.event;
      if (!event) {
        return;
      }
      if (!this.validateAthlete()) {
        return;
      }
      const playerName = this.data.playerName.trim();
      const idCardNo = this.data.idCardNo.trim().toUpperCase();
      const institution = this.data.institution.trim();
      const info = groupForEvent(event, idCardNo);
      const group = info
        ? event.groups.find(
            (item) => item.level === info.level && item.dance_type === this.data.danceType,
          )
        : undefined;
      if (!info || !group) {
        this.showToast("该组别未开放，请选择其他舞种");
        return;
      }

      const submitKey = this.data.submitKey || createIdempotencyKey();
      let orderId = "";
      this.setData({ submitting: true, submitKey });
      try {
        await userStore.ensureLogin();
        const result = await submitRegistration(event.id, {
          group_id: group.group_id,
          dance_type: this.data.danceType,
          player_name: playerName,
          id_type: "id_card",
          id_card_no: idCardNo,
          institution: institution || undefined,
          // 已授权微信手机号时交给服务端回退使用；手填时提交用户输入。
          contact_phone: this.data.useBoundPhone
            ? undefined
            : this.data.contactPhone.trim(),
          idempotency_key: submitKey,
          add_on_ids: this.data.selectedAddOnIds,
        });
        orderId = result.order_id;
        savePendingOrder(orderId);

        const outcome = await payRegistration(result);
        if (outcome === "canceled") {
          await cancelOrder(result.order_id, "user_cancel").catch(() => undefined);
          clearPendingOrder(result.order_id);
          this.setData({ submitKey: "" });
          this.showToast("支付未完成，报名未成功");
          this.goBackToEvent();
          return;
        }

        // 微信支付成功后轮询后端订单状态，确认支付回调已落库再提示“支付完成”。
        wx.showLoading({ title: "确认支付结果…", mask: true });
        const paidConfirmed = await waitForOrderPaid(result.order_id);
        wx.hideLoading();
        clearPendingOrder(result.order_id);
        this.setData({ submitKey: "" });
        wx.showToast({
          title: paidConfirmed ? "支付成功" : "支付成功，结果确认中",
          icon: paidConfirmed ? "success" : "none",
          duration: 1200,
        });
        void redirectTo<$RegisterSuccess>({
          url: "/pages/register-success/register-success",
          data: {
            orderNo: result.order_no,
            registrationId: result.registration_id,
            eventName: event.name,
            levelText: result.level,
            danceTypeText: danceTypeText(result.dance_type),
            amountText: formatEventFee(result.amount),
            deadlineText: result.material_deadline
              ? formatEventDeadline(result.material_deadline)
              : "以赛事通知为准",
          },
        });
      } catch (error) {
        if (orderId) {
          await cancelOrder(orderId, "pay_failed").catch(() => undefined);
          clearPendingOrder(orderId);
          this.setData({ submitKey: "" });
        }
        this.handleSubmitError(error);
      } finally {
        this.setData({ submitting: false });
      }
    },
    handleSubmitError(error: unknown): void {
      // 支付拉起失败：弹出微信返回的原始错误，便于用户反馈与联调定位。
      if (error instanceof PaymentError) {
        wx.showModal({
          title: "无法发起微信支付",
          content: `${error.errMsg || "未知错误"}\n\n请在真机重试；若仍失败，请截图联系客服。`,
          showCancel: false,
          confirmText: "我知道了",
        });
        return;
      }
      if (!isApiError(error)) {
        this.showError(error);
        return;
      }
      if (error.status === 401) {
        wx.showModal({
          title: "登录已过期",
          content: "请返回页面重新进入后再试",
          showCancel: false,
        });
        return;
      }
      if (error.reason.startsWith("PAYMENT_") || error.status >= 500) {
        // 预下单/支付链路失败（如微信统一下单被拒）：用弹窗展示，避免 toast 一闪而过。
        wx.showModal({
          title: "支付未完成",
          content: `${error.message}\n\n如反复出现，请截图联系客服并提供操作时间。`,
          showCancel: false,
          confirmText: "我知道了",
        });
        return;
      }
      switch (error.reason) {
        case ERROR_REASON.INVALID_MINAPP_REGISTRATION_PARAMETER:
          this.showToast(error.message);
          break;
        case ERROR_REASON.GROUP_LEVEL_MISMATCH:
          wx.showModal({
            title: "年龄不符合要求",
            content: error.message,
            showCancel: false,
            confirmText: "我知道了",
            success: () => this.goBackToEvents(),
          });
          break;
        case ERROR_REASON.REGISTRATION_GROUP_CONFLICT:
        case ERROR_REASON.REGISTRATION_LEVEL_CONFLICT:
          wx.showModal({
            title: "该舞种已报名",
            content: error.message,
            showCancel: false,
            confirmText: "返回修改",
          });
          break;
        case ERROR_REASON.EVENT_NOT_FOUND:
        case ERROR_REASON.INVALID_EVENT_STATUS:
        case ERROR_REASON.EVENT_GROUP_DISABLED:
        case ERROR_REASON.EVENT_GROUP_NOT_FOUND:
          wx.showModal({
            title: "报名未完成",
            content: error.message,
            showCancel: false,
            confirmText: "我知道了",
            success: () => this.goBackToEvent(),
          });
          break;
        case ERROR_REASON.EVENT_GROUP_FULL: {
          const event = this.data.event;
          const info = event && this.data.idCardNo
            ? groupForEvent(event, this.data.idCardNo)
            : null;
          const group = event && info
            ? event.groups.find(
                (item) => item.level === info.level && item.dance_type === this.data.danceType,
              )
            : undefined;
          if (event && info && group) {
            void navigateTo<$Waitlist>({
              url: "/pages/waitlist/waitlist",
              data: {
                eventId: event.id,
                eventName: event.name,
                groupId: group.group_id,
                level: info.level,
                danceType: this.data.danceType,
                playerName: this.data.playerName.trim(),
                idCardNo: this.data.idCardNo.trim().toUpperCase(),
                institutionText: this.data.institution.trim(),
              },
            });
          } else {
            this.showError(error);
          }
          break;
        }
        case ERROR_REASON.REGISTRATION_REQUEST_CONFLICT:
          this.setData({ submitKey: "" });
          wx.showModal({
            title: "报名状态已变化",
            content: error.message,
            showCancel: false,
            confirmText: "重新尝试",
          });
          break;
        default:
          this.showError(error);
      }
    },
    goBackToEvent() {
      wx.navigateBack({
        delta: 1,
        fail: () => {
          void wx.switchTab({ url: "/pages/events/events" });
        },
      });
    },
    goBackToEvents() {
      void wx.switchTab({ url: "/pages/events/events" });
    },
  },
});

const register = DefineComponent({
  path: "/pages/register/register",
  rootComponent,
});

export type $Register = typeof register;
