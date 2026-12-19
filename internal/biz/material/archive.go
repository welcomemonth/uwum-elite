package material

import (
	"context"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

// ArchiveRecord 是赛事媒体归档仓储返回的只读记录（仅 active 报名与 active 资料）。
type ArchiveRecord struct {
	RegistrationID uuid.UUID
	PlayerID       uuid.UUID
	PlayerName     string
	PlayerNo       string
	Kind           string
	ProgramName    *string
	Path           string
	MimeType       string
}

// MaterialArchiveRepo 是赛事媒体归档的只读聚合查询接口，由 data 层实现。
type MaterialArchiveRepo interface {
	ListArchiveRecords(context.Context, uuid.UUID, bool) ([]*ArchiveRecord, error)
}

// ArchiveQuery 是赛事媒体归档查询条件。
type ArchiveQuery struct {
	EventID         uuid.UUID
	PlayerNos       []string
	IncludeCanceled bool
}

// ArchiveEntry 是归档 zip 中的单个文件条目。
type ArchiveEntry struct {
	// ZipPath 是 zip 内路径：{赛事名}_{event_id}/{选手姓名}_{player_no}/{文件名}
	ZipPath string
	// RelativePath 是相对于上传根目录的原始文件路径，供服务层安全打开。
	RelativePath string
}

// ArchivePlan 是媒体归档打包计划（按目录结构与命名规则生成）。
type ArchivePlan struct {
	EventID     uuid.UUID
	EventName   string
	RootDir     string
	Entries     []*ArchiveEntry
	PlayerCount int
	FileCount   int
}

// MaterialArchiveUsecase 负责赛事媒体归档的过滤、目录结构与文件命名规则。
type MaterialArchiveUsecase struct {
	repo   MaterialArchiveRepo
	events eventbiz.EventRepo
}

// NewMaterialArchiveUsecase 创建赛事媒体归档用例。
func NewMaterialArchiveUsecase(repo MaterialArchiveRepo, events eventbiz.EventRepo) *MaterialArchiveUsecase {
	return &MaterialArchiveUsecase{repo: repo, events: events}
}

// sanitizeArchiveName 清理用于 zip 路径/文件名的文本：去除路径分隔符、控制字符与非法字符。
func sanitizeArchiveName(raw, fallback string, maxRunes int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == '*' ||
			r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Trim(b.String(), " .")
	out = strings.ReplaceAll(out, "..", "_")
	if utf8.RuneCountInString(out) > maxRunes {
		runes := []rune(out)
		out = string(runes[:maxRunes])
	}
	out = strings.Trim(out, " .")
	if out == "" {
		return fallback
	}
	return out
}

func archivePhotoExt(mimeType, path string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return ".png"
	default:
		return ".jpg"
	}
}

func archiveAudioName(program *string) string {
	name := ""
	if program != nil {
		name = sanitizeArchiveName(*program, "", 80)
	}
	if name == "" {
		name = "舞蹈音频"
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".mp3") {
		return name
	}
	return name + ".mp3"
}

// BuildArchive 校验赛事并生成归档打包计划；无资料时返回空文件列表（合法空 zip）。
func (uc *MaterialArchiveUsecase) BuildArchive(ctx context.Context, q *ArchiveQuery) (*ArchivePlan, error) {
	if q == nil || q.EventID == uuid.Nil {
		return nil, invalidMaterialParam("event_id 不能为空")
	}
	event, err := uc.events.FindByID(ctx, q.EventID)
	if err != nil {
		return nil, err
	}

	// 选手编号过滤集合
	filter := make(map[string]struct{})
	for _, no := range q.PlayerNos {
		no = strings.TrimSpace(no)
		if no != "" {
			filter[no] = struct{}{}
		}
	}

	records, err := uc.repo.ListArchiveRecords(ctx, event.ID, q.IncludeCanceled)
	if err != nil {
		return nil, err
	}

	rootDir := sanitizeArchiveName(event.Name, "event", 60) + "_" + event.ID.String()
	plan := &ArchivePlan{
		EventID:   event.ID,
		EventName: event.Name,
		RootDir:   rootDir,
		Entries:   make([]*ArchiveEntry, 0),
	}
	playerDirs := make(map[string]string)
	players := make(map[string]struct{})
	usedNames := make(map[string]int)

	for _, rec := range records {
		if rec == nil || rec.Path == "" {
			continue
		}
		if len(filter) > 0 {
			if _, ok := filter[rec.PlayerNo]; !ok {
				continue
			}
		}
		if rec.Kind != KindPhoto && rec.Kind != KindAudio {
			continue
		}
		playerKey := rec.PlayerNo
		if playerKey == "" {
			playerKey = rec.PlayerID.String()
		}
		dir, ok := playerDirs[playerKey]
		if !ok {
			name := sanitizeArchiveName(rec.PlayerName, "选手", 60)
			no := sanitizeArchiveName(rec.PlayerNo, "unknown", 30)
			dir = name + "_" + no
			playerDirs[playerKey] = dir
		}
		var fileBase string
		switch rec.Kind {
		case KindPhoto:
			fileBase = "证件照" + archivePhotoExt(rec.MimeType, rec.Path)
		case KindAudio:
			fileBase = archiveAudioName(rec.ProgramName)
		}
		baseZipPath := rootDir + "/" + dir + "/" + fileBase
		zipPath := baseZipPath
		// 同一选手多条报名可能产生同名文件，自动追加序号避免 zip 重名
		if usedNames[baseZipPath] > 0 {
			seq := usedNames[baseZipPath] + 1
			for {
				candidate := uniqueArchivePath(rootDir+"/"+dir, fileBase, seq)
				if usedNames[candidate] == 0 {
					zipPath = candidate
					break
				}
				seq++
			}
		}
		usedNames[zipPath]++
		plan.Entries = append(plan.Entries, &ArchiveEntry{ZipPath: zipPath, RelativePath: rec.Path})
		players[playerKey] = struct{}{}
	}
	plan.PlayerCount = len(players)
	plan.FileCount = len(plan.Entries)
	return plan, nil
}

func uniqueArchivePath(dir, filename string, seq int) string {
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)
	return dir + "/" + base + "_" + itoa(seq) + ext
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
