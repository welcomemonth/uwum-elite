# Docker 部署说明（路线 B：宝塔 nginx + 全 Docker 服务）

架构：

```
浏览器
  │  https://admin.你的域名  /  https://elite.你的域名
  ▼
宝塔 nginx（域名、HTTPS 证书、反代到本机端口）
  │  127.0.0.1:8081（管理端）  127.0.0.1:8082（门户端）
  ▼
docker compose 网络
  ├─ dashboard  nginx 容器（dist 静态文件 + /v1 /h5 /static 反代）
  ├─ portal     nginx 容器（dist 静态文件 + /v1 /h5 /static 反代）
  │      └──> server 容器（Go，内部 8000）
  │               ├─> mysql:3306
  │               └─> redis:6379（当前代码尚未使用，占位）
  └─ 数据卷：uwum-elite_mysql_data / uwum-elite_redis_data / uwum-elite_upload_data
```

以下命令默认在**仓库根目录**执行（compose 文件在 `deploy/` 下，统一用 `-f deploy/docker-compose.yml`；也可以先 `cd deploy` 再省略 `-f`）。

## 文件清单

| 文件 | 用途 |
|---|---|
| `deploy/docker-compose.yml` | 总编排 |
| `.dockerignore` | 排除 node_modules、.env、本地数据库等（仓库根目录） |
| `deploy/config.yaml` | 后端部署配置，挂载到容器 `/app/configs/config.yaml` |
| `deploy/Dockerfile.server` | Go 后端镜像 |
| `deploy/Dockerfile.dashboard` | 管理端镜像 |
| `deploy/Dockerfile.portal` | 门户端镜像 |
| `deploy/nginx/dashboard.conf` | 管理端容器内 nginx 配置 |
| `deploy/nginx/portal.conf` | 门户端容器内 nginx 配置 |
| `deploy/build-push.sh` | 构建并推送镜像到阿里云 ACR 的脚本 |

## 镜像构建与推送（阿里云 ACR）

基础镜像：后端 `golang:1.26.12-alpine` → `alpine:3.21`；前端 `node:20-alpine` → `alpine:3.21`（nginx 通过 apk 安装）。

除业务镜像外，基础设施镜像也已改为从阿里云 ACR 拉取（需先推送到仓库）：

- `mysql` → `<REGISTRY>/<NAMESPACE>/mysql:8.4`（实际版本 8.4.13）
- `redis` → `<REGISTRY>/<NAMESPACE>/redis:7.0`

业务镜像仓库名与 Dockerfile 对应：

| 镜像 | 仓库名 | Dockerfile |
|---|---|---|
| 后端 | `uwum-elite` | `deploy/Dockerfile.server` |
| 门户端 | `uwum-elite-portal` | `deploy/Dockerfile.portal` |
| 管理端 | `uwum-elite-dashboard` | `deploy/Dockerfile.dashboard` |

推送前先登录阿里云镜像仓库（默认地址 namespace 见脚本 `-h`，可用 `-r`/`-n` 或环境变量覆盖）：

```bash
docker login crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com
```

使用脚本构建并推送：

```bash
# 构建并推送全部镜像，tag=latest
./deploy/build-push.sh

# 指定版本号
./deploy/build-push.sh -t v1.0.0

# 只构建并推送后端（或 portal / dashboard，逗号分隔）
./deploy/build-push.sh -i server -t v1.0.0

# 只本地构建不推送 / 查看完整参数
./deploy/build-push.sh -i server --no-push
./deploy/build-push.sh -h
```

推送到 `<REGISTRY>/<NAMESPACE>/<仓库名>:<tag>`，例如
`crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com/memos_meetmonth/uwum-elite:v1.0.0`。

发布建议使用 `-l/--also-latest` 同时更新 `latest` 标签：

```bash
./deploy/build-push.sh -t v1.0.1 --also-latest
```

`deploy/docker-compose.yml` 默认拉取 `latest` 标签，服务器升级时只需 `pull` + `up -d`，
不需要修改 compose 文件。如果要固定使用某个版本，可用环境变量 `IMAGE_TAG` 指定（不用改文件）：

```bash
IMAGE_TAG=v1.0.1 docker compose -f deploy/docker-compose.yml pull
IMAGE_TAG=v1.0.1 docker compose -f deploy/docker-compose.yml up -d
```

注意：compose 拉取的是镜像，服务器上不需要源码也能运行（但 `deploy/config.yaml`、
`.env`、`migrations/0001_seed_admin.sql` 仍需存在）。阿里云仓库若为私有，服务器首次拉取前也要
`docker login crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com`。

