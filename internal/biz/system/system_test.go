package system

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	systemv1 "github.com/welcomemonth/uwum-elite/api/system/v1"
)

// ---- 测试替身 ----

type fakeSystemRepo struct {
	settings  map[string]*Content
	logs      []*AdminLog
	tickets   map[uuid.UUID]*CSTicket
	listLogsQ []*ListLogsQuery
	listTickQ []*ListCSTicketsQuery
	ticketSeq int
	// createLogErr 非空时模拟审计日志写入失败。
	createLogErr error
}

func newFakeSystemRepo() *fakeSystemRepo {
	return &fakeSystemRepo{
		settings: make(map[string]*Content),
		tickets:  make(map[uuid.UUID]*CSTicket),
	}
}

func (r *fakeSystemRepo) FindSetting(_ context.Context, key string) (*Content, error) {
	if c, ok := r.settings[key]; ok {
		cp := *c
		return &cp, nil
	}
	return nil, nil
}

func (r *fakeSystemRepo) SaveSetting(_ context.Context, key, value string, now time.Time) (*Content, error) {
	if c, ok := r.settings[key]; ok {
		c.Value = value
		c.UpdatedAt = &now
		cp := *c
		return &cp, nil
	}
	c := &Content{Key: key, Value: value, CreatedAt: &now, UpdatedAt: &now}
	r.settings[key] = c
	cp := *c
	return &cp, nil
}

