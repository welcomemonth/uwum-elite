package service

import (
	"context"
	"testing"

	"github.com/go-kratos/kratos/v3/errors"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
)

// TestCheckH5WechatUA 验证 UA 限制仅在 wechat 模式生效，open 调试模式允许普通浏览器访问。
func TestCheckH5WechatUA(t *testing.T) {
	openUC := lotbiz.NewLotteryH5Usecase(nil, nil, nil, nil, nil,
		lotbiz.H5Options{AuthMode: lotbiz.H5AuthModeOpen}, nil)
	wechatUC := lotbiz.NewLotteryH5Usecase(nil, nil, nil, nil, nil,
		lotbiz.H5Options{AuthMode: lotbiz.H5AuthModeWechat}, nil)

	openSvc := NewLotterySessionService(nil, openUC)
	if err := openSvc.checkH5WechatUA(context.Background()); err != nil {
		t.Fatalf("open 模式不应校验 UA，实际 err=%v", err)
	}

	wechatSvc := NewLotterySessionService(nil, wechatUC)
	err := wechatSvc.checkH5WechatUA(context.Background())
	if !errors.Is(err, lotbiz.ErrLotterySessionNotFound) {
		t.Fatalf("wechat 模式非微信 UA 应返回 404，实际 err=%v", err)
	}
}
