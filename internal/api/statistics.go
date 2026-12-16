package api

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"gorm.io/gorm"
)

type trafficGroup struct {
	Key  string `json:"key"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

type trafficReport struct {
	From     int64            `json:"from"`
	Until    int64            `json:"until"`
	Now      int64            `json:"now"`
	Since    int64            `json:"since"`
	Step     string           `json:"step"`
	Series   []trafficGroup   `json:"series"`
	Users    []trafficGroup   `json:"users"`
	Nodes    []trafficGroup   `json:"nodes"`
	Activity []trafficGroup   `json:"activity"`
	Summary  map[string]int64 `json:"summary"`
}

// UTC, правая граница исключена. Произвольные даты доступны, пока
// сохранены полные сутки. Более старые данные доступны по целым месяцам.
func trafficRange(now time.Time, period, first, last string) (time.Time, time.Time, bool) {
	today := now.UTC().Truncate(24 * time.Hour)
	tomorrow := today.AddDate(0, 0, 1)
	month := today.AddDate(0, 0, 1-today.Day())
	switch period {
	case "today":
		return today, tomorrow, true
	case "yesterday":
		return today.AddDate(0, 0, -1), today, true
	case "week":
		return today.AddDate(0, 0, -6), tomorrow, true
	case "", "30d":
		return today.AddDate(0, 0, -29), tomorrow, true
	case "month":
		return month, tomorrow, true
	case "year":
		return month.AddDate(0, -11, 0), tomorrow, true
	case "custom":
		from, err1 := time.Parse(time.DateOnly, first)
		end, err2 := time.Parse(time.DateOnly, last)
		until := end.AddDate(0, 0, 1)
		valid := err1 == nil && err2 == nil && from.Before(until) && !end.After(today)
		if from.Before(month.AddDate(-2, 0, 0)) {
			valid = valid && from.Day() == 1 && until.Day() == 1
		}
		return from, until, valid && !until.After(from.AddDate(3, 0, 0))
	}
	return time.Time{}, time.Time{}, false
}

func (s *Server) getStatistics(c echo.Context) error {
	now := s.now().UTC()
	from, until, valid := trafficRange(now, c.QueryParam("period"), c.QueryParam("from"), c.QueryParam("to"))
	if !valid {
		return jsonError(c, http.StatusBadRequest, "invalid_range")
	}
	today := now.Truncate(24 * time.Hour)
	month := today.AddDate(0, 0, 1-today.Day())
	report := trafficReport{From: from.Unix(), Until: until.Unix(), Now: now.Unix()}
	hourly := !from.Before(today.AddDate(0, 0, -90))
	report.Step = "day"
	group := "unixepoch(start, 'unixepoch', 'start of day')"
	if hourly && until.Sub(from) <= 24*time.Hour {
		report.Step, group = "hour", "start"
	} else if until.Sub(from) > 92*24*time.Hour || from.Before(month.AddDate(-2, 0, 0)) {
		report.Step, group = "month", "unixepoch(start, 'unixepoch', 'start of month')"
	}

	err := s.db.WithContext(c.Request().Context()).Transaction(func(tx *gorm.DB) error {
		var marker models.Setting
		if err := tx.Where("key = ?", "traffic_history_since").Find(&marker).Error; err != nil {
			return err
		}
		if since, err := time.Parse(time.RFC3339, marker.Value); err == nil {
			report.Since = since.Unix()
		}
		base := tx.Model(&models.TrafficBucket{}).Where("period IN ?", []string{"hour", "day", "month"})
		if user := c.QueryParam("user"); user != "" {
			base = base.Where("user_id = ?", user)
		}
		if node := c.QueryParam("node"); node != "" {
			base = base.Where("node_ip = ?", node)
		}
		base = base.Session(&gorm.Session{})
		// Только фиксированные выражения из кода, все фильтры передаются параметрами.
		read := func(start, end time.Time, key string, rows *[]trafficGroup) error {
			return base.Where("start >= ? AND start < ?", start.Unix(), end.Unix()).
				Select(key + " AS key, SUM(up) AS up, SUM(down) AS down").Group("key").Scan(rows).Error
		}
		var days []trafficGroup
		week := today.AddDate(0, 0, -6)
		summaryFrom := month
		if week.Before(month) {
			summaryFrom = week
		}
		if err := read(summaryFrom, today.AddDate(0, 0, 1), "date(start, 'unixepoch')", &days); err != nil {
			return err
		}
		report.Summary = make(map[string]int64)
		for _, d := range days {
			for name, bounds := range map[string]time.Time{"today": today, "week": week, "month": month} {
				if d.Key >= bounds.Format(time.DateOnly) {
					report.Summary[name] += d.Up + d.Down
				}
			}
			if d.Key == today.AddDate(0, 0, -1).Format(time.DateOnly) {
				report.Summary["yesterday"] = d.Up + d.Down
			}
		}
		if err := read(from, until, group, &report.Series); err != nil {
			return err
		}
		if err := read(from, until, "user_id", &report.Users); err != nil {
			return err
		}
		if err := read(from, until, "node_ip", &report.Nodes); err != nil {
			return err
		}
		if hourly {
			report.Activity = []trafficGroup{}
			return read(from, until, "strftime('%w-%H', start, 'unixepoch')", &report.Activity)
		}
		return nil
	})
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "DB error")
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, report)
}
