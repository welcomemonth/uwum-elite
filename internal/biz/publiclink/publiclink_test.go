package publiclink

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	publiclinkv1 "github.com/welcomemonth/uwum-elite/api/publiclink/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

type fakeLinkRepo struct {
	items       map[uuid.UUID]*PublicLink
	createCalls int
	updateCalls int
}

func newFakeLinkRepo() *fakeLinkRepo {
	return &fakeLinkRepo{items: make(map[uuid.UUID]*PublicLink)}
}

func (r *fakeLinkRepo) FindByID(_ context.Context, id uuid.UUID) (*PublicLink, error) {
	l, ok := r.items[id]
	if !ok {
		return nil, ErrPublicLinkNotFound
	}
	cp := *l
	return &cp, nil
}

func (r *fakeLinkRepo) FindByToken(_ context.Context, token string) (*PublicLink, error) {
	for _, l := range r.items {
		if l.Token == token {
			cp := *l
			return &cp, nil
		}
	}
	return nil, ErrPublicLinkNotFound
}

func (r *fakeLinkRepo) ListPublicLinks(context.Context, ...biz.ListOption) ([]*PublicLink, error) {
	out := make([]*PublicLink, 0, len(r.items))
	for _, l := range r.items {
		cp := *l
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeLinkRepo) CreatePublicLink(_ context.Context, l *PublicLink) (*PublicLink, error) {
	r.createCalls++
	for _, existing := range r.items {
		if existing.Token == l.Token {
			return nil, ErrPublicLinkTokenConflict
		}
	}
	if l.ID == uuid.Nil {
		l.ID = uuid.New()
	}
	cp := *l
	r.items[l.ID] = &cp
	return l, nil
}

func (r *fakeLinkRepo) UpdatePublicLink(_ context.Context, l *PublicLink) (*PublicLink, error) {
	r.updateCalls++
	if _, ok := r.items[l.ID]; !ok {
		return nil, ErrPublicLinkNotFound
	}
	for id, existing := range r.items {
		if id != l.ID && existing.Token == l.Token {
			return nil, ErrPublicLinkTokenConflict
		}
	}
	cp := *l
	r.items[l.ID] = &cp
	return l, nil
}

func requireLinkReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9]{16,}$`)

func TestCreatePublicLink_PoliciesAndToken(t *testing.T) {
	uc := NewPublicLinkUsecase(newFakeLinkRepo(), nil)
	adminID := uuid.New()

	// lottery 默认 wechat_oauth
	lottery, err := uc.CreatePublicLink(context.Background(), &PublicLink{
		Kind: KindLottery, Title: strPtr(" 2027 抽签 "), Config: strPtr(`{"schema_version":1}`), CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建抽签链接失败: %v", err)
	}
	if lottery.AuthPolicy != AuthPolicyWechatOAuth || lottery.Status != StatusActive {
		t.Fatalf("抽签链接默认策略/状态异常: policy=%s status=%s", lottery.AuthPolicy, lottery.Status)
	}
	if !tokenPattern.MatchString(lottery.Token) {
		t.Fatalf("token 应为 16 位以上字母数字，实际=%q", lottery.Token)
	}
	if lottery.Title == nil || *lottery.Title != "2027 抽签" {
		t.Fatalf("标题应去除首尾空白: %v", lottery.Title)
	}

	// audio_review 默认 none
	audio, err := uc.CreatePublicLink(context.Background(), &PublicLink{Kind: KindAudioReview})
	if err != nil {
		t.Fatalf("创建音频核对链接失败: %v", err)
	}
	if audio.AuthPolicy != AuthPolicyNone {
		t.Fatalf("音频核对链接默认策略应为 none，实际=%s", audio.AuthPolicy)
	}
	if audio.Token == lottery.Token {
		t.Fatal("不同链接 token 应不同")
	}
}

func TestCreatePublicLink_Validation(t *testing.T) {
	uc := NewPublicLinkUsecase(newFakeLinkRepo(), nil)
	past := time.Now().Add(-time.Hour).UTC()
	future := time.Now().Add(time.Hour).UTC()
	cases := []struct {
		name string
		in   *PublicLink
	}{
		{name: "空请求", in: nil},
		{name: "非法 kind", in: &PublicLink{Kind: "other"}},
		{name: "lottery 配 none", in: &PublicLink{Kind: KindLottery, AuthPolicy: AuthPolicyNone}},
		{name: "audio_review 配 wechat_oauth", in: &PublicLink{Kind: KindAudioReview, AuthPolicy: AuthPolicyWechatOAuth}},
		{name: "非法策略", in: &PublicLink{Kind: KindLottery, AuthPolicy: "token"}},
		{name: "非法 config JSON", in: &PublicLink{Kind: KindAudioReview, Config: strPtr("not-json")}},
		{name: "结束早于开始", in: &PublicLink{Kind: KindAudioReview, StartAt: &future, EndAt: &past}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreatePublicLink(context.Background(), tc.in)
			requireLinkReason(t, err, publiclinkv1.ErrorReason_INVALID_PUBLIC_LINK_PARAMETER.String())
		})
	}
	// 合法时间窗（start == end 允许）
	start := time.Now().UTC()
	end := start
	if _, err := uc.CreatePublicLink(context.Background(), &PublicLink{
		Kind: KindAudioReview, StartAt: &start, EndAt: &end,
	}); err != nil {
		t.Fatalf("合法时间窗应允许: %v", err)
	}
}

func TestUpdatePublicLink_ImmutableFields(t *testing.T) {
	repo := newFakeLinkRepo()
	uc := NewPublicLinkUsecase(repo, nil)
	created, err := uc.CreatePublicLink(context.Background(), &PublicLink{
		Kind: KindLottery, Title: strPtr("旧标题"), Config: strPtr(`{"a":1}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := uc.UpdatePublicLink(context.Background(), &PublicLink{
		ID:         created.ID,
		Kind:       KindAudioReview,       // 不可改
		AuthPolicy: AuthPolicyNone,        // 不可改
		Status:     StatusDisabled,        // 不可改
		Token:      "tampered-token-1234", // 不可改
		Title:      strPtr("新标题"),
		ShareDesc:  strPtr("分享描述"),
		Config:     strPtr(`{"b":2}`),
	})
	if err != nil {
		t.Fatalf("更新链接失败: %v", err)
	}
	if updated.Title == nil || *updated.Title != "新标题" || updated.ShareDesc == nil || *updated.ShareDesc != "分享描述" {
		t.Fatalf("可编辑字段未更新: %+v", updated)
	}
	if updated.Kind != KindLottery || updated.AuthPolicy != AuthPolicyWechatOAuth || updated.Status != StatusActive || updated.Token != created.Token {
		t.Fatalf("不可变字段被改写: %+v", updated)
	}
	// 非法 JSON
	_, err = uc.UpdatePublicLink(context.Background(), &PublicLink{ID: created.ID, Config: strPtr("[")})
	requireLinkReason(t, err, publiclinkv1.ErrorReason_INVALID_PUBLIC_LINK_PARAMETER.String())
	// 不存在
	_, err = uc.UpdatePublicLink(context.Background(), &PublicLink{ID: uuid.New()})
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_NOT_FOUND.String())
}

