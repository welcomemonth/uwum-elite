package audioreview

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	audioreviewv1 "github.com/welcomemonth/uwum-elite/api/audioreview/v1"
)

var (
	// ErrAudioReviewSessionNotFound 表示音频核对会话不存在或链接 token 无效。
	ErrAudioReviewSessionNotFound = errors.NotFound(audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String(), "音频核对会话不存在或链接无效")
	// ErrInvalidAudioReviewSessionID 表示会话 ID 不是合法 UUID。
	ErrInvalidAudioReviewSessionID = errors.BadRequest(audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_SESSION_ID.String(), "音频核对会话 ID 不合法")
	// ErrInvalidAudioReviewItemID 表示条目 ID 不是合法 UUID。
	ErrInvalidAudioReviewItemID = errors.BadRequest(audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_ITEM_ID.String(), "音频条目 ID 不合法")
	// ErrAudioReviewItemNotFound 表示音频条目不存在。
	ErrAudioReviewItemNotFound = errors.NotFound(audioreviewv1.ErrorReason_AUDIO_REVIEW_ITEM_NOT_FOUND.String(), "音频条目不存在")
	// ErrAudioReviewItemsNotSupported 表示赛事报名来源会话不支持条目读写。
	ErrAudioReviewItemsNotSupported = errors.BadRequest(audioreviewv1.ErrorReason_AUDIO_REVIEW_ITEMS_NOT_SUPPORTED.String(), "仅 upload 来源批次支持条目操作")
	// ErrAudioReviewLinkDisabled 表示关联公共链接已停用。
	ErrAudioReviewLinkDisabled = errors.BadRequest(audioreviewv1.ErrorReason_AUDIO_REVIEW_LINK_DISABLED.String(), "音频核对链接已停用")
	// ErrInvalidAudioReviewFile 表示上传音频文件不合法。
	ErrInvalidAudioReviewFile = errors.BadRequest(audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_FILE.String(), "上传音频文件不合法")
)

// invalidAudioReviewParam 构造参数校验错误。
func invalidAudioReviewParam(format string, args ...any) error {
	return errors.BadRequest(
		audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
