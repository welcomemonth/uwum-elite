package data

import (
	"context"
	"fmt"
	"os"
	"strings"

	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/sms"
)

// NewNotificationSender 按配置创建短信发送器（委托 pkg/sms）：
//   - AccessKeyId / AccessKeySecret / SignName 作为一组凭据从环境变量读取；
//   - mock 来自 config.yaml 的 sms（回退旧环境变量 SMS_MOCK）；
//   - mock 或三项凭据均未配置：mock 发送器；三项齐全：阿里云短信；只配置部分：返回启动错误。
func NewNotificationSender(smsCfg *conf.Sms) (messagebiz.Sender, error) {
	var mockPtr *bool
	if smsCfg != nil {
		mockPtr = smsCfg.Mock
	}
	sender, err := sms.New(&sms.Config{
		AccessKeyID:     strings.TrimSpace(os.Getenv(sms.EnvAccessKeyID)),
		AccessKeySecret: strings.TrimSpace(os.Getenv(sms.EnvAccessKeySecret)),
		SignName:        strings.TrimSpace(os.Getenv(sms.EnvSignName)),
		Mock:            pickBool(mockPtr, sms.EnvMock),
	})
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
