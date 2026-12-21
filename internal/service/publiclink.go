package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	publiclinkv1 "github.com/welcomemonth/uwum-elite/api/publiclink/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertPublicLink 将公共链接领域模型 DO 转换为接口返回的 DTO。
func convertPublicLink(l *linkbiz.PublicLink) *publiclinkv1.PublicLink {
	out := &publiclinkv1.PublicLink{
		Id:         l.ID.String(),
		Token:      l.Token,
		Kind:       l.Kind,
		AuthPolicy: l.AuthPolicy,
		Status:     l.Status,
		StartAt:    conv.TimestampOrNil(l.StartAt),
		EndAt:      conv.TimestampOrNil(l.EndAt),
		CreatedAt:  timestamppb.New(l.CreatedAt),
		UpdatedAt:  timestamppb.New(l.UpdatedAt),
	}
	if l.Title != nil {
		out.Title = *l.Title
	}
	if l.ShareDesc != nil {
		out.ShareDesc = *l.ShareDesc
	}
	if l.ShareImage != nil {
		out.ShareImage = *l.ShareImage
	}
	if l.Config != nil {
		out.Config = *l.Config
	}
	if l.CreatedByAdminID != nil {
		out.CreatedByAdminId = l.CreatedByAdminID.String()
	}
	return out
}

// parsePublicLinkID 将接口链接 ID 解析为 UUID，非法时返回领域错误。
func parsePublicLinkID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, linkbiz.ErrInvalidPublicLinkID)
}

// PublicLinkService 是后台公共链接管理服务的传输层适配器。
type PublicLinkService struct {
	adminv1.UnimplementedPublicLinkServiceServer

	uc       *linkbiz.PublicLinkUsecase
	official wechatofficialbiz.Provider
}

// NewPublicLinkService 构造公共链接后台服务。
func NewPublicLinkService(uc *linkbiz.PublicLinkUsecase, official wechatofficialbiz.Provider) *PublicLinkService {
	return &PublicLinkService{uc: uc, official: official}
}

