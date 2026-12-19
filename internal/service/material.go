package service

import (
	"context"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// 上传请求体上限（在业务层文件大小限制之外预留 multipart 开销）。
const (
	maxPhotoUploadBytes = 10 * 1024 * 1024
	maxAudioUploadBytes = 100 * 1024 * 1024
	multipartOverhead   = 1 * 1024 * 1024
)

// materialDerefString 返回可空字符串的值，空指针返回空串。
func materialDerefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// materialTimestampOrNil 把可空时间转换为 proto Timestamp。
func materialTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// materialStaticURL 由相对存储路径生成静态访问地址。
func materialStaticURL(rel string) string {
	if rel == "" {
		return ""
	}
	return "/static/" + rel
}

// convertMaterialFile 将资料文件 DO 转换为 DTO。
func convertMaterialFile(m *materialbiz.RegistrationMaterial) *materialv1.MaterialFile {
	if m == nil {
		return nil
	}
	out := &materialv1.MaterialFile{
		Id:             m.ID.String(),
		RegistrationId: m.RegistrationID.String(),
		Kind:           m.Kind,
		Path:           m.Path,
		OriginalName:   m.OriginalName,
		SizeBytes:      m.SizeBytes,
		MimeType:       m.MimeType,
		Status:         m.Status,
		UploadedAt:     timestamppb.New(m.UploadedAt),
		Url:            materialStaticURL(m.Path),
	}
	if m.UploadedByUserID != nil {
		out.UploadedByUserId = m.UploadedByUserID.String()
	}
	if m.UploadedByAdminID != nil {
		out.UploadedByAdminId = m.UploadedByAdminID.String()
	}
	return out
}

// convertMaterialContact 将催收记录 DO 转换为 DTO。
func convertMaterialContact(c *materialbiz.MaterialContact) *materialv1.MaterialContact {
	if c == nil {
		return nil
	}
	out := &materialv1.MaterialContact{
		Id:             c.ID.String(),
		RegistrationId: c.RegistrationID.String(),
		CreatedAt:      timestamppb.New(c.CreatedAt),
	}
	if c.Note != nil {
		out.Note = *c.Note
	}
	if c.CreatedByAdminID != nil {
		out.CreatedByAdminId = c.CreatedByAdminID.String()
	}
	return out
}

// convertMaterialSnapshot 将资料快照 DO 转换为 DTO。
func convertMaterialSnapshot(s *materialbiz.MaterialSnapshot) *materialv1.MaterialSnapshot {
	if s == nil {
		return nil
	}
	out := &materialv1.MaterialSnapshot{
		RegistrationId:   s.RegistrationID.String(),
		ContactPhone:     materialDerefString(s.ContactPhone),
		ProgramName:      materialDerefString(s.ProgramName),
		TeacherName:      materialDerefString(s.TeacherName),
		ExpressAddress:   materialDerefString(s.ExpressAddress),
		WorkIntro:        materialDerefString(s.WorkIntro),
		SpecialReq:       materialDerefString(s.SpecialReq),
		Photo:            convertMaterialFile(s.Photo),
		Audio:            convertMaterialFile(s.Audio),
		UpdatedAt:        materialTimestampOrNil(s.UpdatedAt),
		Readonly:         s.Readonly,
		MaterialDeadline: materialTimestampOrNil(s.MaterialDeadline),
		MaterialStatus: &materialv1.MaterialStatus{
			Total:     int32(s.Status.Total),
			Completed: int32(s.Status.Completed),
			Missing:   append([]string(nil), s.Status.Missing...),
		},
	}
	return out
}

// convertMissingMaterialItem 将未传齐名单条目 DO 转换为 DTO。
func convertMissingMaterialItem(it *materialbiz.MissingItem) *materialv1.MissingMaterialItem {
	if it == nil {
		return nil
	}
	return &materialv1.MissingMaterialItem{
		RegistrationId:    it.RegistrationID.String(),
		OrderNo:           materialDerefString(it.OrderNo),
		EventId:           it.EventID.String(),
		EventName:         it.EventName,
		GroupId:           it.GroupID.String(),
		Level:             it.Level,
		DanceType:         it.DanceType,
		PlayerNo:          it.PlayerNo,
		PlayerName:        it.PlayerName,
		ContactPhone:      materialDerefString(it.ContactPhone),
		Completed:         int32(it.Completed),
		Total:             int32(it.Total),
		MissingItems:      append([]string(nil), it.MissingItems...),
		MaterialDeadline:  materialTimestampOrNil(it.MaterialDeadline),
		MaterialUpdatedAt: materialTimestampOrNil(it.MaterialUpdatedAt),
		Contacted:         it.Contacted,
		ContactedAt:       materialTimestampOrNil(it.ContactedAt),
	}
}

// MaterialService 是后台报名资料管理服务的传输层适配器。
type MaterialService struct {
	adminv1.UnimplementedMaterialServiceServer

	uc *materialbiz.MaterialUsecase
}

// NewMaterialService 构造报名资料后台服务。
func NewMaterialService(uc *materialbiz.MaterialUsecase) *MaterialService {
	return &MaterialService{uc: uc}
}

// GetRegistrationMaterials 查询报名资料快照与完成度。
func (s *MaterialService) GetRegistrationMaterials(ctx context.Context, req *materialv1.GetRegistrationMaterialsRequest) (*materialv1.MaterialSnapshot, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.RegistrationId)
	if err != nil {
		return nil, err
	}
	snap, err := s.uc.GetMaterialSnapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertMaterialSnapshot(snap), nil
}

