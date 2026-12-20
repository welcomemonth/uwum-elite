#!/usr/bin/env bash
# =============================================================================
# 构建并推送 uwum-elite 系列镜像到阿里云容器镜像服务（ACR）
#
# 镜像仓库名与 Dockerfile 对应关系：
#   server    -> uwum-elite            (deploy/Dockerfile.server)
#   portal    -> uwum-elite-portal     (deploy/Dockerfile.portal)
#   dashboard -> uwum-elite-dashboard  (deploy/Dockerfile.dashboard)
#
# 完整镜像地址格式：
#   <REGISTRY>/<NAMESPACE>/<REPO>:<TAG>
# 例：
#   crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com/memos_meetmonth/uwum-elite:v1.0.0
#
# 快速使用：
#   ./deploy/build-push.sh -h                         # 查看帮助
#   ./deploy/build-push.sh                            # 构建并推送全部镜像（tag=latest）
#   ./deploy/build-push.sh -t v1.0.0                  # 全部镜像，tag=v1.0.0
#   ./deploy/build-push.sh -i server -t v1.0.0        # 只构建并推送后端镜像
#   ./deploy/build-push.sh -i dashboard,portal        # 只构建并推送两个前端镜像
#   ./deploy/build-push.sh -i server --no-push        # 只本地构建，不推送
#   ./deploy/build-push.sh --dry-run                  # 只打印将执行的命令
#
# 说明：
#   - 推送到阿里云前需要先登录：docker login <REGISTRY>
#     （也可加 --login 参数让脚本交互式执行 docker login）
#   - 在阿里云 ECS/VPC 内网可设置 ALIYUN_REGISTRY 使用 VPC 地址以节省公网流量：
#     export ALIYUN_REGISTRY=crpi-npw0av7ozhtwtzou-vpc.cn-hangzhou.personal.cr.aliyuncs.com
# =============================================================================

set -euo pipefail

# ---------- 固定路径与默认配置 ----------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

# 阿里云 ACR 公网地址（默认与其它项目一致）；可用 -r 或环境变量 ALIYUN_REGISTRY 覆盖
DEFAULT_REGISTRY="crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com"
# 阿里云 ACR 命名空间；可用 -n 或环境变量 ALIYUN_NAMESPACE 覆盖
DEFAULT_NAMESPACE="memos_meetmonth"

REGISTRY="${ALIYUN_REGISTRY:-${DEFAULT_REGISTRY}}"
NAMESPACE="${ALIYUN_NAMESPACE:-${DEFAULT_NAMESPACE}}"
TAG="latest"
ALSO_LATEST=0
NO_CACHE=0
NO_PUSH=0
DRY_RUN=0
DO_LOGIN=0
PLATFORM=""
IMAGE_SPECS=()

ALL_IMAGES=(server portal dashboard)

# ---------- 输出与错误处理 ----------
info()  { printf '[INFO] %s\n' "$*"; }
warn()  { printf '[WARN] %s\n' "$*" >&2; }
die()   { printf '[ERROR] %s\n' "$*" >&2; exit 1; }

# 执行命令；--dry-run 时只打印不执行
run() {
    if [[ "${DRY_RUN}" -eq 1 ]]; then
        printf '+'
        printf ' %q' "$@"
        printf '\n'
        return 0
    fi
    "$@"
}

