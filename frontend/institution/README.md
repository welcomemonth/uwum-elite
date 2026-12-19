# 机构端

机构账号登录使用的独立前端项目。

- 使用方：机构账号（手机号 + 密码），数据按机构隔离
- 终端：移动优先，响应式
- 建议技术栈：Vue 3 + Vite + TypeScript + Vant（与 `h5-public/` 保持一致）
- 部署：独立子域名，例如 `org.example.com`，与管理端 `admin.example.com` 隔离 Cookie 和 storage
- 后端接口：`/v1` 机构端相关接口（认证、归属、认领、佣金、余额与流水、收款账户等）

> 待初始化项目骨架。
