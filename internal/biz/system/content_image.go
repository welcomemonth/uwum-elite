package system

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"image/png"
	"mime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/filestore"
)

// 内容图片上传相关常量。
const (
	// ContentKeyOfficialAccount 是唯一支持图片上传的内容 key。
	ContentKeyOfficialAccount = "official_account"
	// ActionContentUploadImage 是内容图片上传的操作日志动作。
	ActionContentUploadImage = "admin.content.upload_image"
	// MaxContentImageSize 是内容图片大小上限（2MB）。
	MaxContentImageSize = 2 * 1024 * 1024

	contentImageDir       = "content/"
	contentImageURLPrefix = "/static/content/"
	contentTypePNG        = "image/png"
	contentTypeJPEG       = "image/jpeg"
)

var (
	pngMagic  = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	jpegMagic = []byte{0xff, 0xd8, 0xff}
)

// UploadContentImage 校验并保存内容图片，更新 settings 中 key 的 value.image_url 字段。
// 仅 official_account 支持；现有 value 必须是合法 JSON 对象（缺失时视为空对象）。
// 审计日志写入失败仅记录告警，不影响主流程。
func (uc *ContentUsecase) UploadContentImage(ctx context.Context, key, contentType string, data []byte, adminID *uuid.UUID) (*Content, error) {
	key = strings.TrimSpace(key)
	if _, ok := contentKeys[key]; !ok {
		return nil, ErrContentNotFound
	}
	if key != ContentKeyOfficialAccount {
		return nil, invalidContentParam("仅 %s 支持图片上传", ContentKeyOfficialAccount)
	}
	ext, err := validateContentImage(contentType, data)
	if err != nil {
		return nil, err
	}

	existing, err := uc.repo.FindSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	obj := make(map[string]any)
	if existing != nil {
		trimmed := strings.TrimSpace(existing.Value)
		if trimmed == "" || json.Unmarshal([]byte(trimmed), &obj) != nil || obj == nil {
			return nil, invalidContentParam("现有内容配置不是合法 JSON 对象")
		}
	}
	oldImageURL, _ := obj["image_url"].(string)

	// 随机文件名，扩展名由内容判定
	fileName := uuid.NewString() + "." + ext
	relPath := contentImageDir + fileName
	imageURL := contentImageURLPrefix + fileName
	obj["image_url"] = imageURL
	newValue, err := marshalContentJSON(obj)
	if err != nil {
		return nil, invalidContentParam("生成内容配置失败")
	}

	root := filestore.UploadDir()
	fullPath, err := filestore.SafeJoin(root, relPath)
	if err != nil {
		return nil, err
	}
	if err := filestore.WriteFile(fullPath, data); err != nil {
		return nil, err
	}
	saved, err := uc.repo.SaveSetting(ctx, key, newValue, time.Now().UTC())
	if err != nil {
		filestore.Remove(root, relPath)
		return nil, err
	}

	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: ActionContentUploadImage,
		TargetType: "settings", TargetID: key,
		Detail: map[string]string{
			"file_name":     fileName,
			"old_image_url": oldImageURL,
			"new_image_url": imageURL,
		},
	})
	return saved, nil
}

// validateContentImage 校验 Content-Type、文件魔数与大小，返回落盘扩展名（png / jpg）。
func validateContentImage(contentType string, data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxContentImageSize {
		return "", invalidContentParam("图片大小必须在 1 字节到 2MB 之间")
	}
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err != nil || mediaType == "" {
		return "", invalidContentParam("Content-Type 必须是 image/png 或 image/jpeg")
	}
	switch mediaType {
	case contentTypePNG:
		if !bytes.HasPrefix(data, pngMagic) {
			return "", invalidContentParam("文件内容不是合法 PNG 图片")
		}
		cfg, decErr := png.DecodeConfig(bytes.NewReader(data))
		if decErr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return "", invalidContentParam("文件内容不是合法 PNG 图片")
		}
		return "png", nil
	case contentTypeJPEG:
		if !bytes.HasPrefix(data, jpegMagic) {
			return "", invalidContentParam("文件内容不是合法 JPEG 图片")
		}
		cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(data))
		if decErr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return "", invalidContentParam("文件内容不是合法 JPEG 图片")
		}
		return "jpg", nil
	default:
		return "", invalidContentParam("图片仅支持 png / jpg")
	}
}

// marshalContentJSON 序列化 JSON 对象，关闭 HTML 转义以保留原有文案与 URL。
func marshalContentJSON(obj map[string]any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}
