# 前端项目

按「登录身份 + 部署域名 + 发布节奏」拆分的独立 Web 项目。各项目独立构建、独立部署、独立发布，不共享运行时。

| 项目 | 使用方 | 身份体系 | 本地端口 | 说明 |
|---|---|---|---|---|
| `dashboard/` | 管理员、客服 | 管理端账号密码登录 | 5173 | 管理整个系统（赛事、报名、订单、退款、抽签、机构、榜单等） |
| `institution/` | 机构账号 | 机构手机号密码登录，数据按机构隔离 | 5174 | 机构端，移动优先 |
| `h5-public/` | 选手、家长、审核人员 | 不需要登录，用 `public_links` token 作为入口 | 5175 | 抽签 H5（`/lottery/{token}`）和音频核对页面（`/audio-review/{token}`），独立运行 |
| `website/` | 对外公开展示 | 无 | 5176 | 优舞盟官网，SEO 优先 |

各前端地址通过后端 `config.yaml` 分别配置：

```yaml
server:
  dashboard_base_url: http://localhost:5173
  institution_base_url: http://localhost:5174
  h5_base_url: http://localhost:5175
  website_base_url: http://localhost:5176
```

管理端启动时读取 `GET /v1/site-config` 获取上述地址；本地 SQLite 配置已写入 `configs/sqlite/config.yaml`。

共同约定：

- 统一调用后端 `/v1` 接口，本地开发时通过 Vite proxy 转发到 `http://localhost:8000`。
- 可复用的用户侧代码（如 `request` 封装、错误码、类型）通过各项目内的 `src/services` 维护；接口类型可由 `../openapi.yaml` 生成。
- 不同项目应部署到不同子域名，Cookie、localStorage 和鉴权信息互不共享。