## 一、首次部署

### 1. 服务器准备

- 安装宝塔面板，并在宝塔「软件商店」安装 Docker（或终端确认 `docker compose version` 可用）。
- 国内服务器建议在宝塔 Docker 设置中配置镜像加速地址。
- 域名添加 A 记录指向服务器 IP；宝塔「网站」后续添加两个站点（管理端、门户端），并申请 SSL 证书。

### 2. 上传代码并配置

```bash
# 把仓库放到服务器，例如 /www/wwwroot/uwum-elite
cd /www/wwwroot/uwum-elite

# 准备环境变量：.env 放密钥 + 配套的 AppID/商户号/证书等账户标识组
#   - 通用密钥：KRATOS_AUTH_SECRET、ID_CARD_HMAC_KEY、LOTTERY_AUTH_SECRET
#   - 小程序：WECHAT_APPID / WECHAT_SECRET
#   - 公众号：WECHAT_MP_APPID / WECHAT_MP_SECRET
#   - 微信支付：WECHAT_MCHID、WECHAT_MCH_SERIAL_NO、WECHAT_PAY_API_V3_KEY、
#               WECHAT_PAY_PUBLIC_KEY_ID、WECHAT_PAY_PUBLIC_KEY_FILE、WECHAT_PAY_PRIVATE_KEY_FILE
#   - 短信：SMS_ACCESS_KEY_ID / SMS_ACCESS_KEY_SECRET / SMS_SIGN_NAME
cp .env.example .env
# 编辑 .env，至少填好：KRATOS_AUTH_SECRET、ID_CARD_HMAC_KEY 等随机长字符串

# 修改数据库密码：deploy/docker-compose.yml 的 MYSQL_PASSWORD 与 deploy/config.yaml 的 DSN 密码保持一致
# 修改 deploy/config.yaml：
#   - 三个 *_base_url 为正式 https 域名
#   - app.env（初始可 dev）、wechat_pay.mock=true（先跑通流程，上线切 prod/false 并填真实商户配置）
#   - 微信支付/退款回调地址留空即可：自动用 dashboard_base_url 拼 /v1/payments/wechat/notify 与 refund-notify
#   - 限流在 rate_limit 段配置
```

### 3. 拉取镜像并启动

```bash
# 首次部署前服务器也要登录阿里云镜像仓库（私有仓库）
docker login crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com

# 拉取后端/前端镜像，再启动容器（不再需要 --build）
docker compose -f deploy/docker-compose.yml pull
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps
docker compose -f deploy/docker-compose.yml logs -f server
```

> 如果当前还没有推送过 `latest` 标签（例如只推过 `v1.0.0`），首次启动可临时指定版本：
> `IMAGE_TAG=v1.0.0 docker compose -f deploy/docker-compose.yml up -d`，
> 或重新执行 `./deploy/build-push.sh -t v1.0.0 --also-latest` 补上 `latest`。

`server` 首次启动会自动建表（`auto_migrate: true`）。看到服务正常监听 8000 后，初始化默认管理员：

```bash
docker compose -f deploy/docker-compose.yml exec -T mysql mysql -uuwum -puwum_pass_change_me uwum < migrations/0001_seed_admin.sql
```

然后编辑 `deploy/config.yaml` 把 `auto_migrate` 改为 `false`，重启后端：

```bash
docker compose -f deploy/docker-compose.yml up -d --force-recreate server
```

默认管理员账号 `admin / admin`，登录后请立即修改密码。

### 3.1 微信支付证书挂载（切真实支付前）

`docker-compose.yml` 已把宿主机 `deploy/certs/` 目录以只读方式挂载到 `server` 容器的
`/opt/uwum-elite/`，容器创建时生效：

```bash
# 在服务器仓库根目录下
mkdir -p deploy/certs
# 上传/复制商户 API 私钥和微信支付公钥（文件名可自定义，需与 .env 路径一致）
#   deploy/certs/apiclient_key.pem
#   deploy/certs/pub_key.pem
chmod 600 deploy/certs/*.pem
```

`.env` 中保持容器内路径：

```dotenv
WECHAT_PAY_PRIVATE_KEY_FILE=/opt/uwum-elite/apiclient_key.pem
WECHAT_PAY_PUBLIC_KEY_FILE=/opt/uwum-elite/pub_key.pem
```

说明：

- 证书文件不会被提交到 git（`.gitignore` 已忽略 `deploy/certs/` 下除 README 外的文件），也不会打进镜像（`.dockerignore` 已排除）。
- 如果这次是首次加上证书目录挂载，需重建容器让挂载生效：
  ```bash
  docker compose -f deploy/docker-compose.yml up -d --force-recreate server
  ```