// UpdateRegistrationMaterials 局部更新报名文本资料。
func (s *MaterialService) UpdateRegistrationMaterials(ctx context.Context, req *materialv1.UpdateRegistrationMaterialsRequest) (*materialv1.MaterialSnapshot, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.RegistrationId)
	if err != nil {
		return nil, err
	}
	snap, err := s.uc.UpdateMaterialText(ctx, id, &materialbiz.TextUpdate{
		ProgramName:    req.ProgramName,
		TeacherName:    req.TeacherName,
		ContactPhone:   req.ContactPhone,
		ExpressAddress: req.ExpressAddress,
		WorkIntro:      req.WorkIntro,
		SpecialReq:     req.SpecialReq,
	})
	if err != nil {
		return nil, err
	}
	return convertMaterialSnapshot(snap), nil
}

// ListMissingMaterials 查询未传齐资料名单。
func (s *MaterialService) ListMissingMaterials(ctx context.Context, req *materialv1.ListMissingMaterialsRequest) (*materialv1.MissingMaterialItemSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	filter := &materialbiz.CandidateFilter{
		Level:     strings.TrimSpace(req.Level),
		DanceType: strings.TrimSpace(req.DanceType),
	}
	if strings.TrimSpace(req.EventId) != "" {
		id, err := uuid.Parse(req.EventId)
		if err != nil {
			return nil, eventbiz.ErrInvalidEventID
		}
		filter.EventID = &id
	}
	offset := int(pageToken.Offset)
	items, total, err := s.uc.ListMissingMaterials(ctx, &materialbiz.MissingQuery{
		Filter:        filter,
		MissingItem:   strings.TrimSpace(req.MissingItem),
		DeadlineState: strings.TrimSpace(req.DeadlineState),
		Offset:        offset,
		Limit:         int(req.PageSize),
		Now:           time.Now().UTC(),
	})
	if err != nil {
		return nil, err
	}
	set := &materialv1.MissingMaterialItemSet{
		Items: make([]*materialv1.MissingMaterialItem, 0, len(items)),
	}
	for _, it := range items {
		set.Items = append(set.Items, convertMissingMaterialItem(it))
	}
	if int64(offset+len(items)) < total {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// ContactRegistrationMaterial 追加一条资料催收联系记录。
func (s *MaterialService) ContactRegistrationMaterial(ctx context.Context, req *materialv1.ContactRegistrationMaterialRequest) (*materialv1.ContactRegistrationMaterialResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.RegistrationId)
	if err != nil {
		return nil, err
	}
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(ctx); ok {
		v := a.UserID
		adminID = &v
	}
	contact, err := s.uc.AddContact(ctx, id, stringPtrOrNil(req.Note), adminID)
	if err != nil {
		return nil, err
	}
	return &materialv1.ContactRegistrationMaterialResponse{
		RegistrationId: id.String(),
		Contacted:      true,
		Contact:        convertMaterialContact(contact),
	}, nil
}

// ListMaterialContacts 查询报名催收历史。
func (s *MaterialService) ListMaterialContacts(ctx context.Context, req *materialv1.ListMaterialContactsRequest) (*materialv1.MaterialContactSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.RegistrationId)
	if err != nil {
		return nil, err
	}
	contacts, err := s.uc.ListContacts(ctx, id)
	if err != nil {
		return nil, err
	}
	set := &materialv1.MaterialContactSet{
		Contacts: make([]*materialv1.MaterialContact, 0, len(contacts)),
	}
	for _, c := range contacts {
		set.Contacts = append(set.Contacts, convertMaterialContact(c))
	}
	return set, nil
}

