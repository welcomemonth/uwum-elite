package player

import "context"

// FindByIDCardHash 按证件号 HMAC 哈希查询选手档案，供成绩/抽签等导入流程复用匹配口径。
func (uc *PlayerUsecase) FindByIDCardHash(ctx context.Context, hash string) (*Player, error) {
	return uc.repo.FindByIDCardHash(ctx, hash)
}