- 如果挂载已存在，只需把证书文件放入 `deploy/certs/`，再修改 `.env`（`wechat_pay.mock: false` 在 `deploy/config.yaml`）后重建 server；
  容器内程序在启动时读取证书，运行中替换文件需要重启生效。
- 使用平台证书模式时，把平台证书放到 `deploy/certs/` 并在 `.env` 设置 `WECHAT_PAY_PLATFORM_CERT_PATH=/opt/uwum-elite/<文件名>`。

### 4. 宝塔 nginx 反代（两个站点）

在宝塔为两个域名分别建站点（纯静态/PHP 站点均可，站点根目录随意），在「设置 → 反向代理」或站点配置文件中加入对应规则。

管理端域名（如 `admin.你的域名`）：

```nginx
client_max_body_size 120m;

location / {
    proxy_pass http://127.0.0.1:8081;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 300s;
    proxy_send_timeout 300s;
}
```

门户端域名（如 `elite.你的域名`）：

```nginx
client_max_body_size 120m;

location / {
    proxy_pass http://127.0.0.1:8082;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 300s;
    proxy_send_timeout 300s;
}
```

宝塔站点 SSL 申请 Let's Encrypt 证书并开启强制 HTTPS。服务器安全组 / 宝塔防火墙放行 80、443；**不要**放行 8081、8082、3306、6379、8000、9000（它们在 compose 里只监听本机或仅内网）。

### 5. 验证

- 管理端：`https://admin.你的域名`，用 `admin / admin` 登录。
- 门户端：`https://elite.你的域名`。
- 检查接口：浏览器打开 `https://admin.你的域名/v1/site-config` 应有 JSON 返回。

## 二、日常升级（拉取新镜像）

在开发机/CI 上发布新版本（同时更新 `latest`）：

```bash
./deploy/build-push.sh -t v1.0.1 --also-latest
```

在服务器上拉取并重建（MySQL / Redis 不会被重启）：

```bash
cd /www/wwwroot/uwum-elite
# 如 deploy/config.yaml、deploy/docker-compose.yml 有更新，先 git pull
git pull

docker compose -f deploy/docker-compose.yml pull
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml logs --tail=50 server
```

固定使用某个版本（不改 compose 文件，通过环境变量指定）：

```bash
export IMAGE_TAG=v1.0.1
docker compose -f deploy/docker-compose.yml pull
docker compose -f deploy/docker-compose.yml up -d
```

不要只敲 `docker compose restart` 来升级（不会拉取新镜像）；更不要用 `docker compose down -v`（会删除数据卷）。

## 三、备份

```bash
# 数据库
docker compose -f deploy/docker-compose.yml exec mysql mysqldump -uuwum -p uwum > backup_$(date +%F).sql

# 上传文件（照片、音频）
docker run --rm -v uwum-elite_upload_data:/data -v "$PWD":/backup alpine \
  tar czf /backup/uploads_$(date +%F).tar.gz -C /data .
```

（compose 顶层指定了 `name: uwum-elite`，数据卷名固定为 `uwum-elite_*`，可用 `docker volume ls` 确认。）

## 四、日志管理

- **日志去向**：后端与 nginx 都只写 stdout/stderr，由 Docker `json-file` 驱动收集。
- **自动轮转**：`deploy/docker-compose.yml` 已为每个服务配置 `max-size=50m`、`max-file=5`，
  每个服务最多保留约 250MB（最多 5 个文件，旧的自动删除），不会把服务器磁盘撑满。
- **宿主机位置**：`/var/lib/docker/containers/<容器ID>/<容器ID>-json.log*`。
- **宝塔 nginx 日志**：位于 `/www/wwwlogs/`，可在宝塔面板设置日志切割/定期清理。
- **业务审计日志**：存数据库 `admin_logs` 表，与文件日志分开；按需定期备份清理。
- **常用命令**：
  ```bash
  # 实时查看后端日志（生产为 JSON 格式）
  docker compose -f deploy/docker-compose.yml logs -f --tail=100 server
  # 只看最近 1 小时 / 只看错误
  docker compose -f deploy/docker-compose.yml logs --since 1h server
  docker compose -f deploy/docker-compose.yml logs server | grep '"level":"error"'
  # 按 request_id 追踪一次请求（前端响应头 X-Request-ID 可拿到）
  docker compose -f deploy/docker-compose.yml logs server | grep '"request_id":"<id>"'
  ```
- **调日志级别**：临时排障把 `deploy/config.yaml` 的 `log.level` 改为 `debug`，执行
  `docker compose -f deploy/docker-compose.yml up -d --force-recreate server`；排障完改回 `info`。