# ---------- 帮助信息 ----------
usage() {
    cat <<'EOF'
用法：build-push.sh [选项]

构建并推送 uwum-elite、uwum-elite-portal、uwum-elite-dashboard 镜像。
默认构建并推送全部三个镜像，标签为 latest。

选项：
  -h, --help                 显示本帮助信息并退出
  -i, --image NAMES          指定要构建的镜像，多个用逗号分隔，可重复指定
                             可选值：all（默认）、server、portal、dashboard
                             也可直接写仓库名：uwum-elite、uwum-elite-portal、
                             uwum-elite-dashboard
  -t, --tag TAG              镜像标签（默认：latest）
  -l, --also-latest          当 -t 不是 latest 时，额外打上并推送 latest 标签
  -r, --registry URL         阿里云镜像仓库地址
                             默认取环境变量 ALIYUN_REGISTRY，
                             未设置则使用 crpi-npw0av7ozhtwtzou.cn-hangzhou.personal.cr.aliyuncs.com
  -n, --namespace NS         阿里云镜像命名空间
                             默认取环境变量 ALIYUN_NAMESPACE，未设置则为 memos_meetmonth
  -p, --platform PLATFORM    指定目标平台，例如 linux/amd64、linux/arm64
                             默认使用当前 Docker 主机平台
      --no-cache             构建时禁用 Docker 构建缓存
      --no-push              只构建镜像，不推送到阿里云
      --login                推送前先执行 docker login <REGISTRY>（交互式输入账号密码）
      --dry-run              只打印将要执行的 docker 命令，不实际执行
  -h, --help                 显示帮助

镜像映射：
  server     -> <REGISTRY>/<NAMESPACE>/uwum-elite              (deploy/Dockerfile.server)
  portal     -> <REGISTRY>/<NAMESPACE>/uwum-elite-portal       (deploy/Dockerfile.portal)
  dashboard  -> <REGISTRY>/<NAMESPACE>/uwum-elite-dashboard    (deploy/Dockerfile.dashboard)

环境变量：
  ALIYUN_REGISTRY            阿里云镜像仓库地址（公网或 VPC 内网地址）
  ALIYUN_NAMESPACE           阿里云镜像命名空间
  APP_VERSION                注入到后端二进制的版本号（默认取 git describe）

示例：
  # 构建并推送全部镜像，tag=latest
  ./deploy/build-push.sh

  # 指定版本号构建并推送全部镜像
  ./deploy/build-push.sh -t v1.0.0

  # 只构建并推送后端镜像，同时额外推送 latest 标签
  ./deploy/build-push.sh -i server -t v1.0.0 --also-latest

  # 只构建两个前端镜像（先登录）
  ./deploy/build-push.sh -i dashboard,portal --login

  # 只本地构建后端，不推送
  ./deploy/build-push.sh -i server --no-push

  # 在阿里云 ECS VPC 内网推送（走内网地址）
  ALIYUN_REGISTRY=crpi-npw0av7ozhtwtzou-vpc.cn-hangzhou.personal.cr.aliyuncs.com \
    ./deploy/build-push.sh -t v1.0.0
EOF
}

# 选项缺少参数时统一报错
need_arg() {
    local opt="$1"
    if [[ "$#" -lt 2 || -z "${2:-}" ]]; then
        die "选项 ${opt} 缺少参数（使用 -h 查看完整用法）"
    fi
}

# ---------- 镜像名称映射 ----------
image_repo() {
    case "$1" in
        server)    printf '%s' 'uwum-elite' ;;
        portal)    printf '%s' 'uwum-elite-portal' ;;
        dashboard) printf '%s' 'uwum-elite-dashboard' ;;
        *)         die "内部错误：未知镜像 ${1}" ;;
    esac
}

image_dockerfile() {
    case "$1" in
        server)    printf '%s' "${SCRIPT_DIR}/Dockerfile.server" ;;
        portal)    printf '%s' "${SCRIPT_DIR}/Dockerfile.portal" ;;
        dashboard) printf '%s' "${SCRIPT_DIR}/Dockerfile.dashboard" ;;
        *)         die "内部错误：未知镜像 ${1}" ;;
    esac
}

