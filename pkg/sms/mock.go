package sms

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

type mockSender struct {
	logger *slog.Logger
}

func (s *mockSender) Send(ctx context.Context, req *Request) error {
	if err := req.Validate(); err != nil {
		return err
	}
	template := strings.TrimSpace(req.Template)
	if template == MockFailTemplate {
		return fmt.Errorf("%w: mock sms send failed", ErrSendFailed)
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	s.logger.InfoContext(ctx, "sms.mock",
		slog.String("scene", req.Scene),
		slog.String("target_type", req.TargetType),
		slog.String("target_id", req.TargetID),
		slog.String("phone", mask.Phone(strings.TrimSpace(req.Phone))),
		slog.String("template", template),
	)
	return nil
}
