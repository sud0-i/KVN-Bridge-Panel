package api

import (
	"context"
	"log"
	"time"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"gorm.io/gorm"
)

// Вызывается внутри транзакции отчёта. Время — момент приёма панелью:
// агенты передают прирост без временной разбивки.
func recordTraffic(tx *gorm.DB, now time.Time, userID, nodeIP string, up, down int64) error {
	result := tx.Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"traffic_up":   gorm.Expr("traffic_up + ?", up),
		"traffic_down": gorm.Expr("traffic_down + ?", down),
	})
	// В статистике выходной ноды встречаются служебные ID мостов.
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	return tx.Exec(`INSERT INTO traffic_buckets (period, start, user_id, node_ip, up, down)
		VALUES ('hour', ?, ?, ?, ?, ?)
		ON CONFLICT(period, start, user_id, node_ip) DO UPDATE SET
		up = up + excluded.up, down = down + excluded.down`,
		now.UTC().Truncate(time.Hour).Unix(), userID, nodeIP, up, down).Error
}

// Укрупняем только завершённые сутки и месяцы, чтобы границы не пересекались.
func compactTraffic(db *gorm.DB, now time.Time) error {
	today := now.UTC().Truncate(24 * time.Hour)
	month := today.AddDate(0, 0, 1-today.Day())
	return db.Transaction(func(tx *gorm.DB) error {
		for _, step := range []struct {
			from, to string
			before   time.Time
		}{
			{"hour", "day", today.AddDate(0, 0, -90)},
			{"day", "month", month.AddDate(-2, 0, 0)},
		} {
			err := tx.Exec(`INSERT INTO traffic_buckets (period, start, user_id, node_ip, up, down)
				SELECT ?, unixepoch(start, 'unixepoch', ?), user_id, node_ip, SUM(up), SUM(down)
				FROM traffic_buckets WHERE period = ? AND start < ?
				GROUP BY 2, user_id, node_ip
				ON CONFLICT(period, start, user_id, node_ip) DO UPDATE SET
				up = up + excluded.up, down = down + excluded.down`,
				step.to, "start of "+step.to, step.from, step.before.Unix()).Error
			if err != nil {
				return err
			}
			if err := tx.Where("period = ? AND start < ?", step.from, step.before.Unix()).Delete(&models.TrafficBucket{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) RunTrafficHistory(ctx context.Context) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		if err := compactTraffic(s.db, s.now()); err != nil {
			log.Printf("Ошибка агрегации истории трафика: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