// UploadMaterialHTTP 处理 multipart/form-data 的证件照/音频上传请求。
// 路由由 server 层按 PUT/POST /v1/registrations/{registration_id}/materials/{kind} 注册。
func (s *MaterialService) UploadMaterialHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	vars := ctx.Vars()
	regID, err := parseRegistrationID(vars.Get("registration_id"))
	if err != nil {
		return err
	}
	kind := vars.Get("kind")
	if kind == "" {
		// 原始上传路由按具体类型注册，路径最后一段即资料类型
		kind = path.Base(ctx.Request().URL.Path)
	}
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

	// 鉴权信息位于原始请求上下文
	reqCtx := ctx.Request().Context()
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(reqCtx); ok {
		v := a.UserID
		adminID = &v
	}
	snap, err := s.uc.UploadMaterial(reqCtx, &materialbiz.UploadInput{
		RegistrationID:    regID,
		Kind:              kind,
		OriginalName:      filename,
		Data:              data,
		UploadedByAdminID: adminID,
	})
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, convertMaterialSnapshot(snap))
}

// readMultipartFile 从 multipart/form-data 请求读取指定字段文件并限制大小。
// 上传失败（格式/字段缺失/超限）返回错误，由调用方映射为各自领域错误。
func readMultipartFile(ctx httpk.Context, field string, maxSize int64) ([]byte, string, error) {
	r := ctx.Request()
	r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxSize+multipartOverhead)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, "", err
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile(field)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 || int64(len(data)) > maxSize {
		return nil, "", io.ErrUnexpectedEOF
	}
	return data, header.Filename, nil
}

// NewMaterialStaticHandler 返回上传文件的静态访问处理器（允许 materials/、avatars/、audio-review/）。
// 不提供目录列表，未命中文件返回 404。
func NewMaterialStaticHandler() http.Handler {
	root := materialbiz.UploadDir()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, "/static/")
		if rel == "" || strings.HasSuffix(rel, "/") || strings.Contains(rel, "\x00") {
			http.NotFound(w, r)
			return
		}
		// 规范化路径，拒绝路径穿越
		clean := strings.TrimPrefix(path.Clean("/"+rel), "/")
		if clean == "" || clean == "." || strings.HasPrefix(clean, "../") || clean == ".." {
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(clean, "materials/") && !strings.HasPrefix(clean, "avatars/") &&
			!strings.HasPrefix(clean, "audio-review/") {
			http.NotFound(w, r)
			return
		}
		full := filepath.Join(root, filepath.FromSlash(clean))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})
}
