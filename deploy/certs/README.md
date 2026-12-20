# 微信支付证书目录

本目录通过 `docker-compose.yml` 以**只读**方式挂载到 `server` 容器的 `/opt/uwum-elite/`。

真实支付（`deploy/config.yaml` 中 `wechat_pay.mock: false`）时，把以下文件放到本目录：

- `apiclient_key.pem`：商户 API 私钥（`.env` 的 `WECHAT_PAY_PRIVATE_KEY_FILE=/opt/uwum-elite/apiclient_key.pem`）
- `pub_key.pem`：微信支付公钥（`.env` 的 `WECHAT_PAY_PUBLIC_KEY_FILE=/opt/uwum-elite/pub_key.pem`）
- 可选：使用平台证书模式时放 `wechatpay_platform_cert.pem`，并设置 `WECHAT_PAY_PLATFORM_CERT_PATH`

注意：

- 真实证书/私钥**禁止提交到 git**；`.gitignore` 只放行本 README。
- 建议执行 `chmod 600 *.pem`。
- 新增/修改证书后需要重启（重建）server 容器才会被程序读取：
  `docker compose -f deploy/docker-compose.yml up -d --force-recreate server`