# ---------- 解析参数 ----------
while [[ "$#" -gt 0 ]]; do
    case "$1" in
        -h|--help)
            usage
            exit 0
            ;;
        -i|--image)
            need_arg "$1" "${2:-}"
            IMAGE_SPECS+=("$2")
            shift 2
            ;;
        --image=*)
            IMAGE_SPECS+=("${1#*=}")
            shift
            ;;
        -t|--tag)
            need_arg "$1" "${2:-}"
            TAG="$2"
            shift 2
            ;;
        --tag=*)
            TAG="${1#*=}"
            shift
            ;;
        -l|--also-latest)
            ALSO_LATEST=1
            shift
            ;;
        -r|--registry)
            need_arg "$1" "${2:-}"
            REGISTRY="$2"
            shift 2
            ;;
        --registry=*)
            REGISTRY="${1#*=}"
            shift
            ;;
        -n|--namespace)
            need_arg "$1" "${2:-}"
            NAMESPACE="$2"
            shift 2
            ;;
        --namespace=*)
            NAMESPACE="${1#*=}"
            shift
            ;;
        -p|--platform)
            need_arg "$1" "${2:-}"
            PLATFORM="$2"
            shift 2
            ;;
        --platform=*)
            PLATFORM="${1#*=}"
            shift
            ;;
        --no-cache)
            NO_CACHE=1
            shift
            ;;
        --no-push)
            NO_PUSH=1
            shift
            ;;
        --login)
            DO_LOGIN=1
            shift
            ;;
        --dry-run)
            DRY_RUN=1
            shift
            ;;
        -*)
            die "未知选项：$1（使用 -h 查看完整用法）"
            ;;
        *)
            die "不支持的位置参数：$1（版本号请用 -t TAG 指定）"
            ;;
    esac
done

# ---------- 解析要构建的镜像列表 ----------
IMAGES=()

add_image_token() {
    local token="$1"
    # 去掉首尾空格并转小写
    token="$(printf '%s' "$token" | tr '[:upper:]' '[:lower:]' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')"
    case "${token}" in
        "")
            ;;
        all)
            IMAGES+=("${ALL_IMAGES[@]}")
            ;;
        server|uwum-elite)
            IMAGES+=("server")
            ;;
        portal|uwum-elite-portal)
            IMAGES+=("portal")
            ;;
        dashboard|uwum-elite-dashboard)
            IMAGES+=("dashboard")
            ;;
        *)
            die "未知镜像：'${token}'（可选：all、server、portal、dashboard）"
            ;;
    esac
}

if [[ "${#IMAGE_SPECS[@]}" -eq 0 ]]; then
    IMAGE_SPECS=("all")
fi

for spec in "${IMAGE_SPECS[@]}"; do
    IFS=',' read -r -a parts <<< "${spec}"
    for part in "${parts[@]}"; do
        add_image_token "${part}"
    done
done

# 去重并保持用户指定顺序
UNIQUE_IMAGES=()
for name in "${IMAGES[@]}"; do
    seen=0
    for existing in "${UNIQUE_IMAGES[@]:-}"; do
        if [[ "${existing}" == "${name}" ]]; then
            seen=1
            break
        fi
    done
    if [[ "${seen}" -eq 0 ]]; then
        UNIQUE_IMAGES+=("${name}")
    fi
done
IMAGES=("${UNIQUE_IMAGES[@]}")

[[ "${#IMAGES[@]}" -gt 0 ]] || die "没有解析到要构建的镜像"
[[ -n "${REGISTRY}" ]]      || die "镜像仓库地址不能为空"
[[ -n "${NAMESPACE}" ]]     || die "镜像命名空间不能为空"
[[ -n "${TAG}" ]]           || die "镜像标签不能为空"

# 校验 Docker 与 Dockerfile 是否存在
command -v docker >/dev/null 2>&1 || die "未找到 docker 命令，请先安装 Docker"
for name in "${IMAGES[@]}"; do
    df="$(image_dockerfile "${name}")"
    [[ -f "${df}" ]] || die "找不到 Dockerfile：${df}"
done

# ---------- 版本信息 ----------
# 注入后端二进制的版本号，默认取 git 描述，例如 v1.0.0-3-gabc1234-dirty
if [[ -z "${APP_VERSION:-}" ]]; then
    APP_VERSION="$(git -C "${REPO_ROOT}" describe --tags --always --dirty 2>/dev/null || echo dev)"
fi
COMMIT="$(git -C "${REPO_ROOT}" rev-parse --short HEAD 2>/dev/null || echo unknown)"