func (r *fakeSystemRepo) CreateAdminLog(_ context.Context, l *AdminLog) (*AdminLog, error) {
	if r.createLogErr != nil {
		return nil, r.createLogErr
	}
	cp := *l
	if cp.ID == uuid.Nil {
		cp.ID = uuid.New()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	r.logs = append(r.logs, &cp)
	out := cp
	return &out, nil
}

func (r *fakeSystemRepo) ListAdminLogs(_ context.Context, q *ListLogsQuery) ([]*AdminLog, error) {
	cp := *q
	r.listLogsQ = append(r.listLogsQ, &cp)
	out := make([]*AdminLog, 0)
	for i := len(r.logs) - 1; i >= 0; i-- {
		l := r.logs[i]
		if q.AdminID != nil && (l.AdminID == nil || *l.AdminID != *q.AdminID) {
			continue
		}
		if q.Action != "" && l.Action != q.Action {
			continue
		}
		if q.TargetType != "" && (l.TargetType == nil || *l.TargetType != q.TargetType) {
			continue
		}
		if q.TargetID != "" && (l.TargetID == nil || *l.TargetID != q.TargetID) {
			continue
		}
		cp := *l
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeSystemRepo) FindCSTicketByID(_ context.Context, id uuid.UUID) (*CSTicket, error) {
	t, ok := r.tickets[id]
	if !ok {
		return nil, ErrCSTicketNotFound
	}
	cp := *t
	return &cp, nil
}

func (r *fakeSystemRepo) ListCSTickets(_ context.Context, q *ListCSTicketsQuery) ([]*CSTicket, error) {
	cp := *q
	r.listTickQ = append(r.listTickQ, &cp)
	out := make([]*CSTicket, 0)
	for _, t := range r.tickets {
		if q.Status != "" && t.Status != q.Status {
			continue
		}
		if q.Type != "" && t.Type != q.Type {
			continue
		}
		if q.CreatedByAdminID != nil && (t.CreatedByAdminID == nil || *t.CreatedByAdminID != *q.CreatedByAdminID) {
			continue
		}
		item := *t
		out = append(out, &item)
	}
	return out, nil
}

func (r *fakeSystemRepo) CreateCSTicket(_ context.Context, t *CSTicket) (*CSTicket, error) {
	r.ticketSeq++
	created := *t
	created.ID = uuid.New()
	created.CreatedAt = time.Now().UTC()
	created.UpdatedAt = created.CreatedAt
	r.tickets[created.ID] = &created
	out := created
	return &out, nil
}

func (r *fakeSystemRepo) UpdateCSTicket(_ context.Context, t *CSTicket) (*CSTicket, error) {
	cur, ok := r.tickets[t.ID]
	if !ok {
		return nil, ErrCSTicketNotFound
	}
	cp := *cur
	cp.Status = t.Status
	cp.Remark = t.Remark
	cp.UpdatedAt = time.Now().UTC()
	*cur = cp
	out := cp
	return &out, nil
}

func requireSystemReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

func newSystemUCs() (*ContentUsecase, *CSTicketUsecase, *AuditUsecase, *fakeSystemRepo) {
	repo := newFakeSystemRepo()
	auditUC := NewAuditUsecase(repo)
	recorder := NewAuditRecorder(auditUC, nil)
	return NewContentUsecase(repo, recorder), NewCSTicketUsecase(repo, recorder), auditUC, repo
}

func TestContent_GetUpdateAndAudit(t *testing.T) {
	content, _, _, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()

	// 未注册 key
	_, err := content.GetContent(ctx, "unknown")
	requireSystemReason(t, err, systemv1.ErrorReason_CONTENT_NOT_FOUND.String())
	// 已注册但未写入：返回空对象
	got, err := content.GetContent(ctx, " announcement ")
	if err != nil {
		t.Fatalf("读取空内容失败: %v", err)
	}
	if got.Key != "announcement" || got.Value != "{}" || got.CreatedAt != nil {
		t.Fatalf("空内容结果异常: %+v", got)
	}
	// 更新：key 未注册 / 非法 JSON / 非对象
	_, err = content.UpdateContent(ctx, "unknown", `{"a":1}`, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_CONTENT_NOT_FOUND.String())
	for _, bad := range []string{"", "not-json", "[1,2]", `"text"`, "null"} {
		_, err = content.UpdateContent(ctx, "announcement", bad, &adminID)
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CONTENT_PARAMETER.String())
	}
	// 合法更新
	value := ` {"text":"1 月 20 日抽签","online_at":"2027-01-15T00:00:00Z"} `
	updated, err := content.UpdateContent(ctx, " announcement ", value, &adminID)
	if err != nil {
		t.Fatalf("更新内容失败: %v", err)
	}
	if updated.Key != "announcement" || updated.Value != strings.TrimSpace(value) || updated.UpdatedAt == nil {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	got, err = content.GetContent(ctx, "announcement")
	if err != nil || got.Value != strings.TrimSpace(value) {
		t.Fatalf("更新后读取异常: %+v err=%v", got, err)
	}
	// 审计日志
	if len(repo.logs) != 1 {
		t.Fatalf("应写入 1 条审计日志，实际=%d", len(repo.logs))
	}
	log := repo.logs[0]
	if log.Action != "admin.content.update" || log.AdminID == nil || *log.AdminID != adminID ||
		log.TargetType == nil || *log.TargetType != "settings" || log.TargetID == nil || *log.TargetID != "announcement" ||
		log.Detail == nil {
		t.Fatalf("审计日志异常: %+v", log)
	}
}

func TestAuditLog_ValidationAndList(t *testing.T) {
	_, _, audit, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()

	invalid := []*AdminLog{
		nil,
		{Action: "  "},
		{Action: "x", Detail: strPtr("not-json")},
	}
	for _, in := range invalid {
		_, err := audit.Record(ctx, in)
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_ADMIN_LOG_PARAMETER.String())
	}
	if len(repo.logs) != 0 {
		t.Fatalf("非法日志不应写入: %d", len(repo.logs))
	}
	created, err := audit.Record(ctx, &AdminLog{
		AdminID: &adminID, Action: " admin.test ", TargetType: strPtr(" target "),
		TargetID: strPtr(" id-1 "), Detail: strPtr(` {"before":1,"after":2} `),
	})
	if err != nil {
		t.Fatalf("记录日志失败: %v", err)
	}
	if created.Action != "admin.test" || created.TargetType == nil || *created.TargetType != "target" ||
		created.TargetID == nil || *created.TargetID != "id-1" || created.Detail == nil || *created.Detail != `{"before":1,"after":2}` {
		t.Fatalf("日志归一化异常: %+v", created)
	}
	// 列表参数默认值
	if _, err := audit.ListLogs(ctx, nil); err != nil {
		t.Fatal(err)
	}
	q := repo.listLogsQ[len(repo.listLogsQ)-1]
	if q.Limit != 20 || q.Offset != 0 {
		t.Fatalf("默认分页异常: %+v", q)
	}
	if _, err := audit.ListLogs(ctx, &ListLogsQuery{Action: " admin.test ", Limit: 5, Offset: 1}); err != nil {
		t.Fatal(err)
	}
	q = repo.listLogsQ[len(repo.listLogsQ)-1]
	if q.Action != "admin.test" || q.Limit != 5 || q.Offset != 1 {
		t.Fatalf("查询参数归一化异常: %+v", q)
	}
}

func TestCSTicket_CreateUpdateAndList(t *testing.T) {
	_, tickets, _, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()
	orderID := uuid.New()

	// 创建参数校验
	longContent := strings.Repeat("字", 1001)
	invalid := []*CSTicket{
		nil,
		{Type: "bad", Phone: "13800138000", Content: "x"},
		{Type: "refund", Phone: "12345", Content: "x"},
		{Type: "refund", Phone: "13800138000", Content: "  "},
		{Type: "refund", Phone: "13800138000", Content: longContent},
	}
	for _, in := range invalid {
		_, err := tickets.CreateCSTicket(ctx, in, &adminID)
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CS_TICKET_PARAMETER.String())
	}

	created, err := tickets.CreateCSTicket(ctx, &CSTicket{
		Type: " refund ", UserName: strPtr(" 张小雨 "), Phone: " 13812345678 ",
		Content: " 孩子伤病需退赛 ", RelatedOrderID: &orderID,
	}, &adminID)
	if err != nil {
		t.Fatalf("创建工单失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Type != "refund" || created.Phone != "13812345678" ||
		created.Content != "孩子伤病需退赛" || created.UserName == nil || *created.UserName != "张小雨" ||
		created.Status != StatusPending || created.CreatedByAdminID == nil || *created.CreatedByAdminID != adminID ||
		created.RelatedOrderID == nil || *created.RelatedOrderID != orderID {
		t.Fatalf("创建结果异常: %+v", created)
	}
	// 审计：创建
	if len(repo.logs) != 1 || repo.logs[0].Action != "admin.cs_ticket.create" ||
		repo.logs[0].TargetType == nil || *repo.logs[0].TargetType != "cs_ticket" ||
		repo.logs[0].TargetID == nil || *repo.logs[0].TargetID != created.ID.String() {
		t.Fatalf("创建审计日志异常: %+v", repo.logs)
	}

	// 列表筛选与默认值
	if _, err := tickets.ListCSTickets(ctx, &ListCSTicketsQuery{Status: "unknown"}); err == nil {
		t.Fatal("非法状态筛选应报错")
	} else {
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CS_TICKET_PARAMETER.String())
	}
	if _, err := tickets.ListCSTickets(ctx, &ListCSTicketsQuery{Type: "bad"}); err == nil {
		t.Fatal("非法类型筛选应报错")
	} else {
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CS_TICKET_PARAMETER.String())
	}
	if _, err := tickets.ListCSTickets(ctx, &ListCSTicketsQuery{Status: " pending ", Type: " refund "}); err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	q := repo.listTickQ[len(repo.listTickQ)-1]
	if q.Status != StatusPending || q.Type != "refund" || q.Limit != 20 || q.Offset != 0 {
		t.Fatalf("列表查询参数异常: %+v", q)
	}

	// 状态流转：pending -> processing -> done；done 不可回退
	processing, err := tickets.UpdateCSTicket(ctx, created.ID, "processing", strPtr(" 已电话联系 "), &adminID)
	if err != nil {
		t.Fatalf("流转 processing 失败: %v", err)
	}
	if processing.Status != StatusProcessing || processing.Remark == nil || *processing.Remark != "已电话联系" {
		t.Fatalf("processing 结果异常: %+v", processing)
	}
	done, err := tickets.UpdateCSTicket(ctx, created.ID, "done", nil, &adminID)
	if err != nil {
		t.Fatalf("流转 done 失败: %v", err)
	}
	if done.Status != StatusDone || done.Remark == nil || *done.Remark != "已电话联系" {
		t.Fatalf("done 应保留原备注: %+v", done)
	}
	_, err = tickets.UpdateCSTicket(ctx, created.ID, "processing", nil, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CS_TICKET_STATUS.String())
	_, err = tickets.UpdateCSTicket(ctx, created.ID, "bogus", nil, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CS_TICKET_STATUS.String())
	_, err = tickets.UpdateCSTicket(ctx, uuid.New(), "processing", nil, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_CS_TICKET_NOT_FOUND.String())
	_, err = tickets.UpdateCSTicket(ctx, created.ID, "  ", nil, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CS_TICKET_STATUS.String())

	// 同状态允许（仅更新备注）
	same, err := tickets.UpdateCSTicket(ctx, created.ID, "done", strPtr("已退款完成"), &adminID)
	if err != nil || same.Status != StatusDone || same.Remark == nil || *same.Remark != "已退款完成" {
		t.Fatalf("同状态更新异常: %+v err=%v", same, err)
	}
	// 审计：更新日志数量累计（1 create + 3 updates）
	if len(repo.logs) != 4 {
		t.Fatalf("审计日志数量异常: %d", len(repo.logs))
	}
	if repo.logs[len(repo.logs)-1].Action != "admin.cs_ticket.update" {
		t.Fatalf("更新审计动作异常: %+v", repo.logs[len(repo.logs)-1])
	}
	// 详情
	got, err := tickets.GetCSTicket(ctx, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("工单详情异常: %+v err=%v", got, err)
	}
	_, err = tickets.GetCSTicket(ctx, uuid.New())
	requireSystemReason(t, err, systemv1.ErrorReason_CS_TICKET_NOT_FOUND.String())
}

