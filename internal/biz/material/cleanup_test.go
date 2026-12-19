package material

import (
	"context"
	stderrors "errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

type fakeCleanupRepo struct {
	events    []*eventbiz.Event
	marked    map[uuid.UUID]bool
	counts    map[uuid.UUID]int
	listErr   error
	markErr   error
	markCalls int
}

func newFakeCleanupRepo(events ...*eventbiz.Event) *fakeCleanupRepo {
	return &fakeCleanupRepo{events: events, marked: map[uuid.UUID]bool{}, counts: map[uuid.UUID]int{}}
}

func (r *fakeCleanupRepo) ListDueMaterialCleanupEvents(_ context.Context, _ time.Time, _ int) ([]*eventbiz.Event, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	out := make([]*eventbiz.Event, 0)
	for _, e := range r.events {
		if !r.marked[e.ID] {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *fakeCleanupRepo) MarkMaterialsCleaned(_ context.Context, eventID uuid.UUID, _ time.Time) (int, bool, error) {
	r.markCalls++
	if r.markErr != nil {
		return 0, false, r.markErr
	}
	if r.marked[eventID] {
		return 0, false, nil
	}
	r.marked[eventID] = true
	return r.counts[eventID], true, nil
}

type cleanupAuditRecorder struct {
	entries []audit.Entry
}

func (r *cleanupAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

func writeCleanupFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMaterialCleanupUsecase_RunAndIdempotent(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	eventID := uuid.New()
	otherEvent := uuid.New()
	repo := newFakeCleanupRepo(&eventbiz.Event{ID: eventID, Name: "2027 国舞菁英"})
	repo.counts[eventID] = 2
	recorder := &cleanupAuditRecorder{}
	uc := NewMaterialCleanupUsecase(repo, recorder)
	uc.uploadDir = t.TempDir()

	// 赛事媒体目录（当前 materials/{event_id} 与兼容 {event_id}）与头像目录
	actualDir := filepath.Join(uc.uploadDir, "materials", eventID.String())
	legacyDir := filepath.Join(uc.uploadDir, eventID.String())
	avatarFile := filepath.Join(uc.uploadDir, "avatars", "pno", "avatar.jpg")
	otherFile := filepath.Join(uc.uploadDir, "materials", otherEvent.String(), "p", "photo.png")
	writeCleanupFile(t, filepath.Join(actualDir, "pno", "photo.png"))
	writeCleanupFile(t, filepath.Join(legacyDir, "legacy.jpg"))
	writeCleanupFile(t, avatarFile)
	writeCleanupFile(t, otherFile)

	res, err := uc.RunMaterialCleanup(ctx, now, 72*time.Hour, 100)
	if err != nil {
		t.Fatalf("清理执行失败: %v", err)
	}
	if res.Checked != 1 || res.Cleaned != 1 || res.Materials != 2 || res.Failed != 0 {
		t.Fatalf("清理统计异常: %+v", res)
	}
	if _, err := os.Stat(actualDir); !os.IsNotExist(err) {
		t.Fatalf("materials/{event_id} 应已删除: %v", err)
	}
	if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
		t.Fatalf("{event_id} 兼容目录应已删除: %v", err)
	}
	if _, err := os.Stat(avatarFile); err != nil {
		t.Fatalf("头像文件应保留: %v", err)
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("其他赛事媒体应保留: %v", err)
	}
	if len(recorder.entries) != 1 {
		t.Fatalf("应写入 1 条审计: %+v", recorder.entries)
	}
	e := recorder.entries[0]
	if e.Action != audit.ActionEventMaterialsCleaned || e.AdminID != nil || e.TargetType != "event" || e.TargetID != eventID.String() {
		t.Fatalf("审计条目异常: %+v", e)
	}
	change := e.Detail.(map[string]any)
	after := change["after"].(map[string]any)
	if after["event_name"] != "2027 国舞菁英" || after["cleaned_materials"] != 2 || after["event_id"] != eventID.String() {
		t.Fatalf("审计 detail 异常: %+v", after)
	}

	// 幂等：再次执行无到期赛事，不重复审计/标记
	res2, err := uc.RunMaterialCleanup(ctx, now.Add(time.Minute), 72*time.Hour, 100)
	if err != nil || res2.Checked != 0 || res2.Cleaned != 0 || len(recorder.entries) != 1 {
		t.Fatalf("重复执行应幂等: res=%+v err=%v audit=%d", res2, err, len(recorder.entries))
	}
}

func TestMaterialCleanupUsecase_MarkFailureRetriesAndContinues(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	e1, e2 := uuid.New(), uuid.New()
	repo := newFakeCleanupRepo(
		&eventbiz.Event{ID: e1, Name: "失败赛事"},
		&eventbiz.Event{ID: e2, Name: "正常赛事"},
	)
	repo.counts[e1] = 1
	repo.counts[e2] = 1
	recorder := &cleanupAuditRecorder{}
	uc := NewMaterialCleanupUsecase(repo, recorder)
	uc.uploadDir = t.TempDir()
	writeCleanupFile(t, filepath.Join(uc.uploadDir, "materials", e1.String(), "p", "a.png"))
	writeCleanupFile(t, filepath.Join(uc.uploadDir, "materials", e2.String(), "p", "b.png"))
	repo.markErr = stderrors.New("db lock")

	// Mark 全部失败：文件已删但标记失败，下一轮可重试
	res, err := uc.RunMaterialCleanup(ctx, now, 72*time.Hour, 100)
	if err != nil || res.Checked != 2 || res.Failed != 2 || res.Cleaned != 0 || len(recorder.entries) != 0 {
		t.Fatalf("落库失败结果异常: res=%+v err=%v audit=%d", res, err, len(recorder.entries))
	}
	if _, err := os.Stat(filepath.Join(uc.uploadDir, "materials", e1.String())); !os.IsNotExist(err) {
		t.Fatalf("文件应已删除: %v", err)
	}
	// 恢复后重试成功（文件已不存在仍幂等）
	repo.markErr = nil
	res2, err := uc.RunMaterialCleanup(ctx, now.Add(time.Minute), 72*time.Hour, 100)
	if err != nil || res2.Checked != 2 || res2.Cleaned != 2 || res2.Failed != 0 || len(recorder.entries) != 2 {
		t.Fatalf("恢复后重试异常: res=%+v err=%v audit=%d", res2, err, len(recorder.entries))
	}
	// 列表查询失败返回错误
	repo3 := newFakeCleanupRepo()
	repo3.listErr = stderrors.New("list failed")
	uc3 := NewMaterialCleanupUsecase(repo3, nil)
	uc3.uploadDir = t.TempDir()
	if _, err := uc3.RunMaterialCleanup(ctx, now, 72*time.Hour, 100); err == nil || !strings.Contains(err.Error(), "list failed") {
		t.Fatalf("列表失败应返回错误: %v", err)
	}
}
