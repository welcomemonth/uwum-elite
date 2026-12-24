#!/usr/bin/env python3
"""在 protoc-gen-openapi 生成的 openapi.yaml 上补充鉴权、服务地址等生成器无法产出的信息。

用法：python3 scripts/enrich_openapi.py openapi.yaml

补齐内容：
- info.title / info.description
- servers（本地开发地址）
- components.securitySchemes（后台 Cookie、小程序 Bearer、机构 Bearer）
- 每个操作的 security（按 pkg/auth/middleware.go 的路由鉴权规则推导）

只修改固定格式的生成文件，不引入任何第三方依赖。
"""

import re
import sys
from pathlib import Path

# 与 pkg/auth/middleware.go 的 IsPublicRoute 保持一致：免登录的 POST 路由
PUBLIC_POST_PATHS = {
    "/v1/admins/login",
    "/v1/auth/wx-login",
    "/v1/institution/auth/login",
    "/v1/institution/auth/wechat/login",
    "/v1/institution/auth/wechat/exchange",
    "/v1/payments/wechat/notify",
    "/v1/payments/wechat/refund-notify",
}

# 免登录的 GET 路由（精确匹配）
PUBLIC_GET_PATHS = {
    "/v1/ranking",
    "/v1/institution/ranking",
    "/v1/config",
    "/v1/site-config",
    "/v1/miniapp/events",
    "/v1/miniapp/add-ons",
}

# 免登录的 GET 前缀（仅单段路径，即 prefix + 一个路径参数）
PUBLIC_GET_SINGLE_SEGMENT_PREFIXES = (
    "/v1/dancers/",
    "/v1/contents/",
    "/v1/miniapp/events/",
)

H5_LOTTERY_POST_RE = re.compile(r"^/h5/lottery/[^/]+/(lookup|query|draw)$")
H5_JUDGE_POST_RE = re.compile(r"^/h5/judge/[^/]+/(register|enter|leave|scores)$")

SCHEMES = {
    "adminCookie": {
        "type": "apiKey",
        "in": "cookie",
        "name": "access_token",
        "description": "后台管理端登录后写入的 JWT Cookie（默认名 access_token，可用 KRATOS_AUTH_COOKIE 覆盖）。",
    },
    "userBearer": {
        "type": "http",
        "scheme": "bearer",
        "bearerFormat": "JWT",
        "description": "小程序用户 Bearer token（JWT，aud=miniapp）。",
    },
    "institutionBearer": {
        "type": "http",
        "scheme": "bearer",
        "bearerFormat": "JWT",
        "description": "机构端 Bearer token（JWT，aud=institution）。",
    },
}


def is_public(method: str, path: str) -> bool:
    """判断路由是否免登录，规则对齐 pkg/auth/middleware.go IsPublicRoute。"""
    if method == "post":
        if path in PUBLIC_POST_PATHS:
            return True
        return bool(H5_LOTTERY_POST_RE.match(path) or H5_JUDGE_POST_RE.match(path))
    if method != "get":
        return False
    if path.startswith("/static/") or path.startswith("/h5/"):
        return True
    if path in PUBLIC_GET_PATHS:
        return True
    return any(single_segment(path, prefix) for prefix in PUBLIC_GET_SINGLE_SEGMENT_PREFIXES)


def single_segment(path: str, prefix: str) -> bool:
    if not path.startswith(prefix):
        return False
    rest = path[len(prefix):]
    return rest != "" and "/" not in rest


def classify_security(method: str, path: str):
    """返回接口需要的 security scheme；免登录返回 None。"""
    if is_public(method, path):
        return None
    if path.startswith("/v1/institution/"):
        return "institutionBearer"
    if path == "/v1/auth/phone" or path == "/v1/miniapp" or path.startswith("/v1/miniapp/"):
        return "userBearer"
    return "adminCookie"


