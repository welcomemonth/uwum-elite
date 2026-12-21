# 优舞盟小程序设计语言

> 来源：`mini-template`（figma-make-app）前端视觉规范 + 现有 `miniprogram-ts` 组件样式。
> 适用于小程序端（WXSS / WXML），后台管理端与 H5 沿用 Ant Design Pro 体系。

## 色彩

| Token | 值 | 用途 |
|---|---|---|
| `--color-yellow` | `#ffc233` | 主按钮、Hero、状态强调、选中态 |
| `--color-yellow-soft` | `#fff4d6` | 提示块、选中卡片、信息条背景 |
| `--color-purple` | `#5423e7` | 链接、选中文字、二级强调、榜单 Hero |
| `--color-bg` | `#f4f1e8` | 页面底色 |
| `--color-card` | `#fffdf8` | 卡片 / 页面内容底 |
| `--color-ink` | `#121217` | 正文、边框 |
| `--color-muted` | `#6c6c89` | 辅助文字、占位 |
| `--color-white` | `#ffffff` | 卡片、反白文字 |
| `#6656d9` | — | 排行榜 Hero 专属紫色 |
| `#eadfff` | — | 头像底色 |
| `#d9f99d` | — | 成功 / 资料已齐 |

## 字体与字号

- 字体栈：`-apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif`
- 页面正文：`28rpx / 1.6`
- Hero 大标题：`52–64rpx`，字重 700，行高 1.15–1.2
- 区块标题：`42–44rpx`，字重 700
- 卡片标题：`30–34rpx`，字重 700
- 辅助文字：`22–24rpx`，颜色 `#6c6c89`
- Kicker（英文小标题）：`20rpx`，字重 700，字距 `4rpx`，颜色 `#6c6c89`

## 形状与边框

- 全部直角：`border-radius: 0`
- 主边框：`2rpx solid #121217`
- 浅分隔线：`2rpx solid rgba(18, 18, 23, 0.1–0.15)`
- 无阴影；强调块用实色或左侧粗线（`6–8rpx`）表达层级

## 组件规范

### 按钮

| 类型 | 样式 |
|---|---|
| Primary | 黄底 `#ffc233` + 黑边 + 黑字，高度 `96rpx` |
| Secondary | 白底 + `rgba(18,18,23,.25)` 边框 + 黑字 |
| Dark | 黑底白字（用于信息条 / 特殊 CTA） |
| Disabled | `opacity: .4`，保留边框 |

- 固定底栏：`position: fixed; bottom: 0;` + `env(safe-area-inset-bottom)` 内边距
- 主流程按钮成对出现时：次要操作占 30%，主操作占 70%

### Tag / 状态

- 默认：白底黑边，`22rpx` 加粗
- Yellow：黄底（选中 / 报名中）
- Purple：紫底白字（抽签中 / 重点）
- Muted：无边框浅灰底（关闭 / 已结束）
- Success：`#d9f99d` 底（资料已齐）

### 卡片

- 白底 + 浅边框；卡片头部与内容之间用浅分隔线
- 列表卡片统一 `margin-bottom: 24rpx`
- 信息行使用 flex 两端对齐，label 用 muted，value 加粗

### 表单

- 输入框：`96rpx` 高，白底，`2rpx` 黑边，聚焦 / 选中背景 `#fff4d6`
- 标签：`28rpx` 加粗，必填星号用紫色
- 提示文案：`22rpx`，`#6c6c89`，行高 1.5

## 布局

- 页面左右留白：`40rpx`
- 区块垂直间距：`32–48rpx`
- Tab 页底部预留：`calc(200rpx + env(safe-area-inset-bottom))`
- 二级页固定底栏预留：`calc(190rpx + env(safe-area-inset-bottom))`

## 导航

- 自定义 `nav-bar`：状态栏高度 + 胶囊避让；二级页展示返回
- 四个 Tab 等宽：排行榜 / 报名 / 抽签 / 我的；选中紫色 `#5423e7`，未选中 `#6c6c89`
- Tab 页使用 `switchTab`；二级页使用 `navigateTo`，不显示 Tab 栏

## 参考模板

`mini-template/src/app/(frontend)/ui/dance-app.tsx` 与 `styles.css` 是视觉与页面结构的基准；小程序端在 WXSS 中以 rpx 复刻其中 Tailwind 表达。
