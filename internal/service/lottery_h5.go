package service

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/transport"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	lotteryv1 "github.com/welcomemonth/uwum-elite/api/lottery/v1"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// h5RequestHeader 从 Kratos 服务上下文取原始请求头，用于校验 UA 与 Cookie。
func h5RequestHeader(ctx context.Context, key string) string {
	tr, ok := transport.FromServerContext(ctx)
	if !ok {
		return ""
	}
	return tr.RequestHeader().Get(key)
}

func isWechatUA(ua string) bool {
	return strings.Contains(strings.ToLower(ua), "micromessenger")
}

// h5RequireWechatUA 判断是否需要强制微信内置浏览器访问。
// open 调试模式跳过 UA 限制，便于本地浏览器联调；生产（wechat 模式）保持强制。
func (s *LotterySessionService) h5RequireWechatUA() bool {
	return s.h5 != nil && !s.h5.H5OpenAuth()
}

// checkH5WechatUA 非微信内置浏览器统一返回 404，不暴露抽签 H5 接口存在性。
func (s *LotterySessionService) checkH5WechatUA(ctx context.Context) error {
	if s.h5RequireWechatUA() && !isWechatUA(h5RequestHeader(ctx, "User-Agent")) {
		return lotbiz.ErrLotterySessionNotFound
	}
	return nil
}

func cookieValueFromHeader(raw, name string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	req := &http.Request{Header: http.Header{"Cookie": []string{raw}}}
	cookie, err := req.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// h5Authorize 校验抽签 H5 cookie 授权；open 调试模式直接通过（payload 为空）。
func (s *LotterySessionService) h5Authorize(ctx context.Context, token string) (*lotbiz.H5AuthPayload, bool) {
	if s.h5 == nil {
		return nil, false
	}
	if s.h5.H5OpenAuth() {
		return nil, true
	}
	raw := cookieValueFromHeader(h5RequestHeader(ctx, "Cookie"), lotbiz.H5AuthCookieName)
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	payload, ok := s.h5.ParseAuthCookie(token, raw, time.Now().UTC())
	if !ok {
		return nil, false
	}
	return payload, true
}

func requireH5Auth(uc *lotbiz.LotteryH5Usecase, authorized bool) error {
	if uc == nil || !authorized {
		return lotbiz.ErrLotteryH5Unauthorized
	}
	return nil
}

func convertH5LotteryEntry(e *lotbiz.H5Entry) *lotteryv1.H5LotteryEntry {
	if e == nil {
		return nil
	}
	out := &lotteryv1.H5LotteryEntry{
		Name:       e.Name,
		Genre:      e.Genre,
		GenreLabel: e.GenreLabel,
		AgeGroup:   e.AgeGroup,
		DrawnAt:    conv.TimestampOrNil(e.DrawnAt),
		AutoDrawn:  e.AutoDrawn,
		Drawn:      e.Drawn,
	}
	if e.Slot != nil {
		out.Slot = &lotteryv1.H5LotterySlot{Letter: e.Slot.Letter, No: int32(e.Slot.No)}
	}
	return out
}

func convertH5LotteryEntries(entries []*lotbiz.H5Entry) []*lotteryv1.H5LotteryEntry {
	out := make([]*lotteryv1.H5LotteryEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, convertH5LotteryEntry(e))
	}
	return out
}

// GetH5LotteryMeta 返回抽签 H5 元信息（免登录 + 仅微信 UA）。
func (s *LotterySessionService) GetH5LotteryMeta(ctx context.Context, req *lotteryv1.H5LotteryMetaRequest) (*lotteryv1.H5LotteryMetaResponse, error) {
	if err := s.checkH5WechatUA(ctx); err != nil {
		return nil, err
	}
	if s.h5 == nil {
		return nil, lotbiz.ErrLotterySessionNotFound
	}
	_, authorized := s.h5Authorize(ctx, req.GetToken())
	meta, err := s.h5.GetH5Meta(ctx, req.GetToken(), authorized)
	if err != nil {
		return nil, err
	}
	out := &lotteryv1.H5LotteryMetaResponse{
		EventName:        meta.EventName,
		StartAt:          conv.TimestampOrNil(meta.StartAt),
		EndAt:            conv.TimestampOrNil(meta.EndAt),
		ServerTime:       timestamppb.New(meta.ServerTime),
		Status:           meta.Status,
		Disabled:         meta.Disabled,
		CompetitionTime:  meta.CompetitionTime,
		CompetitionVenue: meta.CompetitionVenue,
		Authorized:       meta.Authorized,
		Genres:           make([]*lotteryv1.H5LotteryGenre, 0, len(meta.Genres)),
	}
	for _, g := range meta.Genres {
		out.Genres = append(out.Genres, &lotteryv1.H5LotteryGenre{Key: g.Key, Label: g.Label})
	}
	return out, nil
}

// LookupH5Lottery 按证件号（可选姓名）查询全部记录。
func (s *LotterySessionService) LookupH5Lottery(ctx context.Context, req *lotteryv1.H5LotteryLookupRequest) (*lotteryv1.H5LotteryEntrySet, error) {
	if err := s.checkH5WechatUA(ctx); err != nil {
		return nil, err
	}
	if s.h5 == nil {
		return nil, lotbiz.ErrLotterySessionNotFound
	}
	if _, ok := s.h5Authorize(ctx, req.GetToken()); !ok {
		return nil, lotbiz.ErrLotteryH5Unauthorized
	}
	entries, err := s.h5.H5Lookup(ctx, req.GetToken(), req.GetIdCard(), req.GetName())
	if err != nil {
		return nil, err
	}
	return &lotteryv1.H5LotteryEntrySet{Entries: convertH5LotteryEntries(entries)}, nil
}

