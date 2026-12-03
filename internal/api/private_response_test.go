package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
)

func TestSubscriptionResponseProtectsPrivateData(t *testing.T) {
	ev := newEnv(t)
	user := models.User{ID: "cb55c3b4-9c79-43c1-90c8-1ddb02c6273a", Name: "fixture-user", Status: "active", TrafficDown: 42}
	if err := ev.db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	ev.syncAs(ev.addNode("203.0.113.10", protocol.RoleBridge))

	for _, tt := range []struct {
		name        string
		method      string
		query       string
		headers     map[string]string
		contentType string
		body        bool
	}{
		{"browser", http.MethodGet, "", map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "text/html"}, "text/html", true},
		{"base64", http.MethodGet, "?format=base64", nil, "text/plain", true},
		{"sing-box", http.MethodGet, "?format=singbox", nil, "application/json", true},
		{"head", http.MethodHead, "?format=base64", nil, "text/plain", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := ev.do(tt.method, "/sub/"+user.SubToken+tt.query, "", tt.headers)
			if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), tt.contentType) ||
				(rec.Body.Len() > 0) != tt.body || !strings.Contains(rec.Header().Get("Subscription-Userinfo"), "download=42") {
				t.Fatalf("unexpected subscription response: %d, %v, %d bytes", rec.Code, rec.Header(), rec.Body.Len())
			}
			if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatalf("missing subscription privacy headers: %v", rec.Header())
			}
		})
	}
}

func TestBackupDownloadPreventsCaching(t *testing.T) {
	ev := newEnv(t)
	rec := ev.do(http.MethodGet, "/api/backup", "", ev.adminToken())
	if rec.Code != http.StatusOK || !bytes.HasPrefix(rec.Body.Bytes(), []byte("SQLite format 3\x00")) ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "kvn-backup-") {
		t.Fatalf("unexpected backup response: %d, %v, %d bytes", rec.Code, rec.Header(), rec.Body.Len())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("backup download permits caching: %v", rec.Header())
	}
}
