package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
)

func TestTrafficHistory(t *testing.T) {
	ev := newEnv(t)
	const ip = "10.0.0.1"
	token := ev.addNode(ip, protocol.RoleBridge)
	u := models.User{ID: "u1", Name: "alice", TrafficUp: 100, Status: "active"}
	if err := ev.db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := models.StartTrafficHistory(ev.db, ev.now); err != nil {
		t.Fatal(err)
	}
	start := ev.now
	send := func(token, id string) {
		t.Helper()
		headers := map[string]string{protocol.NodeTokenHeader: token, protocol.StatsIDHeader: id}
		body := `[{"email":"u1","up":3,"down":7},{"email":"bridge-10.0.0.1","up":9},{"email":"u1","down":-1}]`
		if r := ev.do("POST", "/api/stats", body, headers); r.Code != http.StatusOK {
			t.Fatalf("stats: %d %s", r.Code, r.Body)
		}
	}
	send(token, "first")
	ev.now = start.Add(59 * time.Minute)
	send(token, "second")
	ev.now = start.Add(time.Hour)
	send(token, "second") // ответ потерялся на границе часа
	send(token, "")       // старый агент
	send(ev.addNode("10.0.0.2", protocol.RoleBridge), "second")
	if err := ev.db.First(&u, "id = ?", u.ID).Error; err != nil || u.TrafficUp != 112 || u.TrafficDown != 28 {
		t.Fatalf("counters: %d/%d (%v)", u.TrafficUp, u.TrafficDown, err)
	}

	admin := ev.adminToken()
	if r := ev.do("POST", "/api/users/u1/reset-traffic", "", admin); r.Code >= 300 {
		t.Fatal(r.Body.String())
	}
	if r := ev.do("POST", "/api/users/u1/rotate", `{"what":"key"}`, admin); r.Code >= 300 {
		t.Fatal(r.Body.String())
	}
	if err := models.StartTrafficHistory(ev.db, ev.now); err != nil {
		t.Fatal(err)
	}
	var current models.User
	if err := ev.db.First(&current).Error; err != nil || current.TrafficUp != 0 || current.ID == "u1" {
		t.Fatal("reset or rotation failed", err)
	}
	var rows []models.TrafficBucket
	if err := ev.db.Order("period, start, node_ip").Find(&rows).Error; err != nil || len(rows) != 4 {
		t.Fatalf("history: %+v (%v)", rows, err)
	}
	if rows[0].Start != start.Unix() || rows[0].Up != 6 || rows[0].Down != 14 ||
		rows[1].Start != ev.now.Unix() || rows[1].NodeIP != ip || rows[2].NodeIP != "10.0.0.2" ||
		rows[3].Period != "initial" || rows[3].Up != 100 || rows[3].Start != 0 {
		t.Fatalf("unexpected buckets: %+v", rows)
	}
	for _, row := range rows {
		if row.UserID != current.ID {
			t.Fatal("history detached after key rotation")
		}
	}
}

func TestTrafficRollup(t *testing.T) {
	ev := newEnv(t)
	start := ev.now
	for _, offset := range []int{0, 1, 24} {
		row := models.TrafficBucket{Period: "hour", Start: start.Add(time.Duration(offset) * time.Hour).Unix(),
			UserID: "u1", NodeIP: "10.0.0.1", Up: 3, Down: 5}
		if err := ev.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		days   int
		period string
		count  int
	}{{90, "hour", 3}, {92, "day", 2}, {800, "month", 1}, {801, "month", 1}} {
		if err := compactTraffic(ev.db, start.AddDate(0, 0, tc.days)); err != nil {
			t.Fatal(err)
		}
		var rows []models.TrafficBucket
		if err := ev.db.Find(&rows).Error; err != nil || len(rows) != tc.count {
			t.Fatalf("day %d: %+v (%v)", tc.days, rows, err)
		}
		var up, down int64
		for _, row := range rows {
			if row.Period != tc.period {
				t.Fatalf("unexpected period: %s", row.Period)
			}
			up += row.Up
			down += row.Down
		}
		if up != 9 || down != 15 {
			t.Fatalf("day %d: %d/%d", tc.days, up, down)
		}
	}
}
