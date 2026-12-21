import { DefineComponent, RootComponent } from "annil";

import { listEvents } from "../../api/events";
import { drawByCredentials } from "../../api/lottery";
import type { LotterySession } from "../../types/models";

interface CountdownView {
  day: string;
  hour: string;
  minute: string;
  second: string;
}

interface DrawResultView {
  code: string;
  slotText: string;
}

const ID_CARD_PATTERN = /^\d{17}[\dXx]$/;
const FALLBACK_TITLE = "2026 优舞盟赛事抽签";

let timer: number | null = null;

function pad(value: number): string {
  return String(value).padStart(2, "0");
}

function countdownOf(target: string | null, now: number): CountdownView {
  const end = target ? new Date(target).getTime() : 0;
  const remaining = Math.max(0, end - now);
  return {
    day: pad(Math.floor(remaining / 86400000)),
    hour: pad(Math.floor((remaining / 3600000) % 24)),
    minute: pad(Math.floor((remaining / 60000) % 60)),
    second: pad(Math.floor((remaining / 1000) % 60)),
  };
}

function fallbackSession(): LotterySession {
  const now = Date.now();
  return {
    session_id: "",
    title: FALLBACK_TITLE,
    event_id: null,
    start_at: new Date(now - 24 * 3600 * 1000).toISOString(),
    end_at: new Date(now + 3 * 24 * 3600 * 1000).toISOString(),
    status: "ongoing",
    entries: [],
  };
}

const rootComponent = RootComponent()({
  isPage: true,
  data: {
    session: fallbackSession() as LotterySession,
    sessionTitle: FALLBACK_TITLE,
    playerName: "",
    idCard: "",
    subscribing: false,
    countdown: { day: "00", hour: "00", minute: "00", second: "00" } as CountdownView,
    result: null as DrawResultView | null,
    maskedIdCard: "",
  },
  pageLifetimes: {
    onLoad() {
      void this.loadSession();
    },
    onShow() {
      this.startTimer();
    },
    onHide() {
      this.stopTimer();
    },
    onUnload() {
      this.stopTimer();
    },
  },
  methods: {
    /** 演示模式：取第一个报名截止/已结束的赛事作为抽签场次。 */
    async loadSession(): Promise<void> {
      try {
        const data = await listEvents({ page: 1, page_size: 100 });
        const event = data.list.find(
          (item) => item.status === "reg_closed" || item.status === "finished",
        );
        if (!event) {
          return;
        }
        const now = Date.now();
        const session: LotterySession = {
          session_id: event.id,
          title: event.name,
          event_id: event.id,
          start_at: new Date(now - 24 * 3600 * 1000).toISOString(),
          end_at: new Date(now + 3 * 24 * 3600 * 1000).toISOString(),
          status: event.status === "finished" ? "ended" : "ongoing",
          entries: [],
        };
        this.setData({ session, sessionTitle: event.name });
        this.startTimer();
      } catch {
        // 演示模式允许在赛事接口不可用时继续体验抽签流程。
      }
    },
    startTimer() {
      this.stopTimer();
      this.tick();
      timer = setInterval(() => this.tick(), 1000) as unknown as number;
    },
    stopTimer() {
      if (timer !== null) {
        clearInterval(timer);
        timer = null;
      }
    },
    tick() {
      this.setData({ countdown: countdownOf(this.data.session.start_at, Date.now()) });
    },
    onNameInput(event: WechatMiniprogram.Input) {
      this.setData({ playerName: event.detail.value });
    },
    onIdCardInput(event: WechatMiniprogram.Input) {
      this.setData({ idCard: event.detail.value.toUpperCase() });
    },
    onSubmit() {
      if (this.data.subscribing) {
        return;
      }
      const name = this.data.playerName.trim();
      const idCard = this.data.idCard.trim().toUpperCase();
      if (!name) {
        this.showToast("请输入参赛选手姓名");
        return;
      }
      if (!ID_CARD_PATTERN.test(idCard)) {
        this.showToast("请输入正确的 18 位身份证号");
        return;
      }
      wx.showModal({
        title: "确认抽签",
        content: `确认为「${name}」抽取【${this.data.sessionTitle}】的出场顺序？结果生成后不可更改，本次操作会记录当前微信。`,
        cancelText: "取消",
        confirmText: "确认抽签",
        success: (res) => {
          if (!res.confirm) {
            return;
          }
          this.setData({ subscribing: true });
          try {
            const draw = drawByCredentials(this.data.session, name, idCard);
            this.setData({
              result: {
                code: `${draw.slot.letter}${pad(draw.slot.no)}`,
                slotText: `${draw.slot.letter} 组第 ${draw.slot.no} 号`,
              },
              maskedIdCard: `${idCard.slice(0, 6)}********${idCard.slice(-4)}`,
            });
            this.stopTimer();
          } finally {
            this.setData({ subscribing: false });
          }
        },
      });
    },
    onReset() {
      wx.navigateBack({
        delta: 1,
        fail: () => {
          void wx.switchTab({ url: "/pages/lottery/lottery" });
        },
      });
    },
  },
});

const lotteryDraw = DefineComponent({
  path: "/pages/lottery-draw/lottery-draw",
  rootComponent,
});

export type $LotteryDraw = typeof lotteryDraw;