// ---- 内容图片上传（T24） ----

func testContentImage(t *testing.T, format string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpg":
		err = jpeg.Encode(&buf, img, nil)
	default:
		t.Fatalf("未知测试图片格式 %s", format)
	}
	if err != nil {
		t.Fatalf("生成测试图片失败: %v", err)
	}
	return buf.Bytes()
}

func contentImageFileCount(t *testing.T, uploadDir string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(uploadDir, "content"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatalf("读取 content 上传目录失败: %v", err)
	}
	return len(entries)
}

func TestUploadContentImage_SuccessAndAudit(t *testing.T) {
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	content, _, _, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()

	// 预置 official_account：保留其他字段
	repo.settings[ContentKeyOfficialAccount] = &Content{
		Key:   ContentKeyOfficialAccount,
		Value: `{"title":"优舞盟公众号","image_url":"/static/content/old.png","enabled":true}`,
	}
	// 非 official_account 的已注册 key 不支持上传
	pngData := testContentImage(t, "png")
	_, err := content.UploadContentImage(ctx, "announcement", "image/png", pngData, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CONTENT_PARAMETER.String())
	// 未注册 key 返回 404
	_, err = content.UploadContentImage(ctx, "unknown", "image/png", pngData, &adminID)
	requireSystemReason(t, err, systemv1.ErrorReason_CONTENT_NOT_FOUND.String())
	// 失败请求不应写文件或改配置
	if n := contentImageFileCount(t, uploadDir); n != 0 {
		t.Fatalf("非法 key 不应落盘文件，实际=%d", n)
	}
	if got := repo.settings[ContentKeyOfficialAccount].Value; !strings.Contains(got, "old.png") {
		t.Fatalf("非法 key 不应修改配置: %s", got)
	}

	// 上传 PNG 成功
	updated, err := content.UploadContentImage(ctx, " official_account ", "image/png", pngData, &adminID)
	if err != nil {
		t.Fatalf("上传 PNG 失败: %v", err)
	}
	if updated.Key != ContentKeyOfficialAccount || updated.UpdatedAt == nil {
		t.Fatalf("返回配置异常: %+v", updated)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(updated.Value), &obj); err != nil {
		t.Fatalf("返回 value 不是合法 JSON: %v (%s)", err, updated.Value)
	}
	imageURL, _ := obj["image_url"].(string)
	if !strings.HasPrefix(imageURL, "/static/content/") || !strings.HasSuffix(imageURL, ".png") {
		t.Fatalf("image_url 异常: %q", imageURL)
	}
	if obj["title"] != "优舞盟公众号" || obj["enabled"] != true {
		t.Fatalf("应保留原有字段: %+v", obj)
	}
	fileName := strings.TrimPrefix(imageURL, "/static/content/")
	if fileName == "old.png" || strings.Contains(fileName, "..") || strings.Contains(fileName, "/") {
		t.Fatalf("落盘文件名为随机名: %q", fileName)
	}
	saved, err := os.ReadFile(filepath.Join(uploadDir, "content", fileName))
	if err != nil || !bytes.Equal(saved, pngData) {
		t.Fatalf("落盘文件内容异常: err=%v len=%d", err, len(saved))
	}
	// 审计日志
	if len(repo.logs) != 1 {
		t.Fatalf("应写入 1 条审计日志，实际=%d", len(repo.logs))
	}
	log := repo.logs[0]
	if log.Action != ActionContentUploadImage || log.AdminID == nil || *log.AdminID != adminID ||
		log.TargetType == nil || *log.TargetType != "settings" ||
		log.TargetID == nil || *log.TargetID != ContentKeyOfficialAccount || log.Detail == nil {
		t.Fatalf("审计日志异常: %+v", log)
	}
	var detail map[string]string
	if err := json.Unmarshal([]byte(*log.Detail), &detail); err != nil {
		t.Fatalf("审计 detail 不是合法 JSON: %v (%s)", err, *log.Detail)
	}
	if detail["old_image_url"] != "/static/content/old.png" || detail["new_image_url"] != imageURL ||
		detail["file_name"] != fileName {
		t.Fatalf("审计 detail 字段异常: %+v", detail)
	}

	// 上传 JPEG：扩展名按内容判定，审计记录上一次 image_url
	jpgData := testContentImage(t, "jpg")
	updated2, err := content.UploadContentImage(ctx, ContentKeyOfficialAccount, "image/jpeg", jpgData, &adminID)
	if err != nil {
		t.Fatalf("上传 JPEG 失败: %v", err)
	}
	var obj2 map[string]any
	if err := json.Unmarshal([]byte(updated2.Value), &obj2); err != nil {
		t.Fatalf("返回 value 不是合法 JSON: %v", err)
	}
	imageURL2, _ := obj2["image_url"].(string)
	if !strings.HasPrefix(imageURL2, "/static/content/") || !strings.HasSuffix(imageURL2, ".jpg") || imageURL2 == imageURL {
		t.Fatalf("JPEG image_url 异常: %q", imageURL2)
	}
	if obj2["title"] != "优舞盟公众号" || obj2["enabled"] != true {
		t.Fatalf("第二次上传应保留原有字段: %+v", obj2)
	}
	fileName2 := strings.TrimPrefix(imageURL2, "/static/content/")
	if _, err := os.Stat(filepath.Join(uploadDir, "content", fileName2)); err != nil {
		t.Fatalf("JPEG 未落盘: %v", err)
	}
	if len(repo.logs) != 2 {
		t.Fatalf("应写入 2 条审计日志，实际=%d", len(repo.logs))
	}
	var detail2 map[string]string
	if err := json.Unmarshal([]byte(*repo.logs[1].Detail), &detail2); err != nil {
		t.Fatalf("第二次审计 detail 非法: %v", err)
	}
	if detail2["old_image_url"] != imageURL || detail2["new_image_url"] != imageURL2 {
		t.Fatalf("第二次审计新旧 URL 异常: %+v", detail2)
	}

	// 种子行缺失时创建仅含 image_url 的对象
	delete(repo.settings, ContentKeyOfficialAccount)
	created, err := content.UploadContentImage(ctx, ContentKeyOfficialAccount, "image/png", pngData, &adminID)
	if err != nil {
		t.Fatalf("配置缺失时上传失败: %v", err)
	}
	var obj3 map[string]any
	if err := json.Unmarshal([]byte(created.Value), &obj3); err != nil {
		t.Fatalf("缺失配置上传 value 非法: %v", err)
	}
	if len(obj3) != 1 || !strings.HasPrefix(obj3["image_url"].(string), "/static/content/") {
		t.Fatalf("缺失配置应只生成 image_url: %+v", obj3)
	}
}