// ListPublicLinks 实现公共链接列表查询，支持 AIP 过滤、排序、分页。
func (s *PublicLinkService) ListPublicLinks(ctx context.Context, req *publiclinkv1.ListPublicLinksRequest) (*publiclinkv1.PublicLinkSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("token", filtering.TypeString),
		filtering.DeclareIdent("kind", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	filter, err := filtering.ParseFilter(req, declarations)
	if err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	orderBy, err := ordering.ParseOrderBy(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	list, err := s.uc.ListPublicLinks(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &publiclinkv1.PublicLinkSet{PublicLinks: make([]*publiclinkv1.PublicLink, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, l := range list {
		set.PublicLinks = append(set.PublicLinks, convertPublicLink(l))
	}
	return set, nil
}

// GetPublicLink 实现公共链接详情查询。
func (s *PublicLinkService) GetPublicLink(ctx context.Context, req *publiclinkv1.GetPublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	l, err := s.uc.GetPublicLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(l), nil
}

// ResolvePublicLink 按 token 解析可用链接。
func (s *PublicLinkService) ResolvePublicLink(ctx context.Context, req *publiclinkv1.ResolvePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	l, err := s.uc.ResolvePublicLink(ctx, req.Token)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(l), nil
}

// CreatePublicLink 实现公共链接创建。
func (s *PublicLinkService) CreatePublicLink(ctx context.Context, req *publiclinkv1.CreatePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	adminID := auth.AdminID(ctx)
	created, err := s.uc.CreatePublicLink(ctx, &linkbiz.PublicLink{
		Kind:             req.Kind,
		Title:            conv.StringPtrOrNil(req.Title),
		AuthPolicy:       req.AuthPolicy,
		StartAt:          conv.TimeOrNil(req.StartAt),
		EndAt:            conv.TimeOrNil(req.EndAt),
		ShareDesc:        conv.StringPtrOrNil(req.ShareDesc),
		ShareImage:       conv.StringPtrOrNil(req.ShareImage),
		Config:           conv.StringPtrOrNil(req.Config),
		CreatedByAdminID: adminID,
	})
	if err != nil {
		return nil, err
	}
	return convertPublicLink(created), nil
}

// UpdatePublicLink 实现公共链接更新。
func (s *PublicLinkService) UpdatePublicLink(ctx context.Context, req *publiclinkv1.UpdatePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdatePublicLink(ctx, &linkbiz.PublicLink{
		ID:         id,
		Title:      conv.StringPtrOrNil(req.Title),
		StartAt:    conv.TimeOrNil(req.StartAt),
		EndAt:      conv.TimeOrNil(req.EndAt),
		ShareDesc:  conv.StringPtrOrNil(req.ShareDesc),
		ShareImage: conv.StringPtrOrNil(req.ShareImage),
		Config:     conv.StringPtrOrNil(req.Config),
	})
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}

// DisablePublicLink 实现停用公共链接。
func (s *PublicLinkService) DisablePublicLink(ctx context.Context, req *publiclinkv1.DisablePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.DisablePublicLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}

// EnablePublicLink 实现启用公共链接。
func (s *PublicLinkService) EnablePublicLink(ctx context.Context, req *publiclinkv1.EnablePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.EnablePublicLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}

// shareImageMultipartOverhead 是 multipart 请求体在文件大小上限之外预留的开销。
const shareImageMultipartOverhead = 1 * 1024 * 1024

// UploadShareImageHTTP 处理公共链接分享图上传（multipart/form-data 字段 file）。
// 路由由 server 层按 POST /v1/public-links/share-image 注册。
func (s *PublicLinkService) UploadShareImageHTTP(ctx httpk.Context) error {
	if err := requireAdminWrite(ctx); err != nil {
		return err
	}
	data, contentType, err := readShareImageFile(ctx, "file", linkbiz.MaxShareImageSize)
	if err != nil {
		return errors.BadRequest(
			publiclinkv1.ErrorReason_INVALID_PUBLIC_LINK_PARAMETER.String(),
			err.Error(),
		)
	}
	url, err := s.uc.UploadShareImage(contentType, data)
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, map[string]string{"url": url})
}

// readShareImageFile 读取 multipart 文件字段并返回字节与声明的 Content-Type。
func readShareImageFile(ctx httpk.Context, field string, maxSize int64) ([]byte, string, error) {
	r := ctx.Request()
	r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxSize+shareImageMultipartOverhead)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, "", fmt.Errorf("上传请求格式不合法或文件超过 2MB")
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile(field)
	if err != nil {
		return nil, "", fmt.Errorf("缺少文件字段 %s", field)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取上传文件失败")
	}
	if len(data) == 0 || int64(len(data)) > maxSize {
		return nil, "", fmt.Errorf("分享图大小必须在 1 字节到 2MB 之间")
	}
	return data, header.Header.Get("Content-Type"), nil
}

// ResolveH5ShareConfig 返回 H5 页面分享卡片配置（默认分享图/标题/描述）及微信 JS-SDK 签名。
func (s *PublicLinkService) ResolveH5ShareConfig(ctx context.Context, req *publiclinkv1.ResolveH5ShareConfigRequest) (*publiclinkv1.H5ShareConfig, error) {
	link, err := s.uc.ResolvePublicLink(ctx, req.GetToken())
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(conv.DerefString(link.Title))
	desc := strings.TrimSpace(conv.DerefString(link.ShareDesc))
	image := strings.TrimSpace(conv.DerefString(link.ShareImage))
	switch link.Kind {
	case linkbiz.KindLottery:
		if title == "" {
			title = "优舞盟赛事抽签"
		}
		if desc == "" {
			desc = "点击进入优舞盟赛事抽签"
		}
	case linkbiz.KindAudioReview:
		if title == "" {
			title = "优舞盟音频核对"
		}
		if desc == "" {
			desc = "点击查看优舞盟音频核对列表"
		}
	}
	if image == "" {
		image = linkbiz.DefaultShareImageURL
	}
	out := &publiclinkv1.H5ShareConfig{Title: title, Desc: desc, Image: image}
	pageURL := strings.TrimSpace(req.GetPageUrl())
	if s.official != nil && pageURL != "" {
		cfg, err := s.official.SignJSAPI(ctx, pageURL)
		if err != nil {
			slog.WarnContext(ctx, "wechat.share_jsapi_sign_failed",
				slog.String("event", "wechat.share_jsapi_sign_failed"),
				slog.String("link_kind", link.Kind),
				slog.String("error", err.Error()),
			)
		} else if cfg != nil {
			out.AppId = cfg.AppID
			out.Timestamp = cfg.Timestamp
			out.NonceStr = cfg.NonceStr
			out.Signature = cfg.Signature
			out.JsapiReady = true
		}
	}
	return out, nil
}

// RegeneratePublicLinkToken 实现重新生成 token。
func (s *PublicLinkService) RegeneratePublicLinkToken(ctx context.Context, req *publiclinkv1.RegeneratePublicLinkTokenRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.RegenerateToken(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}
