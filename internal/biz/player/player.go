package player

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 证件类型枚举，与数据库及接口层的 lowercase 字符串保持一致。
const (
	IDTypeIDCard   = "id_card"
	IDTypePassport = "passport"
	IDTypeHKMacau  = "hk_macau"
	IDTypeOther    = "other"
)

// 性别枚举。
const (
	GenderMale   = "male"
	GenderFemale = "female"
)

// playerNoAlphabet 是选手编号字符集（大小写字母 + 数字）。
const playerNoAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// defaultHMACKey 仅用于本地开发；生产必须通过 ID_CARD_HMAC_KEY 注入。
const defaultHMACKey = "uwum-elite-dev-id-card-hmac-key"

// maxPlayerNoAttempts 是选手编号冲突时的最大重试次数。
const maxPlayerNoAttempts = 5

// mainlandIDCardPattern 是大 18 位大陆居民身份证格式（17 位数字 + 数字/X）。
var mainlandIDCardPattern = regexp.MustCompile(`^\d{17}[\dX]$`)

// Player 是选手档案领域模型。
// 证件号只保存 HMAC 哈希（IDCardHash），不保存明文；已合并档案通过 MergedInto 指向目标档案。
type Player struct {
	ID          uuid.UUID
	PlayerNo    string
	Name        string
	IDCardHash  *string
	IDType      string
	Gender      *string
	BirthDate   *time.Time
	Nationality *string
	AvatarPath  *string
	MergedInto  *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// PlayerRepo 是选手档案的持久化接口，由 data 层实现。
type PlayerRepo interface {
	FindByID(context.Context, uuid.UUID) (*Player, error)
	FindByPlayerNo(context.Context, string) (*Player, error)
	FindByIDCardHash(context.Context, string) (*Player, error)
	ListPlayers(context.Context, ...biz.ListOption) ([]*Player, error)
	CreatePlayer(context.Context, *Player) (*Player, error)
	UpdatePlayer(context.Context, *Player) (*Player, error)
}

// PlayerUsecase 负责选手档案的业务规则。
type PlayerUsecase struct {
	repo     PlayerRepo
	hmacKey  []byte
	recorder audit.Recorder
}

// NewPlayerUsecase 创建选手档案用例。
// 证件号哈希密钥优先读取环境变量 ID_CARD_HMAC_KEY。
func NewPlayerUsecase(repo PlayerRepo, recorder audit.Recorder) *PlayerUsecase {
	return &PlayerUsecase{repo: repo, hmacKey: idCardHMACKey(), recorder: recorder}
}

// playerAuditView 提取审计摘要，绝不包含证件号明文或哈希。
func playerAuditView(p *Player) map[string]any {
	return map[string]any{
		"name": p.Name, "player_no": p.PlayerNo, "id_type": p.IDType,
		"gender": p.Gender, "birth_date": p.BirthDate, "nationality": p.Nationality,
		"avatar_path": p.AvatarPath, "has_id_card": p.IDCardHash != nil,
		"merged_into": p.MergedInto,
	}
}

// ListPlayers 按给定的过滤、排序、分页条件查询选手列表。
func (uc *PlayerUsecase) ListPlayers(ctx context.Context, opts ...biz.ListOption) ([]*Player, error) {
	return uc.repo.ListPlayers(ctx, opts...)
}

// GetPlayer 按 ID 查询选手档案。
func (uc *PlayerUsecase) GetPlayer(ctx context.Context, id uuid.UUID) (*Player, error) {
	return uc.repo.FindByID(ctx, id)
}

// FindPlayerByIdCard 按证件号查找已有选手档案。
// 与建档保持同一规则：去除首尾空白，大陆身份证号统一转大写，再使用同一 HMAC-SHA256
// 密钥计算摘要检索 id_card_hash；未命中返回 ErrPlayerNotFound。
func (uc *PlayerUsecase) FindPlayerByIdCard(ctx context.Context, idCard, idType string) (*Player, error) {
	if strings.TrimSpace(idCard) == "" {
		return nil, invalidPlayerParam("证件号不能为空")
	}
	if idType == "" {
		idType = IDTypeIDCard
	}
	switch idType {
	case IDTypeIDCard, IDTypePassport, IDTypeHKMacau, IDTypeOther:
	default:
		return nil, invalidPlayerParam("证件类型必须是 id_card、passport、hk_macau、other 之一")
	}
	normalized := normalizeIDCard(idCard, idType)
	if normalized == "" {
		return nil, invalidPlayerParam("证件号不能为空")
	}
	hash := hashIDCard(normalized, uc.hmacKey)
	return uc.repo.FindByIDCardHash(ctx, hash)
}

// CreatePlayer 创建选手档案。
// idCard 为证件号明文，仅在内存中归一化后计算 HMAC-SHA256 哈希，不保存明文。
func (uc *PlayerUsecase) CreatePlayer(ctx context.Context, p *Player, idCard string) (*Player, error) {
	if err := validatePlayer(p); err != nil {
		return nil, err
	}
	hash, err := uc.prepareIDCardHash(ctx, p, idCard, uuid.Nil)
	if err != nil {
		return nil, err
	}
	p.IDCardHash = hash

	// player_no 随机生成，唯一约束冲突时重试
	for i := 0; i < maxPlayerNoAttempts; i++ {
		no, err := generatePlayerNo()
		if err != nil {
			return nil, err
		}
		p.PlayerNo = no
		created, err := uc.repo.CreatePlayer(ctx, p)
		if err == nil {
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPlayerCreate, "player", created.ID.String(),
				audit.Change(nil, playerAuditView(created))))
			return created, nil
		}
		if errors.Is(err, ErrPlayerNoConflict) {
			continue
		}
		return nil, err
	}
	return nil, ErrPlayerNoConflict
}

