# portal 门户端

面向机构账号、公共 H5（抽签 / 音频核对）与后续评委端合并的统一前端，基于 `@pureadmin/cli` 的 `thin`（vue-pure-admin 非国际化精简版）模板创建。

## 开发

```bash
pnpm install
pnpm dev      # http://localhost:5174，/v1 /h5 /static 代理到 http://localhost:8000
pnpm build
pnpm typecheck
```

## 约定

- 路由历史模式为 `h5`（HTML5 History），以支持 `/lottery/{token}`、`/audio-review/{token}` 等公开路径直达。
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