func TestUploadContentImage_Validation(t *testing.T) {
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	content, _, _, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()
	repo.settings[ContentKeyOfficialAccount] = &Content{Key: ContentKeyOfficialAccount, Value: `{"image_url":"/static/content/keep.png"}`}
	pngData := testContentImage(t, "png")
	jpgData := testContentImage(t, "jpg")
	bigData := make([]byte, MaxContentImageSize+1)
	copy(bigData, pngData)

	cases := []struct {
		name        string
		contentType string
		data        []byte
	}{
		{"空文件", "image/png", nil},
		{"超过 2MB", "image/png", bigData},
		{"缺少 Content-Type", "", pngData},
		{"非图片 Content-Type", "text/plain", pngData},
		{"Content-Type 与魔数不一致", "image/jpeg", pngData},
		{"JPEG 声明为 PNG", "image/png", jpgData},
		{"伪造 PNG 魔数", "image/png", []byte("\x89PNG\r\n\x1a\nnot-a-real-png")},
		{"伪造 JPEG 魔数", "image/jpeg", []byte("\xff\xd8\xffnot-a-real-jpeg")},
		{"GIF 不支持", "image/gif", []byte("GIF89a")},
		{"带参数 Content-Type 且类型不支持", "image/gif; charset=utf-8", pngData},
	}
	for _, tc := range cases {
		_, err := content.UploadContentImage(ctx, ContentKeyOfficialAccount, tc.contentType, tc.data, &adminID)
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CONTENT_PARAMETER.String())
	}
	if n := contentImageFileCount(t, uploadDir); n != 0 {
		t.Fatalf("校验失败不应落盘文件，实际=%d", n)
	}
	if got := repo.settings[ContentKeyOfficialAccount].Value; !strings.Contains(got, "keep.png") {
		t.Fatalf("校验失败不应修改配置: %s", got)
	}

	// 带参数的合法 Content-Type 应允许
	if _, err := content.UploadContentImage(ctx, ContentKeyOfficialAccount, "image/png; charset=binary", pngData, &adminID); err != nil {
		t.Fatalf("带参数 image/png 应允许: %v", err)
	}
}