- **SQL 日志**：`deploy/config.yaml` 中 `data.database.debug` 必须保持 `false`，开启会打印每条 SQL 与参数。

## 五、服务器挂掉自动重启

- 所有服务已配置 `restart: unless-stopped`：
  - 进程崩溃 / 异常退出（如 panic、OOM、被 kill）→ Docker 自动拉起容器；
  - 整台服务器重启 → Docker 服务开机自启后自动拉起这些容器（前提是之前不是手动 `stop` 的）。
- 首次部署后确认 Docker 开机自启：
  ```bash
  systemctl enable docker
  systemctl is-enabled docker
  ```
  宝塔安装的 Docker 同样需要确保其服务为开机启动状态。
- 查看重启策略与运行状态：
  ```bash
  docker compose -f deploy/docker-compose.yml ps
  docker inspect --format '{{.Name}} restart={{.HostConfig.RestartPolicy.Name}} status={{.State.Status}}' $(docker ps -q)
  ```
- 注意：`restart` 只处理"进程退出"，进程卡死不退出时不会自动重启（当前未配置健康检查自愈）；
  如以后需要可在 compose 中为 `server` 增加 healthcheck + autoheal。
- 修改 compose 配置后执行 `docker compose -f deploy/docker-compose.yml up -d` 使其生效。

## 六、已知注意事项

- **Redis 当前未被代码使用**：`data.redis` 只是预留配置，是否有 redis 容器不影响功能。
- **MySQL 适配（需 MySQL >= 8.0.13）**：ent 的 `IndexWhere` 部分唯一索引在 MySQL 上改用「函数唯一索引」实现（命中条件为 1、否则为 NULL，MySQL 唯一索引允许多个 NULL），并自动处理 CHECK 约束重名与索引前缀长度；首次 `auto_migrate: true` 启动时自动创建/替换旧普通唯一索引。`auto_migrate: false` 时不会自动创建，需自行保证这些约束已存在。compose 使用的阿里云 `mysql:8.4`（原镜像 8.4.13）满足要求。
- **小程序登录/绑定手机号报 503（`USER_WECHAT_API_ERROR`）排查**：
  1. 确认服务器 `.env` 使用新变量名 `WECHAT_APPID` / `WECHAT_SECRET`（旧模板中的 `WECHAT_MP_SECRET` 不能再代替小程序 Secret），改完执行 `docker compose -f deploy/docker-compose.yml up -d --force-recreate server`。
  2. 查看 server 日志中 `wechat.phone_request_failed` / `wechat.phone_access_token_failed` 的 `errcode` / `errmsg`（常见：40164 微信 IP 白名单、40013/40125 AppID/Secret 不匹配、40029 授权 code 失效）。
  3. 后端会缓存 access_token（过期前 5 分钟刷新），微信侧 access_token 失效（40001/40014/42001）时会自动强制刷新重试一次。
- **生产环境关闭 mock**：上线前在 `deploy/config.yaml` 设置 `app.env: prod`、`wechat_pay.mock: false`，并在 `.env` 配齐真实微信支付凭据组（`WECHAT_MCHID`、`WECHAT_MCH_SERIAL_NO`、`WECHAT_PAY_API_V3_KEY`、`WECHAT_PAY_PUBLIC_KEY_ID`、`WECHAT_PAY_PUBLIC_KEY_FILE`、`WECHAT_PAY_PRIVATE_KEY_FILE`）、公众号 `WECHAT_MP_APPID/WECHAT_MP_SECRET`、小程序 `WECHAT_APPID/WECHAT_SECRET`、短信 `SMS_ACCESS_KEY_ID/SECRET/SIGN_NAME`；否则可能仍走 mock。
- **CORS 白名单**：HTTP 层已增加 CORS 过滤器，只允许 `server.dashboard_base_url / public_base_url / website_base_url`（以及可选的 admin/institution/h5 base_url）这三个前端域名带 `Origin` 访问；无 `Origin` 的小程序、微信回调、服务端调用不受影响。
- **只跑一个 server 实例**：调度任务（订单超时、抽签自动开奖、退款看门狗、媒体清理）在进程内执行，多副本会重复跑。
- **上传目录持久化**：`UWUM_UPLOAD_DIR=/data/uploads` 挂载到 `upload_data` 卷，删容器不丢文件。
- **文件路径约定**：compose 文件位于 `deploy/`，其中构建上下文 `..` 指向仓库根目录，环境变量读取仓库根目录 `.env`，后端配置挂载 `deploy/config.yaml`。