// UpdatePlayer 更新选手档案基础信息。
// 已合并档案不可编辑；player_no、合并指向、创建时间不可修改；
// idCard 为空时保留原证件号哈希，非空时重新计算。
func (uc *PlayerUsecase) UpdatePlayer(ctx context.Context, p *Player, idCard string) (*Player, error) {
	current, err := uc.repo.FindByID(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if current.MergedInto != nil {
		return nil, ErrPlayerAlreadyMerged
	}
	if err := validatePlayer(p); err != nil {
		return nil, err
	}
	// 保护字段从当前记录继承
	p.ID = current.ID
	p.PlayerNo = current.PlayerNo
	p.MergedInto = current.MergedInto
	p.CreatedAt = current.CreatedAt
	p.IDCardHash = current.IDCardHash

	hash, err := uc.prepareIDCardHash(ctx, p, idCard, current.ID)
	if err != nil {
		return nil, err
	}
	if hash != nil {
		p.IDCardHash = hash
	}
	updated, err := uc.repo.UpdatePlayer(ctx, p)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPlayerUpdate, "player", updated.ID.String(),
		audit.Change(playerAuditView(current), playerAuditView(updated))))
	return updated, nil
}

// MergePlayer 将来源档案合并到目标档案，仅写入 merged_into 指向。
// 关联业务数据的迁移在对应业务模块落地后接入。
func (uc *PlayerUsecase) MergePlayer(ctx context.Context, sourceID, targetID uuid.UUID) (*Player, error) {
	if sourceID == targetID {
		return nil, ErrInvalidPlayerMerge
	}
	source, err := uc.repo.FindByID(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if source.MergedInto != nil {
		return nil, ErrPlayerAlreadyMerged
	}
	target, err := uc.repo.FindByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target.MergedInto != nil {
		return nil, ErrInvalidPlayerMerge
	}
	sourceBefore := *source
	source.MergedInto = &targetID
	updated, err := uc.repo.UpdatePlayer(ctx, source)
	if err != nil {
		return nil, err
	}
	after := playerAuditView(updated)
	after["target_player_id"] = targetID.String()
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPlayerMerge, "player", updated.ID.String(),
		audit.Change(playerAuditView(&sourceBefore), after)))
	return updated, nil
}

// NormalizeIDCard 归一化证件号并推断证件类型，供成绩/抽签导入等模块复用。
// 规则：去除全部空白并统一大写；恰好 18 位时按大陆身份证格式校验（17 位数字 + 数字/X），
// 不合法返回 ErrInvalidPlayerIDCard；其余长度按普通证件字符串参与哈希比对（返回 passport）。
func NormalizeIDCard(idCard string) (normalized string, idType string, err error) {
	v := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, strings.TrimSpace(idCard))
	if v == "" {
		return "", IDTypeIDCard, nil
	}
	if len(v) == 18 {
		if !mainlandIDCardPattern.MatchString(v) {
			return "", "", ErrInvalidPlayerIDCard
		}
		return v, IDTypeIDCard, nil
	}
	return v, IDTypePassport, nil
}

