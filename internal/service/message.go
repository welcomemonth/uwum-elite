package service

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	messagev1 "github.com/welcomemonth/uwum-elite/api/message/v1"
	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func invalidMessageServiceParam(msg string) error {
	return errors.BadRequest(messagev1.ErrorReason_INVALID_MESSAGE_PARAMETER.String(), msg)
}

func parseMessageID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, messagebiz.ErrInvalidMessageID)
}

func parseMessageTargetID(raw string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, invalidMessageServiceParam("target_id 不是合法 UUID")
	}
	return parsed, nil
}

func convertMessageLog(m *messagebiz.MessageLog) *messagev1.MessageLog {
	if m == nil {
		return nil
	}
	return &messagev1.MessageLog{
		Id:          m.ID.String(),
		Scene:       m.Scene,
		TargetType:  m.TargetType,
		TargetId:    m.TargetID.String(),
		UserId:      derefUUIDString(m.UserID),
		PhoneMasked: mask.Phone(m.Phone),
		Template:    conv.DerefString(m.Template),
		DedupeKey:   conv.DerefString(m.DedupeKey),
		Status:      m.Status,
		Attempts:    int32(m.Attempts),
		LastError:   conv.DerefString(m.LastError),
		ScheduledAt: conv.TimestampOrNil(m.ScheduledAt),
		SentAt:      conv.TimestampOrNil(m.SentAt),
		CreatedAt:   timestamppb.New(m.CreatedAt),
		UpdatedAt:   timestamppb.New(m.UpdatedAt),
	}
}

// MessageService 是通知记录管理端的传输层适配器。
type MessageService struct {
	adminv1.UnimplementedMessageServiceServer

	uc *messagebiz.MessageUsecase
}

// NewMessageService 构造通知服务。
func NewMessageService(uc *messagebiz.MessageUsecase) *MessageService {
	return &MessageService{uc: uc}
}

// ListMessages 查询通知记录列表。
func (s *MessageService) ListMessages(ctx context.Context, req *messagev1.ListMessagesRequest) (*messagev1.MessageLogSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	var targetID *uuid.UUID
	if strings.TrimSpace(req.TargetId) != "" {
		parsed, err := parseMessageTargetID(req.TargetId)
		if err != nil {
			return nil, err
		}
		targetID = &parsed
	}
	logs, err := s.uc.ListMessages(ctx, &messagebiz.ListMessagesQuery{
		Scene:      req.Scene,
		Status:     req.Status,
		TargetType: req.TargetType,
		TargetID:   targetID,
		Offset:     int(pageToken.Offset),
		Limit:      int(req.PageSize),
	})
	if err != nil {
		return nil, err
	}
	set := &messagev1.MessageLogSet{Messages: make([]*messagev1.MessageLog, 0, len(logs))}
	if len(logs) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, m := range logs {
		set.Messages = append(set.Messages, convertMessageLog(m))
	}
	return set, nil
}

// GetMessage 查询通知详情。
func (s *MessageService) GetMessage(ctx context.Context, req *messagev1.GetMessageRequest) (*messagev1.MessageLog, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseMessageID(req.Id)
	if err != nil {
		return nil, err
	}
	log, err := s.uc.GetMessage(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertMessageLog(log), nil
}

// CreateMessage 创建通知（相同 dedupe_key 幂等返回已有记录）。
func (s *MessageService) CreateMessage(ctx context.Context, req *messagev1.CreateMessageRequest) (*messagev1.MessageLog, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	targetID, err := parseMessageTargetID(req.TargetId)
	if err != nil {
		return nil, err
	}
	var userID *uuid.UUID
	if strings.TrimSpace(req.UserId) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(req.UserId))
		if err != nil {
			return nil, invalidMessageServiceParam("user_id 不是合法 UUID")
		}
		userID = &parsed
	}
	log, _, err := s.uc.Enqueue(ctx, &messagebiz.MessageLog{
		Scene:       req.Scene,
		TargetType:  req.TargetType,
		TargetID:    targetID,
		UserID:      userID,
		Phone:       req.Phone,
		Template:    conv.StringPtrOrNil(req.Template),
		DedupeKey:   conv.StringPtrOrNil(req.DedupeKey),
		ScheduledAt: conv.TimeOrNil(req.ScheduledAt),
	})
	if err != nil {
		return nil, err
	}
	return convertMessageLog(log), nil
}

// SendMessage 发送或重试一条通知。
func (s *MessageService) SendMessage(ctx context.Context, req *messagev1.SendMessageRequest) (*messagev1.MessageLog, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseMessageID(req.Id)
	if err != nil {
		return nil, err
	}
	log, err := s.uc.SendMessage(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertMessageLog(log), nil
}

// DispatchMessages 批量发送到期通知。
func (s *MessageService) DispatchMessages(ctx context.Context, req *messagev1.DispatchMessagesRequest) (*messagev1.DispatchMessagesResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	sent, failed, err := s.uc.DispatchDue(ctx, time.Now().UTC(), int(req.Limit))
	if err != nil {
		return nil, err
	}
	return &messagev1.DispatchMessagesResponse{
		Sent: int32(sent), Failed: int32(failed), Total: int32(sent + failed),
	}, nil
}
