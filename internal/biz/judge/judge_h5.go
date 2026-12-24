package judge

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
)

// resolveUsableLink 按 token 解析链接并校验开放窗口。
func (uc *Usecase) resolveUsableLink(ctx context.Context, rawToken string) (*ScoringLink, time.Time, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, time.Time{}, ErrScoringLinkNotFound
	}
	link, err := uc.repo.FindLinkByToken(ctx, rawToken)
	if err != nil {
		return nil, time.Time{}, err
	}
	now := uc.nowUTC()
	if err := checkUsable(link, now); err != nil {
		return nil, time.Time{}, err
	}
	return link, now, nil
}

// loadOrder 加载指定评分组合的出场顺序；ready=false 表示抽签未完成或该组合无条目。
func (uc *Usecase) loadOrder(ctx context.Context, link *ScoringLink, level, danceType string) ([]*Performer, bool, error) {
	entries, ready, err := uc.repo.Performers(ctx, link.EventID, level, danceType)
	if err != nil {
		return nil, false, err
	}
	if !ready || len(entries) == 0 {
		return nil, false, nil
	}
	sorted, ok := sortPerformers(entries)
	if !ok {
		return nil, false, nil
	}
	return sorted, true, nil
}

// deviceScope 提取设备当前评分组合。
func deviceScope(d *Device) (level, danceType, round string, ok bool) {
	if d == nil || !d.HasScope() {
		return "", "", "", false
	}
	return *d.CurrentLevel, *d.CurrentDanceType, *d.CurrentRound, true
}

// touchDevice 更新设备心跳时间。
func touchDevice(d *Device, now time.Time) {
	if d == nil {
		return
	}
	d.LastSeenAt = now
	d.UpdatedAt = now
}

// normalizeScopeIndexes 将抽签就绪后仍停留在 0 的同组合在线设备统一初始化为第 1 位，
// 避免抽签完成前已进入页面的设备因尚未轮询而被视为未进入。
func normalizeScopeIndexes(devices []*Device, level, danceType, round string, orderLen int) {
	if orderLen <= 0 {
		return
	}
	for _, d := range devices {
		if d == nil || !d.InScope(level, danceType, round) {
			continue
		}
		if d.CurrentIndex == 0 {
			d.CurrentIndex = 1
		}
	}
}

// buildH5State 根据设备与出场顺序构造 H5 状态。
func buildH5State(link *ScoringLink, status string, d *Device, devices []*Device, performers []*Performer, ready bool, now time.Time) *H5State {
	st := &H5State{
		EventName:     link.EventName,
		Status:        status,
		OnlineDevices: len(devices),
		MaxDevices:    MaxDevices,
		ServerTime:    now,
	}
	if d == nil {
		return st
	}
	st.JudgeNo = d.SlotNo
	st.InScope = d.HasScope()
	st.CurrentIndex = d.CurrentIndex
	st.Pending = d.Pending
	if st.InScope {
		st.Level = *d.CurrentLevel
		st.DanceType = *d.CurrentDanceType
		st.Round = *d.CurrentRound
	}
	if !st.InScope {
		return st
	}
	st.LotteryReady = ready
	if !ready {
		st.WaitingReason = WaitingReasonLotteryNotReady
		return st
	}
	total := len(performers)
	st.Total = total
	if d.Pending {
		st.WaitingReason = WaitingReasonSync
	}
	if d.CurrentIndex >= 1 && d.CurrentIndex <= total {
		st.Current = performers[d.CurrentIndex-1]
		st.CanScore = !d.Pending
	}
	if d.CurrentIndex > total {
		st.Completed = true
		st.CanScore = false
	}
	return st
}

