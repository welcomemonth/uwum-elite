import { DefineComponent, navigateTo, RootComponent } from "annil";

import { drawEntry, listMyLotteries, type DrawResult } from "../../api/lottery";
import { userStore } from "../../store/user";
import { formatDate } from "../../utils/format";
import { syncLotteryBadge, syncTabBar } from "../../utils/tab-bar";
import type { $LotteryDraw } from "../lottery-draw/lottery-draw";
import {
  slotText,
  toSessionView,
  type DrawResultView,
  type EntryView,
  type SessionView,
} from "./lottery_view";

const rootComponent = RootComponent()({
  isPage: true,
  data: {
    loading: true,
    loadError: null as string | null,
    sessions: [] as SessionView[],
    pendingCount: 0,
    result: null as DrawResultView | null,
  },
  pageLifetimes: {
    onShow() {
      syncTabBar(this, 2);
      void this.loadData();
    },
    onPullDownRefresh() {
      void this.loadData().finally(() => wx.stopPullDownRefresh());
    },
  },
  methods: {
    async loadData(): Promise<void> {
      this.setData({ loading: this.data.sessions.length === 0, loadError: null });
      try {
        await userStore.ensureLogin();
        const data = await listMyLotteries();
        this.setData({
          sessions: data.sessions.map(toSessionView),
          pendingCount: data.pending_count,
        });
        syncLotteryBadge(this, data.pending_count > 0);
      } catch (error) {
        this.setData({
          loadError: error instanceof Error ? error.message : "抽签信息加载失败",
        });
      } finally {
        this.setData({ loading: false });
      }
    },
    onRetry() {
      void this.loadData();
    },
    findEntry(sessionId: string, entryId: string): {
      session: SessionView;
      entry: EntryView;
    } | null {
      const session = this.data.sessions.find((item) => item.session_id === sessionId);
      const entry = session?.entries.find((item) => item.entry_id === entryId);
      return session && entry ? { session, entry } : null;
    },
    onDrawTap(event: WechatMiniprogram.TouchEvent) {
      const sessionId = String(event.currentTarget.dataset.session ?? "");
      const entryId = String(event.currentTarget.dataset.entry ?? "");
      const found = this.findEntry(sessionId, entryId);
      if (!found) {
        return;
      }
      wx.showModal({
        title: "确认抽签",
        content: `确认为「${found.entry.name}」抽取【${found.session.title} · ${found.entry.genreText} · ${found.entry.ageGroup}】的出场顺序？结果生成后不可更改。`,
        cancelText: "取消",
        confirmText: "确认抽签",
        success: (res) => {
          if (!res.confirm) {
            return;
          }
          this.applyDraw(found.session, found.entry, drawEntry(found.entry, found.session.title));
        },
      });
    },
    onViewResult(event: WechatMiniprogram.TouchEvent) {
      const sessionId = String(event.currentTarget.dataset.session ?? "");
      const entryId = String(event.currentTarget.dataset.entry ?? "");
      const found = this.findEntry(sessionId, entryId);
      if (!found || !found.entry.slot) {
        this.showToast("暂未查询到抽签结果");
        return;
      }
      this.showResult(found.session, found.entry);
    },
    applyDraw(session: SessionView, entry: EntryView, result: DrawResult): void {
      this.setData({
        sessions: this.data.sessions.map((item) => ({
          ...item,
          entries:
            item.session_id !== session.session_id
              ? item.entries
              : item.entries.map((child) =>
                  child.entry_id === entry.entry_id
                    ? {
                        ...child,
                        slot: result.slot,
                        slotText: slotText(result.slot),
                        drawn: true,
                        drawn_at: result.drawn_at,
                        canDraw: false,
                        actionHint: `已于 ${formatDate(result.drawn_at, "MM.DD HH:mm")} 完成抽签`,
                      }
                    : child,
                ),
        })),
      });
      this.setData({
        result: {
          title: session.title,
          name: entry.name,
          genreText: entry.genreText,
          ageGroup: entry.ageGroup,
          slotText: slotText(result.slot),
        },
      });
      void this.loadData();
    },
    showResult(session: SessionView, entry: EntryView): void {
      this.setData({
        result: {
          title: session.title,
          name: entry.name,
          genreText: entry.genreText,
          ageGroup: entry.ageGroup,
          slotText: entry.slotText,
        },
      });
    },
    onCloseResult() {
      this.setData({ result: null });
    },
    noop() {
      // 阻止遮罩层点击穿透关闭。
    },
    onManualDrawTap() {
      void navigateTo<$LotteryDraw>({ url: "/pages/lottery-draw/lottery-draw" });
    },
    onQueryTap() {
      this.showToast("证件号查询即将开放，可先使用姓名 + 证件号抽签");
    },
    onRulesTap() {
      wx.showModal({
        title: "抽签规则",
        content:
          "抽签对象：已报名且名单已导入的选手。分组按年龄组 × 舞种独立编号，出场顺序 = 分组字母 + 组内序号。开始时间前不能抽；截止后未抽选手由系统自动分配。同一选手同一舞种只抽一次，结果生成后不可自行更改。",
        showCancel: false,
        confirmText: "我知道了",
      });
    },
  },
});

const lottery = DefineComponent({
  path: "/pages/lottery/lottery",
  rootComponent,
});

export type $Lottery = typeof lottery;
