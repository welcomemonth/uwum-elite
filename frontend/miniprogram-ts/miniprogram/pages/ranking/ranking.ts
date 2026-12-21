import { DefineComponent, navigateTo, RootComponent } from "annil";

import {
  getInstitutionRanking,
  getRanking,
  getRankingConfig,
} from "../../api/ranking";
import type { RankingConfig, RankingOption } from "../../types/models";
import { formatDateTime } from "../../utils/format";
import { syncTabBar } from "../../utils/tab-bar";
import type { $Dancer } from "../dancer/dancer";
import type { $Rules } from "../rules/rules";
import {
  awardText,
  filterByName,
  rankView,
  type DirectView,
  type InstitutionView,
  type RankView,
} from "./ranking_view";

interface BoardOption {
  label: string;
  level: string;
  dance: string;
}

const rootComponent = RootComponent()({
  isPage: true,
  data: {
    loading: true,
    loadError: null as string | null,
    config: null as RankingConfig | null,
    activeLevel: "",
    activeDance: "",
    institutionMode: false,
    keyword: "",
    updatedText: "",
    direct: [] as DirectView[],
    ranking: [] as RankView[],
    institutions: [] as InstitutionView[],
    boardOptions: [] as BoardOption[],
  },
  computed: {
    levels(): RankingOption[] {
      return this.data.config?.levels ?? [];
    },
    danceStyles(): RankingOption[] {
      return this.data.config?.dance_styles ?? [];
    },
    boardLabels(): string[] {
      return this.data.boardOptions.map((item) => item.label);
    },
    boardIndex(): number {
      const index = this.data.boardOptions.findIndex(
        (item) => item.level === this.data.activeLevel && item.dance === this.data.activeDance,
      );
      return index >= 0 ? index : 0;
    },
    currentBoardLabel(): string {
      const option = this.data.boardOptions.find(
        (item) => item.level === this.data.activeLevel && item.dance === this.data.activeDance,
      );
      return option?.label ?? "选择榜单";
    },
    advanceQuota(): number {
      return this.data.config?.advance_quota ?? 20;
    },
    seasonText(): string {
      return this.data.config?.season ?? "";
    },
    titleText(): string {
      return this.data.config?.title ?? "优舞盟 · 年度榜单";
    },
    subtitleText(): string {
      return this.data.config?.subtitle ?? "直通榜 · 积分榜 · 机构年度榜";
    },
    filteredDirect(): DirectView[] {
      return filterByName(this.data.direct, this.data.keyword);
    },
    filteredRanking(): RankView[] {
      return filterByName(this.data.ranking, this.data.keyword);
    },
    filteredInstitutions(): InstitutionView[] {
      return filterByName(this.data.institutions, this.data.keyword);
    },
    isEmpty(): boolean {
      if (this.data.loading) {
        return false;
      }
      if (this.data.institutionMode) {
        return filterByName(this.data.institutions, this.data.keyword).length === 0;
      }
      return (
        filterByName(this.data.ranking, this.data.keyword).length === 0 &&
        filterByName(this.data.direct, this.data.keyword).length === 0
      );
    },
  },
  pageLifetimes: {
    onShow() {
      syncTabBar(this, 0);
      if (!this.data.config) {
        void this.loadConfig();
      }
    },
    onPullDownRefresh() {
      void this.reload().finally(() => wx.stopPullDownRefresh());
    },
  },
  methods: {
    async loadConfig(): Promise<void> {
      this.setData({ loading: true, loadError: null });
      try {
        const config = await getRankingConfig();
        const activeLevel = this.data.activeLevel || config.levels[0]?.value || "";
        const activeDance = this.data.activeDance || config.dance_styles[0]?.value || "";
        const boardOptions: BoardOption[] = config.levels.flatMap((level) =>
          config.dance_styles.map((dance) => ({
            label: `${level.label} ${dance.label}`,
            level: level.value,
            dance: dance.value,
          })),
        );
        this.setData({
          config,
          activeLevel,
          activeDance,
          boardOptions,
        });
        await this.loadBoard();
      } catch (error) {
        this.setData({
          loading: false,
          loadError: error instanceof Error ? error.message : "榜单加载失败",
        });
      }
    },
    async loadBoard(): Promise<void> {
      const { activeLevel, activeDance, institutionMode } = this.data;
      this.setData({ loading: true, loadError: null });
      try {
        if (institutionMode) {
          const data = await getInstitutionRanking();
          this.setData({
            institutions: data.institutions.map((item) => ({
              ...item,
              honorText:
                item.honor === "elite_3"
                  ? "年度菁英机构奖"
                  : item.honor === "top_10"
                    ? "年度十佳机构奖"
                    : "",
            })),
            updatedText: data.updated_at ? formatDateTime(data.updated_at) : "",
          });
        } else {
          const board = await getRanking(activeLevel, activeDance);
          const quota = this.data.config?.advance_quota ?? 20;
          this.setData({
            direct: board.direct.map((item) => ({
              ...item,
              awardText: awardText(item),
              initial: item.name.slice(-1),
            })),
            ranking: board.ranking.map((item) => rankView(item, quota)),
            updatedText: board.updated_at ? formatDateTime(board.updated_at) : "",
          });
        }
      } catch (error) {
        this.setData({
          loadError: error instanceof Error ? error.message : "榜单加载失败",
        });
      } finally {
        this.setData({ loading: false });
      }
    },
    async reload(): Promise<void> {
      if (!this.data.config) {
        await this.loadConfig();
        return;
      }
      await this.loadBoard();
    },
    onBoardChange(event: WechatMiniprogram.PickerChange) {
      const index = Number(event.detail.value ?? 0);
      const option = this.data.boardOptions[index];
      if (
        !option ||
        (option.level === this.data.activeLevel && option.dance === this.data.activeDance)
      ) {
        return;
      }
      this.setData({
        activeLevel: option.level,
        activeDance: option.dance,
        institutionMode: false,
      });
      void this.loadBoard();
    },
    onInstitutionToggle() {
      this.setData({ institutionMode: !this.data.institutionMode, keyword: "" });
      void this.loadBoard();
    },
    onKeywordInput(event: WechatMiniprogram.Input) {
      this.setData({ keyword: event.detail.value });
    },
    onDancerTap(event: WechatMiniprogram.TouchEvent) {
      const entryId = String(event.currentTarget.dataset.id ?? "");
      if (!entryId) {
        return;
      }
      void navigateTo<$Dancer>({
        url: "/pages/dancer/dancer",
        data: { entryId },
      });
    },
    onRulesTap() {
      void navigateTo<$Rules>({ url: "/pages/rules/rules" });
    },
    onRetry() {
      void this.reload();
    },
  },
});

const ranking = DefineComponent({
  path: "/pages/ranking/ranking",
  rootComponent,
});

export type $Ranking = typeof ranking;
