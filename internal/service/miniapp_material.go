package service

import (
	"context"
	"io"
	"net/http"
	"path"

	"github.com/go-kratos/kratos/v3/errors"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"google.golang.org/protobuf/encoding/protojson"
)

// maxMaterialTextBodyBytes 是文本资料 JSON 请求体上限，避免超大请求体占用内存。
const maxMaterialTextBodyBytes = 64 * 1024

// requireMiniappUser 校验当前请求为已登录的小程序普通用户并返回用户 ID。
// 用户 Bearer token 的 audience 校验由 /v1/miniapp 前缀中间件完成。
func requireMiniappUser(ctx context.Context) (*uuid.UUID, error) {
	if err := auth.RequireUser(ctx); err != nil {
		return nil, err
	}
	userID := auth.UserID(ctx)
	if userID == nil || *userID == uuid.Nil {
		return nil, auth.ErrUnauthenticated
	}
	return userID, nil
}

// miniappMaterialParamError 构造与后台一致的资料参数校验错误（reason=INVALID_MATERIAL_PARAMETER）。
func miniappMaterialParamError(msg string) error {
	return errors.BadRequest(materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String(), msg)
}

// decodeMiniappMaterialTextUpdate 解析文本资料更新 JSON 请求体。
// 复用 material.v1.UpdateRegistrationMaterialsRequest 的可选字段语义：
// 未传字段为 nil（不修改），空串为清空；同时兼容 snake_case 与 camelCase 字段名。
func decodeMiniappMaterialTextUpdate(ctx httpk.Context) (*materialv1.UpdateRegistrationMaterialsRequest, error) {
	r := ctx.Request()
	if r.Body == nil {
		return nil, miniappMaterialParamError("请求体不是合法 JSON")
	}
	r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxMaterialTextBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, miniappMaterialParamError("请求体过大或读取失败")
	}
	if len(raw) == 0 {
		return nil, miniappMaterialParamError("请求体不是合法 JSON")
	}
	req := &materialv1.UpdateRegistrationMaterialsRequest{}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(raw, req); err != nil {
		return nil, miniappMaterialParamError("请求体不是合法 JSON")
	}
	return req, nil
}

// GetMiniappMaterialsHTTP 处理 GET /v1/miniapp/registrations/{registration_id}/materials。
// 仅报名单本人可读取；已截止仍可读取并返回 readonly=true。
func (s *MaterialService) GetMiniappMaterialsHTTP(ctx httpk.Context) error {
	reqCtx := ctx.Request().Context()
	userID, err := requireMiniappUser(reqCtx)
	if err != nil {
		return err
	}
	regID, err := parseRegistrationID(ctx.Vars().Get("registration_id"))
	if err != nil {
		return err
	}
	snap, err := s.uc.GetMyMaterialSnapshot(reqCtx, regID, *userID)
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, convertMaterialSnapshot(snap))
}

// UpdateMiniappMaterialsHTTP 处理 PUT /v1/miniapp/registrations/{registration_id}/materials。
// 仅报名单本人、有效报名且未过资料截止时间可修改；只更新显式提交的字段。
func (s *MaterialService) UpdateMiniappMaterialsHTTP(ctx httpk.Context) error {
	reqCtx := ctx.Request().Context()
	userID, err := requireMiniappUser(reqCtx)
	if err != nil {
		return err
	}
	regID, err := parseRegistrationID(ctx.Vars().Get("registration_id"))
	if err != nil {
		return err
	}
	req, err := decodeMiniappMaterialTextUpdate(ctx)
	if err != nil {
		return err
	}
	snap, err := s.uc.UpdateMyMaterialText(reqCtx, regID, *userID, &materialbiz.TextUpdate{
		ProgramName:    req.ProgramName,
		TeacherName:    req.TeacherName,
		ContactPhone:   req.ContactPhone,
		ExpressAddress: req.ExpressAddress,
		WorkIntro:      req.WorkIntro,
		SpecialReq:     req.SpecialReq,
	})
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, convertMaterialSnapshot(snap))
}

// UploadMiniappMaterialHTTP 处理 PUT/POST /v1/miniapp/registrations/{registration_id}/materials/{photo|audio}。
// 复用后台 multipart 解析与 material biz 文件校验/替换落盘流程，记录 uploaded_by_user_id。
func (s *MaterialService) UploadMiniappMaterialHTTP(ctx httpk.Context) error {
	reqCtx := ctx.Request().Context()
	userID, err := requireMiniappUser(reqCtx)
	if err != nil {
		return err
	}
	regID, err := parseRegistrationID(ctx.Vars().Get("registration_id"))
	if err != nil {
		return err
	}
	// 原始上传路由按具体类型注册，路径最后一段即资料类型
	kind := path.Base(ctx.Request().URL.Path)
	maxSize := int64(maxPhotoUploadBytes)
	switch kind {
	case materialbiz.KindPhoto:
	case materialbiz.KindAudio:
		maxSize = maxAudioUploadBytes
	default:
		return materialbiz.ErrInvalidMaterialKind
	}
	data, filename, err := readMultipartFile(ctx, kind, maxSize)
	if err != nil {
		return materialbiz.ErrInvalidMaterialFile
	}
	snap, err := s.uc.UploadMyMaterial(reqCtx, regID, *userID, kind, filename, data)
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, convertMaterialSnapshot(snap))
}
