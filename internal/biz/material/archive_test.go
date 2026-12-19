package material

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

type fakeArchiveRepo struct {
	records      []*ArchiveRecord
	lastEventID  uuid.UUID
	lastCanceled bool
	listCalls    int
}

func (r *fakeArchiveRepo) ListArchiveRecords(_ context.Context, eventID uuid.UUID, includeCanceled bool) ([]*ArchiveRecord, error) {
	r.listCalls++
	r.lastEventID = eventID
	r.lastCanceled = includeCanceled
	return r.records, nil
}

func TestMaterialArchive_UsesDirectoryNamingAndFiltering(t *testing.T) {
	eventID := uuid.New()
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {ID: eventID, Name: "2027 上海/甲级赛"},
	}}
	program := "春闺梦"
	records := []*ArchiveRecord{
		{PlayerID: uuid.New(), PlayerName: "张小雨", PlayerNo: "a8K2mP9x", Kind: KindPhoto, Path: "materials/e/p1/photo.jpg", MimeType: "image/jpeg", ProgramName: &program},
		{PlayerID: uuid.New(), PlayerName: "张小雨", PlayerNo: "a8K2mP9x", Kind: KindAudio, Path: "materials/e/p1/audio.mp3", MimeType: "audio/mpeg", ProgramName: &program},
		{PlayerID: uuid.New(), PlayerName: "李/小舞", PlayerNo: "b7J3nQ2y", Kind: KindPhoto, Path: "materials/e/p2/photo.png", MimeType: "image/png"},
		{PlayerID: uuid.New(), PlayerName: "李/小舞", PlayerNo: "b7J3nQ2y", Kind: KindAudio, Path: "materials/e/p2/audio.mp3", MimeType: "audio/mpeg"},
	}
	repo := &fakeArchiveRepo{records: records}
	uc := NewMaterialArchiveUsecase(repo, events)

	plan, err := uc.BuildArchive(context.Background(), &ArchiveQuery{EventID: eventID, IncludeCanceled: true})
	if err != nil {
		t.Fatalf("生成归档计划失败: %v", err)
	}
	if repo.lastEventID != eventID || !repo.lastCanceled {
		t.Fatalf("应传递赛事与 include_canceled: event=%v canceled=%v", repo.lastEventID, repo.lastCanceled)
	}
	if plan.FileCount != 4 || plan.PlayerCount != 2 || len(plan.Entries) != 4 {
		t.Fatalf("归档统计异常: files=%d players=%d entries=%d", plan.FileCount, plan.PlayerCount, len(plan.Entries))
	}
	root := plan.RootDir
	if !strings.HasPrefix(root, "2027 上海甲级赛_") || !strings.HasSuffix(root, eventID.String()) {
		t.Fatalf("根目录应为 赛事名_eventID 且清理非法字符: %q", root)
	}
	want := map[string]string{
		root + "/张小雨_a8K2mP9x/证件照.jpg":  "materials/e/p1/photo.jpg",
		root + "/张小雨_a8K2mP9x/春闺梦.mp3":  "materials/e/p1/audio.mp3",
		root + "/李小舞_b7J3nQ2y/证件照.png":  "materials/e/p2/photo.png",
		root + "/李小舞_b7J3nQ2y/舞蹈音频.mp3": "materials/e/p2/audio.mp3",
	}
	for _, e := range plan.Entries {
		wantPath, ok := want[e.ZipPath]
		if !ok {
			t.Fatalf("zip 路径不符合预期: %q", e.ZipPath)
		}
		if e.RelativePath != wantPath {
			t.Fatalf("源文件路径异常: %q => %q", e.ZipPath, e.RelativePath)
		}
	}

	// 按 player_nos 过滤：只导出指定选手
	filtered, err := uc.BuildArchive(context.Background(), &ArchiveQuery{EventID: eventID, PlayerNos: []string{"b7J3nQ2y"}})
	if err != nil {
		t.Fatal(err)
	}
	if filtered.FileCount != 2 || filtered.PlayerCount != 1 {
		t.Fatalf("按选手过滤后数量异常: files=%d players=%d", filtered.FileCount, filtered.PlayerCount)
	}
	for _, e := range filtered.Entries {
		if !strings.Contains(e.ZipPath, "李小舞_b7J3nQ2y/") {
			t.Fatalf("过滤后不应包含其他选手: %q", e.ZipPath)
		}
	}

	// 无资料返回空计划（服务层据此输出合法空 zip）
	empty := NewMaterialArchiveUsecase(&fakeArchiveRepo{}, events)
	emptyPlan, err := empty.BuildArchive(context.Background(), &ArchiveQuery{EventID: eventID})
	if err != nil {
		t.Fatalf("空资料不应报错: %v", err)
	}
	if len(emptyPlan.Entries) != 0 || emptyPlan.FileCount != 0 || emptyPlan.PlayerCount != 0 {
		t.Fatalf("空资料计划应为空: %+v", emptyPlan)
	}

	// 赛事不存在
	if _, err := uc.BuildArchive(context.Background(), &ArchiveQuery{EventID: uuid.New()}); err != eventbiz.ErrEventNotFound {
		t.Fatalf("赛事不存在应返回 ErrEventNotFound，实际=%v", err)
	}
}

func TestMaterialArchive_DeduplicatesFileNames(t *testing.T) {
	eventID := uuid.New()
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {ID: eventID, Name: "赛事"},
	}}
	program := "同一剧目"
	records := []*ArchiveRecord{
		{PlayerID: uuid.New(), PlayerName: "张小雨", PlayerNo: "no00001", Kind: KindPhoto, Path: "materials/a/1.jpg", MimeType: "image/jpeg"},
		{PlayerID: uuid.New(), PlayerName: "张小雨", PlayerNo: "no00001", Kind: KindPhoto, Path: "materials/a/2.jpg", MimeType: "image/jpeg"},
		{PlayerID: uuid.New(), PlayerName: "张小雨", PlayerNo: "no00001", Kind: KindAudio, Path: "materials/a/1.mp3", MimeType: "audio/mpeg", ProgramName: &program},
		{PlayerID: uuid.New(), PlayerName: "张小雨", PlayerNo: "no00001", Kind: KindAudio, Path: "materials/a/2.mp3", MimeType: "audio/mpeg", ProgramName: &program},
	}
	uc := NewMaterialArchiveUsecase(&fakeArchiveRepo{records: records}, events)
	plan, err := uc.BuildArchive(context.Background(), &ArchiveQuery{EventID: eventID})
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, e := range plan.Entries {
		if seen[e.ZipPath] {
			t.Fatalf("zip 条目路径重复: %q", e.ZipPath)
		}
		seen[e.ZipPath] = true
	}
	if len(seen) != 4 {
		t.Fatalf("应有 4 个唯一条目，实际=%d: %+v", len(seen), plan.Entries)
	}
	foundSuffix := false
	for p := range seen {
		if strings.HasSuffix(p, "_2.jpg") || strings.HasSuffix(p, "_2.mp3") {
			foundSuffix = true
		}
	}
	if !foundSuffix {
		t.Fatalf("重名文件应自动追加序号: %v", seen)
	}
}
