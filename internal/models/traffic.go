package models

import (
	"time"

	"gorm.io/gorm"
)

// TrafficBucket хранит байты пользователя на входной ноде. Интервалы
// не пересекаются: при укрупнении исходные строки удаляются в той же транзакции.
type TrafficBucket struct {
	Period string `gorm:"primaryKey"`                     // hour, day, month или initial (без даты и ноды)
	Start  int64  `gorm:"primaryKey;autoIncrement:false"` // Unix, начало интервала UTC
	UserID string `gorm:"primaryKey;index"`
	NodeIP string `gorm:"primaryKey"`
	Up     int64
	Down   int64
}

// StartTrafficHistory вызывается при запуске и восстановлении старой базы.
// Суммы до первого запуска нельзя приписывать конкретному дню.
func StartTrafficHistory(tx *gorm.DB, now time.Time) error {
	marker := tx.Exec(`INSERT INTO settings (key, value) VALUES ('traffic_history_since', ?)
		ON CONFLICT(key) DO NOTHING`, now.UTC().Format(time.RFC3339))
	if marker.Error != nil || marker.RowsAffected == 0 {
		return marker.Error
	}
	return tx.Exec(`INSERT INTO traffic_buckets (period, start, user_id, node_ip, up, down)
		SELECT 'initial', 0, id, '', COALESCE(traffic_up, 0), COALESCE(traffic_down, 0)
		FROM users WHERE traffic_up > 0 OR traffic_down > 0`).Error
}