// HashIDCard 按归一化证件号计算 HMAC-SHA256 摘要，与 PlayerUsecase 使用同一密钥口径。
func HashIDCard(normalized string) string {
	return hashIDCard(normalized, idCardHMACKey())
}

// idCardHMACKey 读取证件号哈希密钥（生产由 ID_CARD_HMAC_KEY 注入）。
func idCardHMACKey() []byte {
	key := os.Getenv("ID_CARD_HMAC_KEY")
	if key == "" {
		key = defaultHMACKey
	}
	return []byte(key)
}

// GeneratePlayerNo 导出随机选手编号生成逻辑，供导入建档复用。
func GeneratePlayerNo() (string, error) {
	return generatePlayerNo()
}

// prepareIDCardHash 归一化证件号并计算哈希；idCard 为空时返回 nil。
// 非空时校验是否与其他档案冲突（忽略 selfID 自身）。
func (uc *PlayerUsecase) prepareIDCardHash(ctx context.Context, p *Player, idCard string, selfID uuid.UUID) (*string, error) {
	normalized := normalizeIDCard(idCard, p.IDType)
	if normalized == "" {
		return nil, nil
	}
	hash := hashIDCard(normalized, uc.hmacKey)
	existing, err := uc.repo.FindByIDCardHash(ctx, hash)
	if err == nil && existing != nil && existing.ID != selfID {
		return nil, ErrPlayerIDCardExists
	}
	if err != nil && !errors.Is(err, ErrPlayerNotFound) {
		return nil, err
	}
	return &hash, nil
}

// normalizeIDCard 去除全部空白并统一大写（按导入统一口径，兼容末尾 x/X）。
func normalizeIDCard(idCard, idType string) string {
	_ = idType
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, strings.TrimSpace(idCard))
}

// hashIDCard 计算证件号的 HMAC-SHA256 十六进制摘要。
func hashIDCard(idCard string, key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(idCard))
	return hex.EncodeToString(mac.Sum(nil))
}

// NormalizeIDCardText 归一化证件号文本（去空白、转大写），供需要按已知证件类型处理的场景复用。
func NormalizeIDCardText(idCard string) string {
	return normalizeIDCard(idCard, "")
}

// HashIDCard 按当前用例的 HMAC 密钥计算证件号摘要（先归一化）；跨模块事务下单复用同一哈希算法。
func (uc *PlayerUsecase) HashIDCard(idType, idCard string) string {
	return hashIDCard(NormalizeIDCardText(idCard), uc.hmacKey)
}

// generatePlayerNo 生成 8 位字母数字随机编号。
func generatePlayerNo() (string, error) {
	const length = 8
	max := big.NewInt(int64(len(playerNoAlphabet)))
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = playerNoAlphabet[n.Int64()]
	}
	return string(out), nil
}

// validatePlayer 校验选手字段并归一化默认值与可空字段。
func validatePlayer(p *Player) error {
	if p == nil {
		return invalidPlayerParam("选手信息不能为空")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return invalidPlayerParam("选手姓名不能为空")
	}
	if p.IDType == "" {
		p.IDType = IDTypeIDCard
	}
	switch p.IDType {
	case IDTypeIDCard, IDTypePassport, IDTypeHKMacau, IDTypeOther:
	default:
		return invalidPlayerParam("证件类型必须是 id_card、passport、hk_macau、other 之一")
	}
	if p.Gender != nil {
		v := strings.TrimSpace(*p.Gender)
		if v == "" {
			p.Gender = nil
		} else if v != GenderMale && v != GenderFemale {
			return invalidPlayerParam("性别必须是 male、female 之一")
		} else {
			p.Gender = &v
		}
	}
	if p.Nationality != nil {
		v := strings.TrimSpace(*p.Nationality)
		if v == "" {
			p.Nationality = nil
		} else {
			p.Nationality = &v
		}
	}
	if p.AvatarPath != nil {
		v := strings.TrimSpace(*p.AvatarPath)
		if v == "" {
			p.AvatarPath = nil
		} else {
			p.AvatarPath = &v
		}
	}
	return nil
}