# ---------- 打印执行计划 ----------
echo "============================================================"
echo " Registry  : ${REGISTRY}"
echo " Namespace : ${NAMESPACE}"
echo " Tag       : ${TAG}$([[ "${ALSO_LATEST}" -eq 1 && "${TAG}" != "latest" ]] && echo " (+latest)")"
echo " Platform  : ${PLATFORM:-<host default>}"
echo " Images    : ${IMAGES[*]}"
echo " Version   : ${APP_VERSION} (commit ${COMMIT})"
echo " Push      : $([[ "${NO_PUSH}" -eq 1 ]] && echo "否" || echo "是")"
echo "============================================================"

if [[ "${NO_PUSH}" -eq 0 && "${DO_LOGIN}" -eq 1 ]]; then
    echo
    info "登录阿里云镜像仓库：${REGISTRY}"
    run docker login "${REGISTRY}"
fi

# ---------- 阶段 1：构建镜像 ----------
TOTAL="${#IMAGES[@]}"
INDEX=0
for name in "${IMAGES[@]}"; do
    INDEX=$((INDEX + 1))
    repo="$(image_repo "${name}")"
    dockerfile="$(image_dockerfile "${name}")"
    full_image="${REGISTRY}/${NAMESPACE}/${repo}"

    echo
    info "[${INDEX}/${TOTAL}] 构建 ${name} -> ${full_image}:${TAG}"

    # docker build 参数：默认直接打上完整远程标签，推送时无需再 docker tag
    build_cmd=(docker build -f "${dockerfile}" -t "${full_image}:${TAG}")
    if [[ "${ALSO_LATEST}" -eq 1 && "${TAG}" != "latest" ]]; then
        build_cmd+=(-t "${full_image}:latest")
    fi
    if [[ "${NO_CACHE}" -eq 1 ]]; then
        build_cmd+=(--no-cache)
    fi
    if [[ -n "${PLATFORM}" ]]; then
        build_cmd+=(--platform "${PLATFORM}")
    fi
    if [[ "${name}" == "server" ]]; then
        build_cmd+=(--build-arg "VERSION=${APP_VERSION}")
    fi
    # 构建上下文固定为仓库根目录（前端需要引用 frontend/shared）
    build_cmd+=("${REPO_ROOT}")

    run "${build_cmd[@]}"
done

# ---------- 阶段 2：推送到阿里云 ----------
if [[ "${NO_PUSH}" -eq 1 ]]; then
    echo
    info "已指定 --no-push，跳过推送。"
else
    if [[ "${DRY_RUN}" -eq 0 ]]; then
        info "开始推送镜像（若未登录请先执行：docker login ${REGISTRY}）"
    fi
    for name in "${IMAGES[@]}"; do
        repo="$(image_repo "${name}")"
        full_image="${REGISTRY}/${NAMESPACE}/${repo}"

        push_tags=("${TAG}")
        if [[ "${ALSO_LATEST}" -eq 1 && "${TAG}" != "latest" ]]; then
            push_tags+=("latest")
        fi

        for tag in "${push_tags[@]}"; do
            ref="${full_image}:${tag}"
            echo
            info "推送 ${ref}"
            if [[ "${DRY_RUN}" -eq 1 ]]; then
                run docker push "${ref}"
                continue
            fi
            if ! docker push "${ref}"; then
                die "推送 ${ref} 失败，请确认已登录且仓库已创建：docker login ${REGISTRY}"
            fi
        done
    done
fi

echo
echo "============================================================"
info "全部完成！"
for name in "${IMAGES[@]}"; do
    repo="$(image_repo "${name}")"
    echo "  ${REGISTRY}/${NAMESPACE}/${repo}:${TAG}"
    if [[ "${ALSO_LATEST}" -eq 1 && "${TAG}" != "latest" ]]; then
        echo "  ${REGISTRY}/${NAMESPACE}/${repo}:latest"
    fi
done
echo "============================================================"