func TestUploadContentImage_ExistingInvalidJSON(t *testing.T) {
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	content, _, _, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()
	pngData := testContentImage(t, "png")

	// 现有 value 不是合法 JSON 或不是 JSON 对象时拒绝上传，避免覆盖损坏数据
	for _, invalid := range []string{"not-json", `[1,2]`, `"text"`, "null", "  "} {
		repo.settings[ContentKeyOfficialAccount] = &Content{Key: ContentKeyOfficialAccount, Value: invalid}
		_, err := content.UploadContentImage(ctx, ContentKeyOfficialAccount, "image/png", pngData, &adminID)
		requireSystemReason(t, err, systemv1.ErrorReason_INVALID_CONTENT_PARAMETER.String())
		if got := repo.settings[ContentKeyOfficialAccount].Value; got != invalid {
			t.Fatalf("非法 JSON 配置不应被修改: %q -> %q", invalid, got)
		}
	}
	if n := contentImageFileCount(t, uploadDir); n != 0 {
		t.Fatalf("非法 JSON 配置不应落盘文件，实际=%d", n)
	}
	if len(repo.logs) != 0 {
		t.Fatalf("失败上传不应写审计日志，实际=%d", len(repo.logs))
	}
}

func TestUploadContentImage_AuditFailureDoesNotFail(t *testing.T) {
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	content, _, _, repo := newSystemUCs()
	ctx := context.Background()
	adminID := uuid.New()
	repo.settings[ContentKeyOfficialAccount] = &Content{Key: ContentKeyOfficialAccount, Value: `{"title":"公众号"}`}
	repo.createLogErr = fmt.Errorf("audit database down")

	pngData := testContentImage(t, "png")
	updated, err := content.UploadContentImage(ctx, ContentKeyOfficialAccount, "image/png", pngData, &adminID)
	if err != nil {
		t.Fatalf("审计失败不应影响主流程: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(updated.Value), &obj); err != nil {
		t.Fatalf("返回 value 非法: %v", err)
	}
	imageURL, _ := obj["image_url"].(string)
	if !strings.HasPrefix(imageURL, "/static/content/") || obj["title"] != "公众号" {
		t.Fatalf("返回配置异常: %+v", obj)
	}
	fileName := strings.TrimPrefix(imageURL, "/static/content/")
	if _, err := os.Stat(filepath.Join(uploadDir, "content", fileName)); err != nil {
		t.Fatalf("文件应已落盘: %v", err)
	}
	if got, _ := repo.FindSetting(ctx, ContentKeyOfficialAccount); got == nil || !strings.Contains(got.Value, imageURL) {
		t.Fatalf("配置应已更新: %+v", got)
	}
}
