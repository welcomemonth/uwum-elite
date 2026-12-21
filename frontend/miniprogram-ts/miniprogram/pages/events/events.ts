import { CustomComponent, DefineComponent, navigateTo, RootComponent } from "annil";

import { listEvents } from "../../api/events";
import { getContent } from "../../api/contents";
import type { $EmptyState } from "../../components/empty-state/empty-state";
import { userStore } from "../../store/user";
import type { EventItem, EventStatus } from "../../types/models";
import {
  EVENT_STATUS_OPTIONS,
  eventCardView,
  type EventCardView,
} from "../../utils/event";
import { PagedListController, type PagedListState } from "../../utils/paged-list";
import { syncTabBar } from "../../utils/tab-bar";
import type { $EventDetail } from "../event-detail/event-detail";

const list = new PagedListController<EventItem, { status?: EventStatus }>({
  fetcher: (params) => listEvents(params),
  pageSize: 10,
  query: {},
});

let unsubscribe: (() => void) | null = null;

interface FilterOption {
  label: string;
  value: string;
}

function buildYearOptions(events: EventItem[]): FilterOption[] {
  const years = Array.from(
    new Set(
      events
        .map((item) => (item.event_date ? item.event_date.slice(0, 4) : ""))
        .filter((year) => /^\d{4}$/.test(year)),
    ),
  ).sort((a, b) => b.localeCompare(a));
  return [{ label: "时间", value: "all" }, ...years.map((year) => ({ label: `${year}年`, value: year }))];
}

function buildCityOptions(events: EventItem[]): FilterOption[] {
  const cities = Array.from(
    new Set(events.map((item) => (item.city ?? "").trim()).filter(Boolean)),
  ).sort((a, b) => a.localeCompare(b, "zh-CN"));
  return [{ label: "全国", value: "all" }, ...cities.map((city) => ({ label: city, value: city }))];
}

function pickState(state: PagedListState<EventItem>) {
  return {
    list: state.list,
    total: state.total,
    loading: state.loading,
    refreshing: state.refreshing,
    finished: state.finished,
    listError: state.error,
    yearOptions: buildYearOptions(state.list),
    cityOptions: buildCityOptions(state.list),
  };
}

