import { DefineComponent, navigateTo, RootComponent } from "annil";

import { getEventDetail } from "../../api/events";
import type { DanceType, EventDetail, GroupLevel } from "../../types/models";
import {
  eventLevelText,
  eventStatusText,
  formatCountdown,
  formatEventDate,
  formatEventDeadline,
  formatEventFee,
} from "../../utils/event";
import { formatDate } from "../../utils/format";
import type { $Register } from "../register/register";
import type { $Waitlist } from "../waitlist/waitlist";
import {
  groupSections,
  timelineView,
  type GroupSectionView,
  type TimelineView,
} from "./event_detail_view";

let countdownTimer: number | null = null;

const rootComponent = RootComponent()({
  isPage: true,
  properties: {
    eventId: { type: String, value: "" },
  },
  data: {
    event: null as EventDetail | null,
    loading: true,
    loadError: null as string | null,
    honorsOpen: false,
    nowTs: Date.now(),
  },
  computed: {
    levelText(): string {
      return this.data.event ? eventLevelText(this.data.event.level) : "";
    },
    statusText(): string {
      return this.data.event ? eventStatusText(this.data.event.status) : "";
    },
    eventDateText(): string {
      return this.data.event ? formatEventDate(this.data.event.event_date) : "";
    },
    feeText(): string {
      return this.data.event ? formatEventFee(this.data.event.fee) : "";
    },
    cityVenueText(): string {
      if (!this.data.event) {
        return "";
      }
      return `${this.data.event.city || "城市待定"} · ${this.data.event.venue || "场馆待定"}`;
    },
    registration(): { registered: number; capacity: number; percent: number } {
      const groups = this.data.event?.groups ?? [];
      const registered = groups.reduce((sum, group) => sum + group.registered, 0);
      const capacity = groups.reduce((sum, group) => sum + group.quota, 0);
      return {
        registered,
        capacity,
        percent: capacity > 0 ? Math.min(100, Math.round((registered / capacity) * 100)) : 0,
      };
    },
    groupNames(): string {
      const names = Array.from(new Set((this.data.event?.groups ?? []).map((group) => group.level)));
      return names.length > 0 ? names.join(" / ") : "组别待定";
    },
    birthRanges(): string {
      const groups = this.data.event?.groups ?? [];
      if (groups.length === 0) {
        return "";
      }
      const from = Math.min(...groups.map((group) => group.birth_year_from));
      const to = Math.max(...groups.map((group) => group.birth_year_to));
      return `${from}–${to}`;
    },
    materialDeadlineText(): string {
      const value = this.data.event?.timeline.material_check_at;
      return value ? formatDate(value, "MM.DD") : "以赛事通知为准";
    },
    workDurationText(): string {
      return this.data.event?.work_duration_limit
        ? `作品时长 ${this.data.event.work_duration_limit}`
        : "作品时长以赛事通知为准";
    },
    canDraw(): boolean {
      const status = this.data.event?.status;
      return status === "reg_closed" || status === "finished";
    },
    statusHint(): string {
      if (!this.data.event) {
        return "";
      }
      if (this.data.event.status === "registering") {
        const deadline = this.data.event.timeline.reg_end_at;
        const countdown = formatCountdown(deadline, this.data.nowTs);
        if (countdown) {
          return `距截止报名 ${countdown}`;
        }
        return deadline ? `截止报名：${formatEventDeadline(deadline)}` : "报名进行中";
      }
      if (this.data.event.status === "upcoming") {
        const start = this.data.event.timeline.reg_start_at;
        const countdown = formatCountdown(start, this.data.nowTs);
        if (countdown) {
          return `距开始报名 ${countdown}`;
        }
        return start ? `${formatEventDeadline(start)} 开始报名` : "暂未开始报名";
      }
      return "报名已截止";
    },
    canRegister(): boolean {
      return this.data.event?.status === "registering";
    },
    ctaText(): string {
      if (!this.data.event) {
        return "加载中…";
      }
      if (this.data.event.status === "registering") {
        return this.data.event.fee > 0
          ? `立即报名 ${formatEventFee(this.data.event.fee)}`
          : "立即报名";
      }
      if (this.data.event.status === "upcoming") {
        return "暂未开始报名";
      }
      return "报名已截止";
    },
    timelineItems(): TimelineView[] {
      return this.data.event ? timelineView(this.data.event) : [];
    },
    groupSections(): GroupSectionView[] {
      return this.data.event ? groupSections(this.data.event) : [];
    },
    rules(): Array<{ label: string; value: string }> {
      if (!this.data.event) {
        return [];
      }
      const items = [
        { label: "报名费用", value: formatEventFee(this.data.event.fee) },
        {
          label: "作品时长",
          value: this.data.event.work_duration_limit || "以现场要求为准",
        },
        {
          label: "比赛流程",
          value: this.data.event.process_desc || "以赛事通知为准",
        },
      ];
      return items;
    },
  },
  pageLifetimes: {
    onLoad(props) {
      if (!props.eventId) {
        this.setData({ loading: false, loadError: "赛事参数不正确" });
        return;
      }
    },
    onShow() {
      if (!this.data.eventId) {
        return;
      }
      void this.loadEvent();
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
    startTimer() {
      this.stopTimer();
      this.setData({ nowTs: Date.now() });
      countdownTimer = setInterval(() => {
        this.setData({ nowTs: Date.now() });
      }, 60 * 1000) as unknown as number;
    },
    stopTimer() {
      if (countdownTimer !== null) {
        clearInterval(countdownTimer);
        countdownTimer = null;
      }
    },
    async loadEvent(): Promise<void> {
      if (!this.data.eventId) {
        return;
      }
      this.setData({ loading: !this.data.event, loadError: null });
      try {
        const event = await getEventDetail(this.data.eventId);
        this.setData({ event });
      } catch (error) {
        this.setData({ loadError: error instanceof Error ? error.message : "加载赛事失败" });
      } finally {
        this.setData({ loading: false });
      }
    },
    onRetry() {
      void this.loadEvent();
    },
    onHonorsTap() {
      this.setData({ honorsOpen: !this.data.honorsOpen });
    },
    onDrawTap() {
      if (!this.data.canDraw) {
        return;
      }
      void wx.switchTab({ url: "/pages/lottery/lottery" });
    },
    onRegisterTap() {
      const event = this.data.event;
      if (!event || !this.data.canRegister) {
        return;
      }
      void navigateTo<$Register>({
        url: "/pages/register/register",
        data: { eventId: event.id },
      });
    },
    onWaitlistTap(event: WechatMiniprogram.TouchEvent) {
      const current = this.data.event;
      const groupId = String(event.currentTarget.dataset.groupId ?? "");
      const level = String(event.currentTarget.dataset.level ?? "") as GroupLevel;
      const danceType = String(event.currentTarget.dataset.danceType ?? "") as DanceType;
      if (!current || !groupId || !level || !danceType) {
        return;
      }
      void navigateTo<$Waitlist>({
        url: "/pages/waitlist/waitlist",
        data: {
          eventId: current.id,
          eventName: current.name,
          groupId,
          level,
          danceType,
        },
      });
    },
  },
});

const eventDetail = DefineComponent({
  path: "/pages/event-detail/event-detail",
  rootComponent,
});

export type $EventDetail = typeof eventDetail;
