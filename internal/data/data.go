package data

import (
	"context"
	"database/sql"
	"log"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "github.com/go-sql-driver/mysql"
	"github.com/google/wire"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	_ "modernc.org/sqlite"
)

// ProviderSet is data providers.
var ProviderSet = wire.NewSet(NewData, NewAdminRepo, NewSeasonRepo, NewEventRepo, NewEventGroupRepo, NewEventAutoTransitionRepo, NewPlayerRepo, NewRegistrationRepo, NewRegistrationExportRepo, NewWaitlistRepo, NewAddOnServiceRepo, NewOrderRepo, NewOrderExportRepo, NewPaymentRepoWithAccruer, NewPaymentAccruer, NewWechatPayConfig, NewWechatPayGateway, NewPaymentGateway, NewRefundGateway, NewProfitSharingGateway, NewPrepayOptions, NewRefundOptions, NewPayerResolver, NewRefundTicketRepoWithReverser, NewRefundCommissionReverser, NewPublicLinkRepo, NewLotterySessionRepo, NewWechatOfficialProvider, NewOfficialIdentityResolver, NewLotteryH5Options, NewInstitutionWechatOptions, NewMaterialRepo, NewMaterialArchiveRepo, NewMaterialCleanupRepo, NewAudioReviewRepo, NewUserRepo, NewWechatProvider, NewRankingRepo, NewJudgeRepo, NewMessageLogRepo, NewNotificationSender, NewAuditRepo, NewSettingRepo, NewCSTicketRepo, NewInstitutionRepo, NewInstitutionRateRepo, NewAttributionRepo, NewInstitutionAccountRepo, NewInstitutionWechatAuthRepo, NewInstitutionPayoutAccountRepo, NewInstitutionStudentClaimRepo, NewInstitutionWithdrawalRepo, NewTransferGateway, NewCommissionRepo, NewBalanceRepo, NewMiniappRegistrationRepo, NewMiniappRegistrationCheckoutRepo, NewMiniappWaitlistRepo, NewMiniappMyRegistrationRepo)

// Data is a struct that contains the database client.
type Data struct {
	db *ent.Client
}

// openClient opens the storage client for the configured driver. SQLite uses
// the pure-Go modernc.org/sqlite driver (registered as "sqlite"), which ent
// does not recognize by name, so it is wrapped in ent's SQLite dialect
// explicitly. Accept both "sqlite" and ent's own "sqlite3" spelling in config.
func openClient(driver, source string) (*ent.Client, *entsql.Driver, error) {
	if driver == "sqlite" || driver == dialect.SQLite {
		db, err := sql.Open("sqlite", source)
		if err != nil {
			return nil, nil, err
		}
		drv := entsql.OpenDB(dialect.SQLite, db)
		return ent.NewClient(ent.Driver(drv)), drv, nil
	}
	if driver == dialect.MySQL {
		drv, err := entsql.Open(dialect.MySQL, source)
		if err != nil {
			return nil, nil, err
		}
		return ent.NewClient(ent.Driver(drv)), drv, nil
	}
	client, err := ent.Open(driver, source)
	if err != nil {
		return nil, nil, err
	}
	return client, nil, nil
}

// NewData creates a new Data instance.
func NewData(c *conf.Data) (*Data, func(), error) {
	dc := c.GetDatabase()
	db, drv, err := openClient(dc.Driver, dc.Source)
	if err != nil {
		log.Fatalf("failed opening connection to database: %v", err)
	}
	if dc.GetDebug() {
		db = db.Debug()
	}
	// Auto migration is a convenience for local development. In production,
	// apply schema changes as a separate reviewed step instead.
	if dc.GetAutoMigrate() {
		ctx := context.Background()
		// MySQL 需要特殊处理部分唯一索引（ent IndexWhere 在 MySQL 不生效）
		if drv != nil && drv.Dialect() == dialect.MySQL {
			err = migrateMySQL(ctx, drv)
		} else {
			err = db.Schema.Create(ctx)
		}
		if err != nil {
			db.Close()
			return nil, nil, err
		}
	}
	cleanup := func() {
		db.Close()
	}
	return &Data{
		db: db,
	}, cleanup, nil
}