const rootComponent = RootComponent()({
  isPage: true,
  data: {
    list: [] as EventItem[],
    total: 0,
    loading: false,
    refreshing: false,
    finished: false,
    listError: null as string | null,
    activeStatus: "" as "" | EventStatus,
    activeYear: "all",
    activeCity: "all",
    yearOptions: [{ label: "时间", value: "all" }] as FilterOption[],
    cityOptions: [{ label: "全国", value: "all" }] as FilterOption[],
    statusOptions: EVENT_STATUS_OPTIONS.map((item) => ({
      label: item.label,
      value: item.value || "all",
    })) as FilterOption[],
    announcement: "",
  },
  computed: {
    rows(): EventCardView[] {
      const allFilter = this.data.activeStatus === "";
      const year = this.data.activeYear;
      const city = this.data.activeCity;
      return this.data.list
        .filter(
          (item) =>
            (year === "all" || (item.event_date?.slice(0, 4) ?? "") === year) &&
            (city === "all" || (item.city ?? "") === city),
        )
        .map((item, index) => eventCardView(item, index, allFilter));
    },
    yearLabels(): string[] {
      return this.data.yearOptions.map((item) => item.label);
    },
    cityLabels(): string[] {
      return this.data.cityOptions.map((item) => item.label);
    },
    statusLabels(): string[] {
      return this.data.statusOptions.map((item) => item.label);
    },
    yearIndex(): number {
      const index = this.data.yearOptions.findIndex((item) => item.value === this.data.activeYear);
      return index >= 0 ? index : 0;
    },
    yearLabelText(): string {
      const option = this.data.yearOptions.find((item) => item.value === this.data.activeYear);
      return option?.label ?? "时间";
    },
    cityIndex(): number {
      const index = this.data.cityOptions.findIndex((item) => item.value === this.data.activeCity);
      return index >= 0 ? index : 0;
    },
    cityLabelText(): string {
      const option = this.data.cityOptions.find((item) => item.value === this.data.activeCity);
      return option?.label ?? "全国";
    },
    statusIndex(): number {
      const active = this.data.activeStatus || "all";
      const index = this.data.statusOptions.findIndex((item) => item.value === active);
      return index >= 0 ? index : 0;
    },
    statusLabelText(): string {
      const active = this.data.activeStatus || "all";
      const option = this.data.statusOptions.find((item) => item.value === active);
      return option?.label ?? "全部";
    },
    isEmpty(): boolean {
      if (this.data.loading || this.data.refreshing) {
        return false;
      }
      const year = this.data.activeYear;
      const city = this.data.activeCity;
      return !this.data.list.some(
        (item) =>
          (year === "all" || (item.event_date?.slice(0, 4) ?? "") === year) &&
          (city === "all" || (item.city ?? "") === city),
      );
    },
  },
  pageLifetimes: {
    onLoad() {
      unsubscribe = list.subscribe((state) => {
        this.setData(pickState(state));
      });
    },
    onShow() {
      syncTabBar(this, 1);
      // 落地页兜底静默登录后再拉列表，确保“已报名”角标与报名状态一致；
      // 登录失败也继续匿名加载，不阻塞赛事浏览。
      void userStore
        .ensureLogin()
        .catch(() => undefined)
        .then(() => this.refreshList());
      void this.loadAnnouncement();
    },
    onUnload() {
      unsubscribe?.();
      unsubscribe = null;
    },
    onPullDownRefresh() {
      void this.refreshList(true);
    },
    onReachBottom() {
      void this.loadMore();
    },
  },
  methods: {
    refreshList(stopPullDown = false): Promise<void> {
      return list
        .refresh()
        .catch((error: unknown) => {
          this.showError(error);
        })
        .finally(() => {
          if (stopPullDown) {
            wx.stopPullDownRefresh();
          }
        });
    },
    async loadMore(): Promise<void> {
      try {
        await list.loadMore();
      } catch (error) {
        this.showError(error);
      }
    },
    /** 读取后台公告（S5-4），按上下线时间决定是否展示；失败静默。 */
    async loadAnnouncement(): Promise<void> {
      try {
        const entry = await getContent("announcement");
        const { text, online_at, offline_at } = entry.value;
        const now = Date.now();
        if (online_at && now < Date.parse(online_at)) {
          return;
        }
        if (offline_at && now > Date.parse(offline_at)) {
          return;
        }
        if (text.trim()) {
          this.setData({ announcement: text.trim() });
        }
      } catch {
        // 公告接口不可用时保持不展示。
      }
    },
    onYearChange(event: WechatMiniprogram.PickerChange) {
      const option = this.data.yearOptions[Number(event.detail.value ?? 0)];
      if (option) {
        this.setData({ activeYear: option.value });
      }
    },
    onCityChange(event: WechatMiniprogram.PickerChange) {
      const option = this.data.cityOptions[Number(event.detail.value ?? 0)];
      if (option) {
        this.setData({ activeCity: option.value });
      }
    },
    onStatusChange(event: WechatMiniprogram.PickerChange) {
      const option = this.data.statusOptions[Number(event.detail.value ?? 0)];
      if (!option) {
        return;
      }
      const value = (option.value === "all" ? "" : option.value) as "" | EventStatus;
      if (value === this.data.activeStatus) {
        return;
      }
      this.setData({ activeStatus: value });
      void list.setQuery({ status: value || undefined }).catch((error: unknown) => {
        this.showError(error);
      });
    },
    onRefreshTap() {
      void this.refreshList();
    },
    onEventTap(event: WechatMiniprogram.TouchEvent) {
      const eventId = String(event.currentTarget.dataset.id ?? "");
      if (!eventId) {
        return;
      }
      void navigateTo<$EventDetail>({
        url: "/pages/event-detail/event-detail",
        data: { eventId },
      });
    },
  },
});

type Root = typeof rootComponent;

const emptyState = CustomComponent<Root, $EmptyState>()({
  events: {
    emptyState_retry() {
      void this.refreshList();
    },
  },
});

const events = DefineComponent({
  path: "/pages/events/events",
  rootComponent,
  subComponents: [emptyState],
});

export type $Events = typeof events;
