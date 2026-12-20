package logging

import (
	"context"
	"log/slog"
	"sync"

	kratoslog "github.com/go-kratos/kratos/v3/log"
)

type requestIDKey struct{}

// WithRequestID 将请求 ID 写入 context，并作为结构化字段注入该请求内的所有日志。
func WithRequestID(ctx context.Context, id string) context.Context {
	ctx = context.WithValue(ctx, requestIDKey{}, id)
	return kratoslog.ContextWithAttrs(ctx, slog.String("request_id", id))
}

// RequestID 读取 context 中的请求 ID，不存在时返回空串。
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// actorState 保存一次请求内注入的身份字段（由鉴权中间件写入、访问日志读取）。
type actorState struct {
	mu    sync.Mutex
	attrs []slog.Attr
	index map[string]int
}

type actorStateKey struct{}

func withActorState(ctx context.Context, state *actorState) context.Context {
	return context.WithValue(ctx, actorStateKey{}, state)
}

// SetActor 在访问日志中记录当前请求的认证身份字段（admin_id / user_id / institution_id 等）。
// 同名字段后写入覆盖先写入；不在 AccessFilter 内的请求调用为空操作。
func SetActor(ctx context.Context, attrs ...slog.Attr) {
	if ctx == nil || len(attrs) == 0 {
		return
	}
	state, _ := ctx.Value(actorStateKey{}).(*actorState)
	if state == nil {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.index == nil {
		state.index = make(map[string]int, len(attrs))
	}
	for _, attr := range attrs {
		if existing, ok := state.index[attr.Key]; ok {
			state.attrs[existing] = attr
			continue
		}
		state.index[attr.Key] = len(state.attrs)
		state.attrs = append(state.attrs, attr)
	}
}

func (s *actorState) snapshot() []slog.Attr {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]slog.Attr(nil), s.attrs...)
}