// QueryH5Lottery 仅按证件号查询抽签结果。
func (s *LotterySessionService) QueryH5Lottery(ctx context.Context, req *lotteryv1.H5LotteryQueryRequest) (*lotteryv1.H5LotteryEntrySet, error) {
	if err := s.checkH5WechatUA(ctx); err != nil {
		return nil, err
	}
	if s.h5 == nil {
		return nil, lotbiz.ErrLotterySessionNotFound
	}
	if _, ok := s.h5Authorize(ctx, req.GetToken()); !ok {
		return nil, lotbiz.ErrLotteryH5Unauthorized
	}
	entries, err := s.h5.H5Query(ctx, req.GetToken(), req.GetIdCard())
	if err != nil {
		return nil, err
	}
	return &lotteryv1.H5LotteryEntrySet{Entries: convertH5LotteryEntries(entries)}, nil
}

// DrawH5Lottery 执行抽签（自动判断直接抽签 / 选择舞种 / 已抽幂等）。
func (s *LotterySessionService) DrawH5Lottery(ctx context.Context, req *lotteryv1.H5LotteryDrawRequest) (*lotteryv1.H5LotteryDrawResponse, error) {
	if err := s.checkH5WechatUA(ctx); err != nil {
		return nil, err
	}
	if s.h5 == nil {
		return nil, lotbiz.ErrLotterySessionNotFound
	}
	payload, ok := s.h5Authorize(ctx, req.GetToken())
	if !ok {
		return nil, lotbiz.ErrLotteryH5Unauthorized
	}
	res, err := s.h5.H5Draw(ctx, req.GetToken(), req.GetName(), req.GetIdCard(), req.GetGenre(), payload)
	if err != nil {
		return nil, err
	}
	out := &lotteryv1.H5LotteryDrawResponse{
		Status:  res.Status,
		Entries: convertH5LotteryEntries(res.Entries),
		Choices: make([]*lotteryv1.H5LotteryChoice, 0, len(res.Choices)),
	}
	for _, c := range res.Choices {
		out.Choices = append(out.Choices, &lotteryv1.H5LotteryChoice{Key: c.Key, Label: c.Label})
	}
	return out, nil
}

func isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func clearH5StateCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: lotbiz.H5StateCookieName, Value: "", Path: "/h5/lottery/" + token,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
}

// H5AuthStartHTTP 处理 GET /h5/lottery/{token}/auth/start：生成一次性 state 并 302 跳转微信授权。
func (s *LotterySessionService) H5AuthStartHTTP(ctx httpk.Context) error {
	r := ctx.Request()
	w := ctx.Response()
	if s.h5 == nil || (s.h5RequireWechatUA() && !isWechatUA(r.UserAgent())) {
		return lotbiz.ErrLotterySessionNotFound
	}
	token := strings.TrimSpace(ctx.Vars().Get("token"))
	start, err := s.h5.H5AuthStart(r.Context(), token)
	if err != nil {
		return err
	}
	if start.Immediate {
		http.Redirect(w, r, start.RedirectURL, http.StatusFound)
		return nil
	}
	secure := isHTTPSRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name: lotbiz.H5StateCookieName, Value: start.State, Path: "/h5/lottery/" + token,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: 600,
	})
	w.Header().Set("Location", start.RedirectURL)
	w.WriteHeader(http.StatusFound)
	return nil
}

// H5AuthCallbackHTTP 处理 GET /h5/lottery/{token}/auth/callback：
// 校验 state 与双提交 Cookie → 换取公众号资料与统一用户身份 → 签发 7 天 HttpOnly de_lottery_auth Cookie → 302 回 H5 页面。
func (s *LotterySessionService) H5AuthCallbackHTTP(ctx httpk.Context) error {
	r := ctx.Request()
	w := ctx.Response()
	if s.h5 == nil || (s.h5RequireWechatUA() && !isWechatUA(r.UserAgent())) {
		return lotbiz.ErrLotterySessionNotFound
	}
	reqCtx := r.Context()
	token := strings.TrimSpace(ctx.Vars().Get("token"))
	if _, err := s.h5.GetH5Meta(reqCtx, token, false); err != nil {
		return err
	}
	secure := isHTTPSRequest(r)
	redirectError := func(cause error) error {
		slog.WarnContext(reqCtx, "抽签 H5 公众号授权失败",
			slog.String("event", "lottery.auth_failed"),
			slog.String("error", cause.Error()),
		)
		clearH5StateCookie(w, token, secure)
		w.Header().Set("Location", s.h5.H5AuthErrorURL(token))
		w.WriteHeader(http.StatusFound)
		return nil
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	stateCookie, err := r.Cookie(lotbiz.H5StateCookieName)
	if state == "" || code == "" || err != nil || stateCookie.Value != state {
		return redirectError(errors.BadRequest("LOTTERY_H5_AUTH_FAILED", "授权 state 或 code 校验失败"))
	}
	payload, err := s.h5.H5AuthCallback(reqCtx, token, code, state)
	if err != nil {
		if errors.Is(err, lotbiz.ErrLotterySessionNotFound) || errors.Is(err, lotbiz.ErrLotteryH5LinkDisabled) {
			return err
		}
		return redirectError(err)
	}
	value, err := s.h5.IssueAuthCookie(token, payload, time.Now().UTC())
	if err != nil {
		return redirectError(err)
	}
	http.SetCookie(w, &http.Cookie{
		Name: lotbiz.H5AuthCookieName, Value: value, Path: "/",
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
		MaxAge: int(lotbiz.H5AuthCookieTTL / time.Second),
	})
	clearH5StateCookie(w, token, secure)
	w.Header().Set("Location", s.h5.H5PageURL(token))
	w.WriteHeader(http.StatusFound)
	return nil
}
