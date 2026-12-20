# 前端项目

按「登录身份 + 部署域名 + 发布节奏」拆分的独立 Web 项目。各项目独立构建、独立部署、独立发布，不共享运行时。

| 项目 | 使用方 | 身份体系 | 本地端口 | 说明 |
|---|---|---|---|---|
| `dashboard/` | 管理员、客服 | 管理端账号密码登录 | 5173 | 管理整个系统（赛事、报名、订单、退款、抽签、机构、榜单等） |
| `portal/` | 机构账号、选手/家长/审核人员、后续评委 | 机构手机号密码登录；公共 H5 使用 `public_links` token 免登录 | 5174 | 统一门户端：机构端、抽签 H5（`/lottery/{token}`）、音频核对（`/audio-review/{token}`）、后续评委端 |
| `website/` | 对外公开展示 | 无 | 5176 | 优舞盟官网，SEO 优先 |

各前端地址通过后端 `config.yaml` 分别配置：

```yaml
server:
  dashboard_base_url: http://localhost:5173
  public_base_url: http://localhost:5174 # 门户端：机构端 + 公共 H5 + 后续评委端
  website_base_url: http://localhost:5176
```

管理端启动时读取 `GET /v1/site-config` 获取上述地址；本地 SQLite 配置已写入 `configs/sqlite/config.yaml`。

共同约定：

- 统一调用后端 `/v1` 接口，本地开发时通过 Vite proxy 转发到 `http://localhost:8000`。
- 接口类型与生成客户端统一放在 `shared/services`，各项目通过 `@proto` 别名引用；各项目内的 `src/services` 只维护请求封装与业务裁剪。
- `portal/` 的机构端与公共 H5 共用同一个部署地址（`public_base_url`）；`institution_base_url` / `h5_base_url` 不再单独配置，后端 `GET /v1/site-config` 会回退到 `public_base_url`。公开页面通过路由与免登录标记区分。
- 不同项目应部署到不同子域名，Cookie、localStorage 和鉴权信息互不共享。
