import { DefineComponent, navigateTo, RootComponent } from "annil";

import type { $Materials } from "../materials/materials";
import type { $RegistrationDetail } from "../registration-detail/registration-detail";

// 支付完成后的自动跳转倒计时（5 秒后进入上传资料页）
const AUTO_JUMP_SECONDS = 5;
let autoJumpTimer: number | null = null;

const rootComponent = RootComponent()({
  isPage: true,
  properties: {
    orderNo: { type: String, value: "" },
    registrationId: { type: String, value: "" },
    eventName: { type: String, value: "" },
    levelText: { type: String, value: "" },
    danceTypeText: { type: String, value: "" },
    amountText: { type: String, value: "" },
    deadlineText: { type: String, value: "" },
  },
  data: {
    countdown: AUTO_JUMP_SECONDS,
  },
  pageLifetimes: {
    onLoad() {
      this.startCountdown();
    },
    onUnload() {
      this.clearCountdown();
    },
  },
  methods: {
    clearCountdown() {
      if (autoJumpTimer !== null) {
        clearTimeout(autoJumpTimer);
        autoJumpTimer = null;
      }
    },
    startCountdown() {
      this.clearCountdown();
      const tick = () => {
        const next = this.data.countdown - 1;
        if (next <= 0) {
          this.setData({ countdown: 0 });
          this.clearCountdown();
          this.onMaterials();
          return;
        }
        this.setData({ countdown: next });
        autoJumpTimer = setTimeout(tick, 1000) as unknown as number;
      };
      autoJumpTimer = setTimeout(tick, 1000) as unknown as number;
    },
    onMaterials() {
      this.clearCountdown();
      if (!this.data.registrationId) {
        this.showToast("报名信息同步中，请稍后从「我的报名」查看");
        return;
      }
      void navigateTo<$Materials>({
        url: "/pages/materials/materials",
        data: { registrationId: this.data.registrationId },
      });
    },
    onGoMine() {
      this.clearCountdown();
      if (this.data.registrationId) {
        void navigateTo<$RegistrationDetail>({
          url: "/pages/registration-detail/registration-detail",
          data: { registrationId: this.data.registrationId },
        });
        return;
      }
      void wx.switchTab({ url: "/pages/mine/mine" });
    },
    onGoEvents() {
      this.clearCountdown();
      void wx.switchTab({ url: "/pages/events/events" });
    },
    showToast(title: string) {
      wx.showToast({ title, icon: "none" });
    },
  },
});

const registerSuccess = DefineComponent({
  path: "/pages/register-success/register-success",
  rootComponent,
});

export type $RegisterSuccess = typeof registerSuccess;