func TestDisableEnableAndRegenerateToken(t *testing.T) {
	uc := NewPublicLinkUsecase(newFakeLinkRepo(), nil)
	created, err := uc.CreatePublicLink(context.Background(), &PublicLink{Kind: KindLottery})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := uc.DisablePublicLink(context.Background(), created.ID)
	if err != nil || disabled.Status != StatusDisabled {
		t.Fatalf("停用失败: %+v err=%v", disabled, err)
	}
	// 重复停用幂等
	again, err := uc.DisablePublicLink(context.Background(), created.ID)
	if err != nil || again.Status != StatusDisabled {
		t.Fatalf("重复停用应幂等: %+v err=%v", again, err)
	}
	enabled, err := uc.EnablePublicLink(context.Background(), created.ID)
	if err != nil || enabled.Status != StatusActive {
		t.Fatalf("启用失败: %+v err=%v", enabled, err)
	}
	// 重新生成 token
	oldToken := created.Token
	regenerated, err := uc.RegenerateToken(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("重新生成 token 失败: %v", err)
	}
	if regenerated.Token == oldToken || !tokenPattern.MatchString(regenerated.Token) {
		t.Fatalf("token 应已更换: old=%q new=%q", oldToken, regenerated.Token)
	}
}

func TestResolvePublicLink(t *testing.T) {
	uc := NewPublicLinkUsecase(newFakeLinkRepo(), nil)
	created, err := uc.CreatePublicLink(context.Background(), &PublicLink{Kind: KindLottery})
	if err != nil {
		t.Fatal(err)
	}
	got, err := uc.ResolvePublicLink(context.Background(), created.Token)
	if err != nil || got.ID != created.ID {
		t.Fatalf("解析有效 token 失败: %+v err=%v", got, err)
	}
	// 不存在
	_, err = uc.ResolvePublicLink(context.Background(), "missingtoken123456")
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_NOT_FOUND.String())
	// 已停用
	if _, err := uc.DisablePublicLink(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	_, err = uc.ResolvePublicLink(context.Background(), created.Token)
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_DISABLED.String())
	if _, err := uc.EnablePublicLink(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	// 未到开始时间 / 已过结束时间
	future := time.Now().Add(time.Hour).UTC()
	notStarted, _ := uc.CreatePublicLink(context.Background(), &PublicLink{Kind: KindAudioReview, StartAt: &future})
	_, err = uc.ResolvePublicLink(context.Background(), notStarted.Token)
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_EXPIRED.String())
	past := time.Now().Add(-2 * time.Hour).UTC()
	pastEnd := time.Now().Add(-time.Hour).UTC()
	ended, _ := uc.CreatePublicLink(context.Background(), &PublicLink{Kind: KindAudioReview, StartAt: &past, EndAt: &pastEnd})
	_, err = uc.ResolvePublicLink(context.Background(), ended.Token)
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_EXPIRED.String())
}

