package audit

// 操作日志动作常量约定：admin.<domain>.<action>。
const (
	// 管理员登录与账号变更。
	ActionAdminLogin       = "admin.auth.login"
	ActionAdminLoginLocked = "admin.login_locked"
	ActionAdminLogout      = "admin.auth.logout"
	ActionAdminCreate      = "admin.account.create"
	ActionAdminUpdate      = "admin.account.update"
	ActionAdminDelete      = "admin.account.delete"

	// 赛季。
	ActionSeasonCreate           = "admin.season.create"
	ActionSeasonUpdate           = "admin.season.update"
	ActionSeasonDelete           = "admin.season.delete"
	ActionSeasonActivate         = "admin.season.activate"
	ActionSeasonArchive          = "admin.season.archive"
	ActionSeasonScoreRulesUpdate = "admin.season.score_rules_update"
	ActionSeasonPrizeRulesUpdate = "admin.season.prize_rules_update"

	// 赛事与组别。
	ActionEventCreate  = "admin.event.create"
	ActionEventUpdate  = "admin.event.update"
	ActionEventDelete  = "admin.event.delete"
	ActionEventPublish = "admin.event.publish"
	ActionEventOffline = "admin.event.offline"
	// 赛事状态按时间线自动流转（系统动作，admin_id 为空）
	ActionEventAutoTransition = "admin.event.auto_transition"
	ActionEventGroupCreate    = "admin.event_group.create"
	ActionEventGroupDelete    = "admin.event_group.delete"
	ActionEventGroupQuota     = "admin.event_group.update_quota"
	ActionEventGroupClose     = "admin.event_group.close"
	ActionEventGroupReopen    = "admin.event_group.reopen"
	// 赛事媒体归档导出与赛后媒体清理
	ActionEventMaterialsArchive = "admin.event.materials_archive"
	ActionEventMaterialsCleaned = "admin.event.materials_cleaned"

	// 选手档案。
	ActionPlayerCreate = "admin.player.create"
	ActionPlayerUpdate = "admin.player.update"
	ActionPlayerMerge  = "admin.player.merge"

	// 报名单。
	ActionRegistrationCreate   = "admin.registration.create"
	ActionRegistrationConfirm  = "admin.registration.confirm"
	ActionRegistrationCancel   = "admin.registration.cancel"
	ActionRegistrationWithdraw = "admin.registration.withdraw"

	// 候补队列。
	ActionWaitlistCreate  = "admin.waitlist.create"
	ActionWaitlistNotify  = "admin.waitlist.notify"
	ActionWaitlistRemove  = "admin.waitlist.remove"
	ActionWaitlistGiveUp  = "admin.waitlist.give_up"
	ActionWaitlistConvert = "admin.waitlist.convert"

	// 增值服务目录。
	ActionAddOnCreate = "admin.addon.create"
	ActionAddOnUpdate = "admin.addon.update"
	ActionAddOnDelete = "admin.addon.delete"

	// 订单、支付与退款。
	ActionOrderCreate   = "admin.order.create"
	ActionOrderPay      = "admin.order.pay"
	ActionOrderCancel   = "admin.order.cancel"
	ActionPaymentPrepay = "admin.payment.prepay"
	ActionPaymentNotify = "admin.payment.notify"
	// 微信支付分账（按开关预留，不新增表）。
	ActionProfitSharingReceiverAdd    = "admin.profit_sharing.receiver_add"
	ActionProfitSharingReceiverDelete = "admin.profit_sharing.receiver_delete"
	ActionProfitSharingRequest        = "admin.profit_sharing.request"
	ActionProfitSharingQuery          = "admin.profit_sharing.query"
	ActionProfitSharingFinish         = "admin.profit_sharing.finish"
	ActionRefundCreate                = "admin.refund.create"
	ActionRefundApprove               = "admin.refund.approve"
	ActionRefundReject                = "admin.refund.reject"
	ActionRefundFail                  = "admin.refund.fail"
	ActionRefundComplete              = "admin.refund.complete"
	ActionRefundNotify                = "admin.refund.notify"

	// 报名资料与催收。
	ActionMaterialUpdate  = "admin.material.update"
	ActionMaterialUpload  = "admin.material.upload"
	ActionMaterialContact = "admin.material.contact"

	// 公共链接。
	ActionPublicLinkCreate     = "admin.public_link.create"
	ActionPublicLinkUpdate     = "admin.public_link.update"
	ActionPublicLinkDisable    = "admin.public_link.disable"
	ActionPublicLinkEnable     = "admin.public_link.enable"
	ActionPublicLinkRegenerate = "admin.public_link.regenerate"

	// 抽签会话。
	ActionLotteryCreate   = "admin.lottery.create"
	ActionLotteryUpdate   = "admin.lottery.update"
	ActionLotteryDraw     = "admin.lottery.draw"
	ActionLotteryAutoDraw = "admin.lottery.auto_draw"
	ActionLotteryDelete   = "admin.lottery.delete"
	ActionLotteryImport   = "admin.lottery.import"
	ActionLotteryExport   = "admin.lottery.export"

	// 音频核对。
	ActionAudioReviewCreate      = "admin.audio_review.create"
	ActionAudioReviewUploadItem  = "admin.audio_review.upload_item"
	ActionAudioReviewUpdateItem  = "admin.audio_review.update_item"
	ActionAudioReviewDeleteItem  = "admin.audio_review.delete_item"
	ActionAudioReviewBatchDelete = "admin.audio_review.batch_delete_item"
	ActionAudioReviewRegenerate  = "admin.audio_review.regenerate_token"
	ActionAudioReviewDelete      = "admin.audio_review.delete"

	// 评委评分。
	ActionJudgeLinkCreate = "admin.judge.link_create"

	// 用户管理。
	ActionUserBlock       = "admin.user.block"
	ActionUserUnblock     = "admin.user.unblock"
	ActionUserPhoneUpdate = "admin.user.update_phone"

	// 榜单、资格与奖金。
	ActionRankingBoardCreate         = "admin.ranking.board_create"
	ActionRankingBoardPublish        = "admin.ranking.board_publish"
	ActionRankingScoresPublish       = "admin.ranking.scores_publish"
	ActionRankingResultCorrect       = "admin.ranking.result_correct"
	ActionRankingPointUpdate         = "admin.ranking.point_update"
	ActionRankingQualificationCreate = "admin.ranking.qualification_create"
	ActionRankingQualificationCancel = "admin.ranking.qualification_cancel"
	ActionRankingPrizeUpdate         = "admin.ranking.prize_update"
	ActionRankingPrizeGrant          = "admin.ranking.prize_grant"
	ActionRankingScoresImport        = "admin.ranking.import_scores"
	ActionRankingPrizeExport         = "admin.prize.export"

	// 通知。
	ActionMessageCreate   = "admin.message.create"
	ActionMessageSend     = "admin.message.send"
	ActionMessageDispatch = "admin.message.dispatch"

	// 机构与赛事专属返点比例。
	ActionInstitutionRateSet    = "admin.institution_rate.set"
	ActionInstitutionRateDelete = "admin.institution_rate.delete"

	// 机构归属。
	ActionInstitutionAttributionAssign = "admin.institution_attribution.assign"
	ActionInstitutionAttributionRevoke = "admin.institution_attribution.revoke"
	ActionInstitutionAttributionChange = "admin.institution_attribution.change"

	// 系统配置与客服工单。
	ActionContentUpdate  = "admin.content.update"
	ActionCSTicketCreate = "admin.cs_ticket.create"
	ActionCSTicketUpdate = "admin.cs_ticket.update"

	// 机构申请学生（认领）与审核。
	ActionInstitutionClaimApply   = "institution.claim.apply"
	ActionInstitutionClaimCancel  = "institution.claim.cancel"
	ActionInstitutionClaimApprove = "admin.institution_claim.approve"
	ActionInstitutionClaimReject  = "admin.institution_claim.reject"

	// 机构余额手工调账（审计）。
	ActionInstitutionBalanceAdjust = "admin.institution_balance.adjust"

	// 机构返点佣金结算触发、冲正与调整（审计）。
	ActionInstitutionCommissionSettle  = "admin.institution_commission.settle"
	ActionInstitutionCommissionReverse = "admin.institution_commission.reverse"
	ActionInstitutionCommissionAdjust  = "admin.institution_commission.adjust"

	// 机构提现提交与后台审核/打款/重试。
	ActionInstitutionWithdrawalCreate  = "institution.withdrawal.create"
	ActionInstitutionWithdrawalApprove = "admin.institution_withdrawal.approve"
	ActionInstitutionWithdrawalReject  = "admin.institution_withdrawal.reject"
	ActionInstitutionWithdrawalPay     = "admin.institution_withdrawal.pay"
	ActionInstitutionWithdrawalRetry   = "admin.institution_withdrawal.retry"

	// 机构账号管理与机构端登录/登出。
	ActionInstitutionAccountCreate        = "admin.institution_account.create"
	ActionInstitutionAccountUpdate        = "admin.institution_account.update"
	ActionInstitutionAccountDisable       = "admin.institution_account.disable"
	ActionInstitutionAccountEnable        = "admin.institution_account.enable"
	ActionInstitutionAccountResetPassword = "admin.institution_account.reset_password"
	ActionInstitutionLogin                = "institution.account.login"
	ActionInstitutionLogout               = "institution.account.logout"

	// 机构收款账户：机构端自助维护与后台核验。
	ActionInstitutionPayoutAccountCreate     = "institution.payout_account.create"
	ActionInstitutionPayoutAccountUpdate     = "institution.payout_account.update"
	ActionInstitutionPayoutAccountDisable    = "institution.payout_account.disable"
	ActionInstitutionPayoutAccountSetDefault = "institution.payout_account.set_default"
	ActionInstitutionPayoutAccountVerify     = "admin.institution_payout_account.verify"

	// 敏感操作（预留：手机号查看、媒体清理、导出），记录操作人与目标。
	ActionSensitivePhoneView  = "admin.sensitive.phone_view"
	ActionSensitiveMediaClean = "admin.sensitive.media_clean"
	ActionSensitiveExport     = "admin.sensitive.export"
)

const (
	// ActionInstitutionWechatBind 机构账号绑定微信公众号。
	ActionInstitutionWechatBind = "institution.account.wechat_bind"
	// ActionInstitutionWechatUnbind 机构账号解绑微信公众号。
	ActionInstitutionWechatUnbind = "institution.account.wechat_unbind"
	// ActionInstitutionWechatPayoutAuthorize 机构授权微信收款账号。
	ActionInstitutionWechatPayoutAuthorize = "institution.wechat.payout_authorize"
)
