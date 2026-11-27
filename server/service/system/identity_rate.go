package system

import (
	"context"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AllowAttempt provides a shared, fixed one-minute admission window for auth endpoints.
func (*IdentityService) AllowAttempt(ctx context.Context, address, path string, limit int) (bool, error) {
	if global.GVA_DB == nil {
		return false, ErrIdentityUnavailable
	}
	window := time.Now().Truncate(time.Minute)
	bucket := model.IdentityRateBucket{ID: digest(address + "\x00" + path + "\x00" + strconv.FormatInt(window.Unix(), 10)), Attempts: 1, ExpiresAt: window.Add(2 * time.Minute)}
	db := global.GVA_DB.WithContext(ctx)
	if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.Assignments(map[string]any{"attempts": gorm.Expr("? + 1", clause.Column{Table: "identity_rate_buckets", Name: "attempts"})})}).Create(&bucket).Error; err != nil {
		return false, err
	}
	if err := db.First(&bucket, "id = ?", bucket.ID).Error; err != nil {
		return false, err
	}
	return bucket.Attempts <= limit, nil
}
