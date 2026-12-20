# portal 门户端

面向机构账号、公共 H5（抽签 / 音频核对）与后续评委端合并的统一前端，基于 `@pureadmin/cli` 的 `thin`（vue-pure-admin 非国际化精简版）模板创建。

## 开发

```bash
pnpm install
pnpm dev      # http://localhost:5174，/v1 /h5 /static 代理到 http://localhost:8000
pnpm build
pnpm typecheck
```

## 页面

| 路径 | 说明 | 登录要求 |
|---|---|---|
| `/lottery/{token}` | 抽签 H5 | 免登录（public_links token + 微信授权） |
| `/audio-review/{token}` | 音频核对 H5 | 免登录（public_links token） |
| `/institution/login` | 机构端登录 | 免登录 |
| `/institution/overview` | 机构概览（机构资料、推荐码、余额） | 机构 Bearer token |
| `/institution/attributions` | 学员归属 | 机构 Bearer token |
| `/institution/claims` | 学生认领（提交 / 取消 / 列表） | 机构 Bearer token |
| `/institution/commissions` | 佣金明细 | 机构 Bearer token |
| `/institution/balance` | 余额与流水 | 机构 Bearer token |
| `/institution/withdrawals` | 提现管理（申请 / 列表） | 机构 Bearer token |
| `/institution/payout-accounts` | 收款账户（新增 / 编辑 / 设默认 / 停用） | 机构 Bearer token |

## 约定

- 路由历史模式为 `h5`（HTML5 History），以支持 `/lottery/{token}`、`/audio-review/{token}` 等公开路径直达。
- 公开页面使用 `meta.public` 跳过登录校验；机构端由 `useInstitutionStore` 管理登录态，401 时自动清理 token 并跳转 `/institution/login`。
- 机构端微信登录 / 绑定 / 微信收款账号授权复用后端微信公众号 OAuth：需配置 `WECHAT_OFFICIAL_APPID`、`WECHAT_OFFICIAL_SECRET`，并将 `public_base_url` 域名下的 `/h5/institution/wechat/callback` 加入公众号网页授权域名。
- 页面统一使用 `src/style/public.css` 的设计语言（依据根目录 `DESIGN.md`），适配移动端 / 平板 / PC。
- `/v1`、`/h5`、`/static` 在本地通过 Vite 代理到后端，目标地址由 `VITE_API_PROXY_TARGET` 控制（默认 `http://localhost:8000`）。
- 接口类型与生成客户端复用 `frontend/shared/services`，通过 `@proto` 别名引入（`vite` 与 `tsconfig` 均已配置）。
- `src/services/request.ts` 为生成客户端的统一 `requestHandler`（`application/protojson`），Bearer token 存于 localStorage 的 `portal-token`；`src/services/index.ts` 导出各 Kratos 服务客户端：

```ts
import { services, setServiceToken } from "@/services";

const res = await services.institutionAccount.Login({
  loginPhone: "13800000000",
  password: "******"
});
setServiceToken(res.token!);
```
