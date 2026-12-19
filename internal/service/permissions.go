package service

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/go-kratos/kratos/v3/transport"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// 后台服务层权限 helper（角色矩阵统一入口）：
//
//	super_admin > admin > cs
//	- requireStaffRead：后台任意角色只读（super_admin / admin / cs）
//	- requireStaffWrite：文档允许 cs 参与的登记/维护动作（客服工单、资料催收标记、音频核对）
//	- requireAdminWrite：管理类写操作（super_admin / admin；cs 返回 403 PERMISSION_DENIED）
//	- requireSuperAdmin：超级管理员专属（管理员账号管理）
//	- requireAdmin：仅 admin / super_admin 可用的管理域（机构/返点/归属/日志等）
func requireStaffRead(ctx context.Context) error {
	return auth.RequireStaff(ctx)
}

func requireStaffWrite(ctx context.Context) error {
	return auth.RequireStaff(ctx)
}

func requireAdminWrite(ctx context.Context) error {
	return auth.RequireAdmin(ctx)
}

func requireSuperAdmin(ctx context.Context) error {
	return auth.RequireSuperAdmin(ctx)
}

func requireAdmin(ctx context.Context) error {
	return auth.RequireAdmin(ctx)
}

// clientIPFromContext 从 kratos HTTP 传输上下文提取来源 IP（用于登录失败 IP 维度辅助锁定）。
func clientIPFromContext(ctx context.Context) string {
	tr, ok := transport.FromServerContext(ctx)
	if !ok {
		return ""
	}
	htr, ok := tr.(interface{ Request() *http.Request })
	if !ok {
		return ""
	}
	req := htr.Request()
	if req == nil {
		return ""
	}
	addr := strings.TrimSpace(req.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