def render_info_block() -> list:
    return [
        "info:",
        '    title: "uwum-elite API"',
        "    version: 0.0.1",
        "    description: |-",
        "        优舞盟后端接口文档。鉴权方式：",
        "        - 后台管理端：登录后写入的 Cookie（access_token）",
        "        - 机构端：Authorization: Bearer 机构 token",
        "        - 小程序用户接口：Authorization: Bearer 用户 token",
        "        - 免登录接口不要求凭证",
        "servers:",
        "    - url: http://localhost:8000",
        "      description: 本地开发服务",
    ]


def render_security_schemes() -> list:
    lines = ["    securitySchemes:"]
    for name, spec in SCHEMES.items():
        lines.append(f"        {name}:")
        for key, value in spec.items():
            lines.append(f"            {key}: {value}")
    return lines


ENRICH_MARKER = "# enriched-by: scripts/enrich_openapi.py"

# 一级业务分组（按 Swagger UI 展示顺序排列）及其描述
TAG_DESCRIPTIONS = {
    "后台管理": "后台管理端（管理员 / 客服）接口，Cookie 鉴权。",
    "机构端": "机构端接口，Authorization: Bearer 机构 token 鉴权。",
    "小程序端": "小程序端接口（含用户登录与公开目录）。",
    "公共接口": "免登录的 H5 页面与公开查询接口。",
}

# 后台管理端：service 名 -> 业务模块（作为接口 summary 展示，便于在大分组内检索）
ADMIN_MODULES = {
    "AdminService": "账号与系统",
    "SystemService": "账号与系统",
    "UserService": "用户管理",
    "SeasonService": "赛季与赛事",
    "EventService": "赛季与赛事",
    "EventGroupService": "赛季与赛事",
    "PlayerService": "选手与报名",
    "RegistrationService": "选手与报名",
    "WaitlistService": "选手与报名",
    "AddOnServiceService": "增值服务",
    "OrderService": "订单与支付",
    "PaymentService": "订单与支付",
    "RefundTicketService": "订单与支付",
    "MaterialService": "资料与消息",
    "AudioReviewService": "资料与消息",
    "MessageService": "资料与消息",
    "LotterySessionService": "抽签",
    "RankingService": "成绩与榜单",
    "InstitutionService": "机构管理",
    "InstitutionAccountService": "机构管理",
    "InstitutionAttributionService": "机构管理",
    "InstitutionClaimService": "机构管理",
    "InstitutionRateService": "机构财务",
    "InstitutionCommissionService": "机构财务",
    "InstitutionBalanceService": "机构财务",
    "InstitutionWithdrawalService": "机构财务",
    "InstitutionPayoutAccountService": "机构财务",
    "PublicLinkService": "分享链接",
    "JudgeService": "评委评分",
}

# 机构端：service 名 -> 业务模块
INSTITUTION_MODULES = {
    "InstitutionAccountService": "登录与授权",
    "InstitutionClaimService": "认领与归属",
    "InstitutionAttributionService": "认领与归属",
    "InstitutionBalanceService": "余额与佣金",
    "InstitutionCommissionService": "余额与佣金",
    "InstitutionPayoutAccountService": "收款与提现",
    "InstitutionWithdrawalService": "收款与提现",
}

# 小程序端：service 名 -> 业务模块
MINIAPP_MODULES = {
    "UserService": "登录",
    "MiniappService": "赛事与目录",
    "MiniappRegistrationService": "报名与订单",
    "MiniappAccountService": "报名与订单",
}


def classify_tag(method: str, path: str, service: str):
    """按业务端返回 (一级分组标签, 业务模块名)，模块名作为接口 summary 展示。"""
    if path.startswith("/h5/"):
        return "公共接口", "H5"
    if path.startswith("/v1/institution/"):
        if service == "RankingService":
            return "机构端", "榜单"
        module = INSTITUTION_MODULES.get(service)
        if module is None:
            raise SystemExit(f"未映射机构端分组: {service} {method} {path}")
        return "机构端", module
    if (
        path.startswith("/v1/miniapp/")
        or path in ("/v1/config", "/v1/auth/phone", "/v1/auth/wx-login")
    ):
        module = MINIAPP_MODULES.get(service)
        if module is None:
            raise SystemExit(f"未映射小程序端分组: {service} {method} {path}")
        return "小程序端", module
    if is_public(method, path):
        return "公共接口", "公开查询"
    module = ADMIN_MODULES.get(service)
    if module is None:
        raise SystemExit(f"未映射后台管理分组: {service} {method} {path}")
    return "后台管理", module


