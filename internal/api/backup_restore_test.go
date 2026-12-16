package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/backup"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
)

func TestRestoreBackupKeepsLocalBridgeAndLogin(t *testing.T) {
	live, old := newEnv(t), newEnv(t)
	live.s.cfg.BackupDir = t.TempDir()
	const currentIP = "203.0.113.40"
	const oldIP = "203.0.113.41"
	token := live.addNode(currentIP, "bridge")
	old.addNode(oldIP, "bridge")
	for _, row := range []struct {
		env *env
		ip  string
	}{
		{live, currentIP},
		{old, oldIP},
	} {
		if err := row.env.db.Model(&models.Node{}).Where("ip = ?", row.ip).Update("local_bridge", true).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := live.db.Create(&models.Setting{Key: "panel_channel", Value: "beta"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := old.db.Create(&models.Setting{Key: "panel_channel", Value: "stable"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := old.db.Create(&models.User{ID: "restored-user", Name: "Restored", SubToken: "restored-sub"}).Error; err != nil {
		t.Fatal(err)
	}
	history := models.TrafficBucket{Period: "hour", Start: old.now.Unix(), UserID: "restored-user", NodeIP: oldIP, Down: 123}
	if err := old.db.Create(&history).Error; err != nil {
		t.Fatal(err)
	}
	const exitIP = "203.0.113.42"
	old.addNode(exitIP, "exit")
	if err := old.db.Model(&models.Node{}).Where("ip = ?", exitIP).Update("pending_action", "reboot").Error; err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "old.sqlite")
	if err := backup.Snapshot(old.db, path); err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	auth := live.adminToken()
	if rec := live.do("POST", "/api/backup/preview", "invalid", auth); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid backup preview accepted: %d %s", rec.Code, rec.Body)
	}
	rec := live.do("POST", "/api/backup/preview", string(input), auth)
	var plan backup.RestorePlan
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &plan) != nil || !plan.HasCurrentBridge ||
		plan.Users != 1 || len(plan.Nodes) != 2 || !plan.Nodes[0].KeptLocal || plan.Nodes[0].IP != currentIP ||
		len(plan.RemovedLocalIPs) != 1 || plan.RemovedLocalIPs[0] != oldIP || strings.Contains(rec.Body.String(), "restored-sub") {
		t.Fatalf("unexpected plan: %d %s", rec.Code, rec.Body)
	}
	if entries, err := os.ReadDir(live.s.cfg.BackupDir); err != nil || len(entries) != 0 {
		t.Fatalf("preview created a safety copy: %v, %v", entries, err)
	}
	var before int64
	if err := live.db.Model(&models.User{}).Count(&before).Error; err != nil || before != 0 {
		t.Fatalf("preview changed the user table: %d, %v", before, err)
	}
	if rec := live.do("POST", "/api/backup/restore", "invalid", auth); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid backup accepted: %d %s", rec.Code, rec.Body)
	}
	if rec := live.do("POST", "/api/backup/restore", string(input), auth); rec.Code != http.StatusOK {
		t.Fatalf("restore failed: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.ReadDir(live.s.cfg.BackupDir); err != nil {
		t.Fatal(err)
	}
	copies, err := filepath.Glob(filepath.Join(live.s.cfg.BackupDir, "kvn-before-restore-*.sqlite"))
	if err != nil || len(copies) != 1 {
		t.Fatalf("previous backup: %v (%v)", copies, err)
	}
	if got := live.syncAs(token).PanelChannel; got != "beta" {
		t.Fatalf("local token or panel channel was not preserved: %q", got)
	}
	var nodes []models.Node
	if err := live.db.Order("ip").Find(&nodes).Error; err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].IP != currentIP || nodes[1].IP != exitIP || nodes[1].PendingAction != "" {
		t.Fatalf("unexpected restored nodes: %+v", nodes)
	}
	var restored models.TrafficBucket
	if err := live.db.First(&restored).Error; err != nil || restored != history {
		t.Fatalf("restored traffic: %+v (%v)", restored, err)
	}
	var found models.User
	if err := live.db.First(&found, "id = ?", "restored-user").Error; err != nil || found.SubToken != "restored-sub" {
		t.Fatalf("restored user: %s, %v", found.SubToken, err)
	}
	rec = live.do("GET", "/sub/restored-sub?format=base64", "", nil)
	body, err := base64.StdEncoding.DecodeString(rec.Body.String())
	if rec.Code != http.StatusOK || err != nil || !strings.Contains(string(body), currentIP) {
		t.Fatalf("previous subscription does not use the preserved local bridge: %d", rec.Code)
	}
}
