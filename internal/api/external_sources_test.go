package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
)

const externalTestLink = "vless://238e3a9d-b806-472c-b65a-f98179ffc382@edge.example.org:443?security=tls&sni=edge.example.org&type=tcp#Test"

func TestParseExternalProfiles(t *testing.T) {
	raw := externalTestLink + "\n" + strings.Replace(externalTestLink, "#Test", "#Duplicate", 1) + "\n" +
		strings.Replace(externalTestLink, "edge.example.org:443", "127.0.0.1:443", 1) + "\n" +
		strings.Replace(externalTestLink, "type=tcp", "type=tcp&allowInsecure=true", 1)
	result, err := parseExternalProfiles([]byte(base64.RawStdEncoding.EncodeToString([]byte(raw))))
	if err != nil || len(result) != 1 || result[0].Name != "Test" || result[0].Healthy {
		t.Fatalf("profiles: %+v, %v", result, err)
	}
	for _, invalid := range []string{"<html>temporary error</html>", "happ://crypt/token"} {
		if _, err := parseExternalProfiles([]byte(invalid)); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	for _, invalid := range []string{"https://127.0.0.1/token", "https://[::ffff:127.0.0.1]/token", "https://169.254.169.254/", "http://example.org/token"} {
		if _, err := externalURL(invalid); err == nil {
			t.Errorf("accepted source %s", invalid)
		}
	}
}

func TestExternalSourcesAssignmentAndHealth(t *testing.T) {
	p := externalProfile{ID: "one", Link: externalTestLink, Healthy: true}
	list := []externalSource{{ID: "a", Selected: []string{p.ID}, Profiles: []externalProfile{p}}}
	if got := externalProfilesForUser(list, nil); len(got) != 0 {
		t.Fatal("source published by default")
	}
	if got := externalProfilesForUser(list, []string{"a"}); len(got) != 1 {
		t.Fatal("personal assignment missing")
	}
	list[0].All = true
	for _, ids := range [][]string{nil, {"a"}} {
		if got := externalProfilesForUser(list, ids); len(got) != 1 {
			t.Fatal("global and personal assignments did not resolve to one link")
		}
	}
	list[0].Profiles[0].Healthy = false
	if got := externalProfilesForUser(list, []string{"a"}); len(got) != 0 {
		t.Fatal("unhealthy server published")
	}
	recordExternalHealth(&list[0], p, true, time.Now())
	for i := 1; i <= 3; i++ {
		recordExternalHealth(&list[0], p, false, time.Now())
		if got := list[0].Profiles[0].Healthy; got != (i < 3) {
			t.Fatalf("healthy=%t after %d failures", got, i)
		}
	}
	recordExternalHealth(&list[0], p, true, time.Now())
	if len(externalProfilesForUser(list, nil)) != 1 {
		t.Fatal("recovered server did not return")
	}
}

func TestExternalSourcesAutomaticSelectionAndKeywordFilters(t *testing.T) {
	munich := externalProfile{ID: "de", Name: "Munich DE", Link: externalTestLink, Healthy: true}
	trial := externalProfile{ID: "trial", Name: "MUNICH Trial", Link: strings.Replace(externalTestLink, "edge.example.org", "trial.example.org", 1), Healthy: true}
	tokyo := externalProfile{ID: "jp", Name: "東京", Link: strings.Replace(externalTestLink, "edge.example.org", "tokyo.example.org", 1), Healthy: true}
	source := externalSource{ID: "a", All: true, Profiles: []externalProfile{munich, trial, tokyo}}
	if got := externalProfilesForUser([]externalSource{source}, nil); len(got) != 3 {
		t.Fatalf("empty manual selection: got %d profiles", len(got))
	}
	source.Allow, source.Deny = "MuNiCh,\n Tokyo ", "trial\n238e3a9d-b806"
	got := externalProfilesForUser([]externalSource{source}, nil)
	if len(got) != 2 || got[0].ID != "de" || got[1].ID != "jp" {
		t.Errorf("keyword filtering failed: %+v", got)
	}
	source.Selected = []string{"trial", "jp"}
	got = externalProfilesForUser([]externalSource{source}, nil)
	if len(got) != 1 || got[0].ID != "jp" {
		t.Errorf("explicit selection did not intersect filters: %+v", got)
	}
	source.Selected = []string{"missing"}
	if got := externalProfilesForUser([]externalSource{source}, nil); len(got) != 0 {
		t.Fatal("an absent manual selection enabled automatic publication")
	}
}

func TestExternalSourcesAPIAndSubscription(t *testing.T) {
	ev := newEnv(t)
	user := models.User{ID: "c6882bbb-4102-4167-948e-ad6a8da427eb", Name: "recipient", SubToken: "test-recipient-token", Status: "active"}
	other := models.User{ID: "9b8c2f78-0398-483b-aa18-c7109bb5e43c", Name: "other", SubToken: "test-other-token", Status: "active"}
	if err := ev.db.Create(&[]models.User{user, other}).Error; err != nil {
		t.Fatal(err)
	}
	root := "/api/external-sources"
	if got := ev.do(http.MethodGet, root, "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d", got.Code)
	}
	auth := ev.adminToken()
	created := ev.do(http.MethodPost, root, `{"name":"External","request":{"url":"https://source.example.org/secret-value","hwid":"private-hwid"}}`, auth)
	var view struct {
		ID  string `json:"id"`
		All bool   `json:"all"`
	}
	if created.Code != http.StatusOK || json.Unmarshal(created.Body.Bytes(), &view) != nil || view.ID == "" || view.All ||
		strings.Contains(created.Body.String(), "secret-value") || strings.Contains(created.Body.String(), "private-hwid") {
		t.Fatalf("create did not return a private source: %d %s", created.Code, created.Body)
	}
	err := ev.s.editExternalSources(func(list *[]externalSource) error {
		src := &(*list)[0]
		src.Selected = []string{"one"}
		src.Profiles = []externalProfile{{ID: "one", Name: "Test", Link: externalTestLink, Healthy: true}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assign := ev.do(http.MethodPut, "/api/users/"+user.ID+"/external-sources", `{"ids":["`+view.ID+`"]}`, auth)
	if assign.Code != http.StatusOK {
		t.Fatalf("assign: %d %s", assign.Code, assign.Body)
	}
	for _, tc := range []struct {
		token string
		want  bool
	}{{user.SubToken, true}, {other.SubToken, false}} {
		got := ev.do(http.MethodGet, "/sub/"+tc.token+"?format=base64", "", nil)
		decoded, err := base64.StdEncoding.DecodeString(got.Body.String())
		if got.Code != http.StatusOK || err != nil || strings.Contains(string(decoded), externalTestLink) != tc.want {
			t.Fatalf("wrong subscription output for assigned=%t: %d", tc.want, got.Code)
		}
	}
	got := ev.do(http.MethodGet, "/sub/"+user.SubToken+"?format=singbox", "", nil)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "edge.example.org") {
		t.Fatalf("assigned external server missing from sing-box output: %d", got.Code)
	}
	update := ev.do(http.MethodPut, root+"/"+view.ID, `{"name":"External","all":true,"selected":[],"deny_keywords":"test"}`, auth)
	if update.Code != http.StatusOK {
		t.Fatalf("update source filters: %d %s", update.Code, update.Body)
	}
	got = ev.do(http.MethodGet, "/sub/"+user.SubToken+"?format=base64", "", nil)
	if got.Code != http.StatusOK || got.Body.String() != "" {
		t.Fatalf("deny keyword did not hide the healthy profile: %d %s", got.Code, got.Body)
	}
}