// RegisterH5Device 注册或恢复评分设备，占用评委 1/2/3 席位。
func (uc *Usecase) RegisterH5Device(ctx context.Context, rawToken, rawDeviceID string) (*H5State, error) {
	link, now, err := uc.resolveUsableLink(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	deviceID, err := normalizeDeviceID(rawDeviceID)
	if err != nil {
		return nil, err
	}
	var target *Device
	devices, err := uc.repo.MutateDevices(ctx, link.EventID, now.Add(-HeartbeatTTL), func(list []*Device) ([]*Device, *JudgeScore, error) {
		if existing := findDevice(list, deviceID); existing != nil {
			touchDevice(existing, now)
			target = existing
			return list, nil, nil
		}
		if len(list) >= MaxDevices {
			return nil, nil, ErrDeviceLimitReached
		}
		used := make(map[int]bool, len(list))
		for _, d := range list {
			used[d.SlotNo] = true
		}
		slot := 0
		for i := 1; i <= MaxDevices; i++ {
			if !used[i] {
				slot = i
				break
			}
		}
		if slot == 0 {
			return nil, nil, ErrDeviceLimitReached
		}
		d := &Device{
			EventID: link.EventID, DeviceID: deviceID, SlotNo: slot,
			LastSeenAt: now, CreatedAt: now, UpdatedAt: now,
		}
		list = append(list, d)
		target = d
		return list, nil, nil
	})
	if err != nil {
		return nil, err
	}
	var performers []*Performer
	ready := false
	if target != nil && target.HasScope() {
		level, danceType, _, _ := deviceScope(target)
		performers, ready, err = uc.loadOrder(ctx, link, level, danceType)
		if err != nil {
			return nil, err
		}
		// 已有评分组合的设备重连时，走一次完整状态同步（初始化游标/结算等待）。
		if ready {
			return uc.GetH5State(ctx, rawToken, deviceID)
		}
	}
	return buildH5State(link, PageStatusOpen, target, devices, performers, ready, now), nil
}

// GetH5State 刷新设备心跳并返回当前评分状态，同时结算可推进的等待设备。
func (uc *Usecase) GetH5State(ctx context.Context, rawToken, rawDeviceID string) (*H5State, error) {
	link, now, err := uc.resolveUsableLink(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	deviceID, err := normalizeDeviceID(rawDeviceID)
	if err != nil {
		return nil, err
	}
	pre, err := uc.repo.FindDevice(ctx, link.EventID, deviceID)
	if err != nil {
		return nil, err
	}
	if pre == nil || now.Sub(pre.LastSeenAt) > HeartbeatTTL {
		return nil, ErrDeviceNotFound
	}
	var performers []*Performer
	ready := false
	level, danceType, round, inScope := deviceScope(pre)
	if inScope {
		performers, ready, err = uc.loadOrder(ctx, link, level, danceType)
		if err != nil {
			return nil, err
		}
	}
	var target *Device
	devices, err := uc.repo.MutateDevices(ctx, link.EventID, now.Add(-HeartbeatTTL), func(list []*Device) ([]*Device, *JudgeScore, error) {
		d := findDevice(list, deviceID)
		if d == nil {
			return nil, nil, ErrDeviceNotFound
		}
		touchDevice(d, now)
		target = d
		curLevel, curDance, curRound, hasScope := deviceScope(d)
		if hasScope && curLevel == level && curDance == danceType && curRound == round && ready {
			normalizeScopeIndexes(list, curLevel, curDance, curRound, len(performers))
			settlePendingDevices(list, curLevel, curDance, curRound, len(performers))
		}
		return list, nil, nil
	})
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, ErrDeviceNotFound
	}
	if !inScope {
		performers = nil
		ready = false
	}
	return buildH5State(link, PageStatusOpen, target, devices, performers, ready, now), nil
}

// EnterH5Scope 进入指定舞种/组别/轮次，按当前最慢在线设备对齐进度。
func (uc *Usecase) EnterH5Scope(ctx context.Context, rawToken, rawDeviceID, level, danceType, round string) (*H5State, error) {
	if err := validateScope(level, danceType, round); err != nil {
		return nil, err
	}
	link, now, err := uc.resolveUsableLink(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	deviceID, err := normalizeDeviceID(rawDeviceID)
	if err != nil {
		return nil, err
	}
	performers, ready, err := uc.loadOrder(ctx, link, level, danceType)
	if err != nil {
		return nil, err
	}
	var target *Device
	devices, err := uc.repo.MutateDevices(ctx, link.EventID, now.Add(-HeartbeatTTL), func(list []*Device) ([]*Device, *JudgeScore, error) {
		d := findDevice(list, deviceID)
		if d == nil {
			return nil, nil, ErrDeviceNotFound
		}
		touchDevice(d, now)
		if d.InScope(level, danceType, round) && d.CurrentIndex > 0 {
			if ready {
				normalizeScopeIndexes(list, level, danceType, round, len(performers))
				settlePendingDevices(list, level, danceType, round, len(performers))
			}
			target = d
			return list, nil, nil
		}
		lv, dt, rd := level, danceType, round
		d.CurrentLevel, d.CurrentDanceType, d.CurrentRound = &lv, &dt, &rd
		d.Pending = false
		d.CurrentIndex = initialIndex(list, deviceID, level, danceType, round, len(performers), ready)
		if ready {
			settlePendingDevices(list, level, danceType, round, len(performers))
		}
		target = d
		return list, nil, nil
	})
	if err != nil {
		return nil, err
	}
	return buildH5State(link, PageStatusOpen, target, devices, performers, ready, now), nil
}

// LeaveH5Scope 退出当前评分组合（返回选择页）。
func (uc *Usecase) LeaveH5Scope(ctx context.Context, rawToken, rawDeviceID string) error {
	link, now, err := uc.resolveUsableLink(ctx, rawToken)
	if err != nil {
		return err
	}
	deviceID, err := normalizeDeviceID(rawDeviceID)
	if err != nil {
		return err
	}
	_, err = uc.repo.MutateDevices(ctx, link.EventID, now.Add(-HeartbeatTTL), func(list []*Device) ([]*Device, *JudgeScore, error) {
		d := findDevice(list, deviceID)
		if d == nil {
			return nil, nil, ErrDeviceNotFound
		}
		touchDevice(d, now)
		d.CurrentLevel, d.CurrentDanceType, d.CurrentRound = nil, nil, nil
		d.CurrentIndex = 0
		d.Pending = false
		return list, nil, nil
	})
	return err
}

// SubmitH5Score 提交当前选手评分；确认后不可修改。
func (uc *Usecase) SubmitH5Score(ctx context.Context, rawToken, rawDeviceID string, playerID uuid.UUID, scoreValue float64) (*H5State, error) {
	if err := validateScore(scoreValue); err != nil {
		return nil, err
	}
	if playerID == uuid.Nil {
		return nil, invalidJudgeParam("选手 ID 不能为空")
	}
	link, now, err := uc.resolveUsableLink(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	deviceID, err := normalizeDeviceID(rawDeviceID)
	if err != nil {
		return nil, err
	}
	pre, err := uc.repo.FindDevice(ctx, link.EventID, deviceID)
	if err != nil {
		return nil, err
	}
	if pre == nil || now.Sub(pre.LastSeenAt) > HeartbeatTTL {
		return nil, ErrDeviceNotFound
	}
	level, danceType, round, inScope := deviceScope(pre)
	if !inScope {
		return nil, ErrScopeNotEntered
	}
	performers, ready, err := uc.loadOrder(ctx, link, level, danceType)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, ErrLotteryNotReady
	}
	// 幂等处理：同一设备重复提交同一选手同一分数时直接返回当前状态。
	if existing, err := uc.repo.FindScore(ctx, link.EventID, level, danceType, round, playerID, pre.SlotNo); err != nil {
		return nil, err
	} else if existing != nil {
		if existing.DeviceID == deviceID && math.Abs(existing.Score-scoreValue) < 1e-9 {
			return uc.GetH5State(ctx, rawToken, deviceID)
		}
		return nil, ErrScoreAlreadySubmitted
	}
	var target *Device
	devices, err := uc.repo.MutateDevices(ctx, link.EventID, now.Add(-HeartbeatTTL), func(list []*Device) ([]*Device, *JudgeScore, error) {
		d := findDevice(list, deviceID)
		if d == nil {
			return nil, nil, ErrDeviceNotFound
		}
		touchDevice(d, now)
		if !d.InScope(level, danceType, round) {
			return nil, nil, ErrScopeNotEntered
		}
		normalizeScopeIndexes(list, level, danceType, round, len(performers))
		if d.Pending {
			return nil, nil, ErrScoreAlreadySubmitted
		}
		if d.CurrentIndex < 1 || d.CurrentIndex > len(performers) {
			return nil, nil, ErrStateConflict
		}
		current := performers[d.CurrentIndex-1]
		if current.PlayerID != playerID {
			return nil, nil, ErrStateConflict
		}
		saved := &JudgeScore{
			EventID: link.EventID, Level: level, DanceType: danceType, Round: round,
			PlayerID: playerID, JudgeNo: d.SlotNo, Score: scoreValue,
			DeviceID: d.DeviceID, CreatedAt: now,
		}
		d.Pending = true
		settlePendingDevices(list, level, danceType, round, len(performers))
		target = d
		return list, saved, nil
	})
	if err != nil {
		if err == ErrScoreAlreadySubmitted {
			if existing, ferr := uc.repo.FindScore(ctx, link.EventID, level, danceType, round, playerID, pre.SlotNo); ferr == nil && existing != nil &&
				existing.DeviceID == deviceID && math.Abs(existing.Score-scoreValue) < 1e-9 {
				return uc.GetH5State(ctx, rawToken, deviceID)
			}
		}
		return nil, err
	}
	return buildH5State(link, PageStatusOpen, target, devices, performers, ready, now), nil
}
