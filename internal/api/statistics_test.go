package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
)

func TestStatistics(t *testing.T) {
	ev := newEnv(t)
	const path = "/api/statistics"
	if r := ev.do("GET", path, "", nil); r.Code == http.StatusOK {
		t.Fatal("statistics must require admin access")
	}
	admin := ev.adminToken()
	hour := ev.now.Unix()
	rows := []models.TrafficBucket{
		{Period: "initial", UserID: "a", Down: 900},
		{Period: "hour", Start: hour, UserID: "a", NodeIP: "n1", Up: 1, Down: 2},
		{Period: "hour", Start: hour, UserID: "b", NodeIP: "n1", Up: 3, Down: 4},
		{Period: "hour", Start: hour, UserID: "a", NodeIP: "n2", Up: 5, Down: 6},
		{Period: "hour", Start: hour - 86400, UserID: "a", NodeIP: "n1", Down: 17},
		{Period: "day", Start: time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC).Unix(), UserID: "a", NodeIP: "n1", Down: 22},
		{Period: "month", Start: time.Date(2021, 9, 1, 0, 0, 0, 0, time.UTC).Unix(), UserID: "a", NodeIP: "n1", Down: 77},
	}
	if err := ev.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	get := func(query string) trafficReport {
		t.Helper()
		r := ev.do("GET", path+"?"+query, "", admin)
		var data trafficReport
		if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &data) != nil {
			t.Fatalf("%s: %d %s", query, r.Code, r.Body)
		}
		return data
	}
	week := get("period=week")
	if len(week.Series) != 2 || len(week.Users) != 2 || len(week.Nodes) != 2 || len(week.Activity) != 2 ||
		week.Summary["today"] != 21 || week.Summary["yesterday"] != 17 || week.Summary["week"] != 38 || week.Summary["month"] != 21 {
		t.Fatalf("week: %+v", week)
	}
	one := get("period=today&user=a&node=n1")
	if one.Step != "hour" || len(one.Series) != 1 || one.Series[0].Key != "1767268800" || one.Series[0].Up != 1 || one.Series[0].Down != 2 || one.Summary["week"] != 20 {
		t.Fatalf("filtered: %+v", one)
	}
	year := get("period=year")
	if year.Step != "month" || len(year.Series) != 3 || len(year.Activity) != 0 {
		t.Fatalf("year: %+v", year)
	}
	old := get("period=custom&from=2021-09-01&to=2021-09-30")
	if old.Step != "month" || len(old.Series) != 1 || old.Series[0].Down != 77 {
		t.Fatalf("archive: %+v", old)
	}
	for _, query := range []string{"period=bad", "period=custom&from=2021-09-12&to=2021-09-30", "period=custom&from=2026-01-03&to=2026-01-02"} {
		if r := ev.do("GET", path+"?"+query, "", admin); r.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", query, r.Code)
		}
	}
}