func TestGetListNotFound(t *testing.T) {
	uc := NewPublicLinkUsecase(newFakeLinkRepo(), nil)
	_, err := uc.GetPublicLink(context.Background(), uuid.New())
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_NOT_FOUND.String())
	_, err = uc.DisablePublicLink(context.Background(), uuid.New())
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_NOT_FOUND.String())
	_, err = uc.RegenerateToken(context.Background(), uuid.New())
	requireLinkReason(t, err, publiclinkv1.ErrorReason_PUBLIC_LINK_NOT_FOUND.String())
}

var _ PublicLinkRepo = (*fakeLinkRepo)(nil)

func TestUploadShareImage_ValidateAndSave(t *testing.T) {
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	uc := NewPublicLinkUsecase(newFakeLinkRepo(), nil)

	// 生成 1x1 PNG
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	url, err := uc.UploadShareImage("image/png", buf.Bytes())
	if err != nil {
		t.Fatalf("上传 PNG 失败: %v", err)
	}
	if !strings.HasPrefix(url, "/static/publiclink/share/") || !strings.HasSuffix(url, ".png") {
		t.Fatalf("分享图地址异常: %q", url)
	}
	rel := strings.TrimPrefix(url, "/static/")
	if data, err := os.ReadFile(filepath.Join(uploadDir, filepath.FromSlash(rel))); err != nil || !bytes.Equal(data, buf.Bytes()) {
		t.Fatalf("分享图落盘内容异常: err=%v", err)
	}

	// 类型不支持、伪装图片、超大文件均应拒绝
	if _, err := uc.UploadShareImage("image/gif", buf.Bytes()); err == nil {
		t.Fatal("不支持的类型应报错")
	}
	if _, err := uc.UploadShareImage("image/png", []byte("not-png")); err == nil {
		t.Fatal("非法图片内容应报错")
	}
	if _, err := uc.UploadShareImage("image/png", make([]byte, MaxShareImageSize+1)); err == nil {
		t.Fatal("超大图片应报错")
	}
}
