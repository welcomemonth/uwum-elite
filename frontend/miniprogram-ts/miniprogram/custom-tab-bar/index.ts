const TAB_PATHS = [
  "/pages/ranking/ranking",
  "/pages/events/events",
  "/pages/lottery/lottery",
  "/pages/mine/mine",
] as const;

Component({
  data: {
    selected: 0,
    lotteryBadge: false,
  },
  pageLifetimes: {
    show() {
      const pages = getCurrentPages();
      const current = pages[pages.length - 1];
      if (!current) {
        return;
      }
      const index = TAB_PATHS.findIndex((path) => path.slice(1) === current.route);
      if (index >= 0 && index !== this.data.selected) {
        this.setData({ selected: index });
      }
    },
  },
  methods: {
    setSelected(index: number) {
      if (index < 0 || index >= TAB_PATHS.length) {
        return;
      }
      this.setData({ selected: index });
    },
    setLotteryBadge(show: boolean) {
      if (this.data.lotteryBadge !== show) {
        this.setData({ lotteryBadge: show });
      }
    },
    onTap(event: WechatMiniprogram.TouchEvent) {
      const index = Number(event.currentTarget.dataset.index ?? 0);
      if (index < 0 || index >= TAB_PATHS.length || index === this.data.selected) {
        return;
      }
      wx.switchTab({
        url: TAB_PATHS[index],
        success: () => {
          this.setData({ selected: index });
        },
      });
    },
  },
});
