package data

import (
	"context"
	"fmt"

	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
	"github.com/welcomemonth/uwum-elite/pkg/sms"
)

// NewNotificationSender 根据环境变量创建短信发送器（委托 pkg/sms）：
//   - SMS_MOCK=1 或三项密钥均未配置：mock 发送器（只写日志，template=mock_fail 模拟失败）
//   - 三项密钥（SMS_ACCESS_KEY_ID / SMS_ACCESS_KEY_SECRET / SMS_SIGN_NAME）齐全：阿里云短信
//   - 只配置部分密钥：返回启动错误
func NewNotificationSender() (messagebiz.Sender, error) {
	sender, err := sms.NewFromEnv()
	if err != nil {
		return nil, err
	}
	return &notificationSender{sender: sender}, nil
}

// notificationSender 将 message_logs 发送记录适配为 pkg/sms 请求。
type notificationSender struct {
	sender sms.Sender
}

func (s *notificationSender) Send(ctx context.Context, msg *messagebiz.MessageLog) error {
	if msg == nil {
		return fmt.Errorf("message is nil")
	}
	template := ""
	if msg.Template != nil {
		template = *msg.Template
	}
	return s.sender.Send(ctx, &sms.Request{
		Phone:      msg.Phone,
		Template:   template,
		Scene:      msg.Scene,
		TargetType: msg.TargetType,
		TargetID:   msg.TargetID.String(),
	})
}