def render_tags_block() -> list:
    lines = ["tags:"]
    for name, description in TAG_DESCRIPTIONS.items():
        lines.append(f"    - name: {name}")
        lines.append(f'      description: "{description}"')
    return lines


def enrich(content: str) -> str:
    lines = content.splitlines()
    # 幂等保护：已经补全过的文件不再重复插入
    if ENRICH_MARKER in lines:
        return content
    # 在文件头注释中标注已由脚本补全
    lines.insert(2, ENRICH_MARKER)
    out = []

    # 1. 替换 info 块，并在其后插入 servers
    if "info:" not in lines:
        raise SystemExit("openapi.yaml 缺少 info 字段")
    info_start = lines.index("info:")
    insert_at = info_start + 1
    while insert_at < len(lines) and lines[insert_at].startswith("    "):
        insert_at += 1
    lines[info_start:insert_at] = render_info_block()

    # 2. 在 components.schemas 前插入 securitySchemes
    schemas_idx = None
    for i, line in enumerate(lines):
        if line == "components:":
            # 找紧随其后的 schemas 行
            for j in range(i + 1, len(lines)):
                if lines[j] == "    schemas:":
                    schemas_idx = j
                    break
            break
    if schemas_idx is None:
        raise SystemExit("openapi.yaml 缺少 components.schemas")
    lines[schemas_idx:schemas_idx] = render_security_schemes()

    # 3. 替换文件末尾顶层 tags 块为业务分组，并重写每个操作的 tag 与 security
    top_tags_idx = None
    for i, line in enumerate(lines):
        if line == "tags:":
            top_tags_idx = i
    if top_tags_idx is not None:
        lines = lines[:top_tags_idx]

    current_path = None
    current_method = None
    current_service = None
    in_operation_tags = False
    path_re = re.compile(r"^    (/\S*):$")
    method_re = re.compile(r"^        (get|post|put|patch|delete):$")
    tag_item_re = re.compile(r"^                - (.+)$")
    operation_id_re = re.compile(r"^            operationId: ")
    in_paths = False
    for line in lines:
        if line == "paths:":
            in_paths = True
        elif line == "components:":
            in_paths = False
        if in_paths:
            m = path_re.match(line)
            if m:
                current_path = m.group(1)
            m = method_re.match(line)
            if m:
                current_method = m.group(1)
                current_service = None
                in_operation_tags = False
        # 重写操作级 tags 里的 service 名为业务分组名
        if in_paths and line == "            tags:":
            in_operation_tags = True
            out.append(line)
            continue
        if in_operation_tags:
            m = tag_item_re.match(line)
            if m:
                current_service = m.group(1)
                if current_path and current_method and current_service:
                    new_tag, module = classify_tag(current_method, current_path, current_service)
                    out.append(f"                - {new_tag}")
                    out.append(f'            summary: "{module}"')
                else:
                    out.append(line)
                in_operation_tags = False
                continue
            in_operation_tags = False
        out.append(line)
        if in_paths and current_path and current_method and operation_id_re.match(line):
            scheme = classify_security(current_method, current_path)
            if scheme is None:
                out.append("            security: []")
            else:
                out.append("            security:")
                out.append(f"                - {scheme}: []")
            # 一个操作只有一个 operationId，重置方法避免重复插入
            current_method = None
    out.extend(render_tags_block())
    return "\n".join(out) + "\n"


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("用法: enrich_openapi.py <openapi.yaml>")
    target = Path(sys.argv[1])
    content = target.read_text(encoding="utf-8")
    enriched = enrich(content)
    target.write_text(enriched, encoding="utf-8")


if __name__ == "__main__":
    main()
