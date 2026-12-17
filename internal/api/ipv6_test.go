package api

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
)

func TestDetectedIPv6(t *testing.T) {
	if got := detectedIPv6("::1,fd00::1,192.0.2.1,2001:db8::1%eth0,bad,2001:0db8::2"); got != "2001:db8::2" {
		t.Fatal(got)
	}
}

func TestSecondaryIPv6(t *testing.T) {
	ev := newEnv(t)
	bridge := ev.addNode("10.0.0.1", protocol.RoleBridge)
	exit := ev.addNode("10.0.0.2", protocol.RoleExit)
	ev.syncAs(exit)
	ev.syncAs(bridge)
	if err := ev.db.Create(&models.User{ID: "u1", Name: "Test", Status: "active", SubToken: "test12345"}).Error; err != nil {
		t.Fatal(err)
	}
	admin := ev.adminToken()
	patch := func(ip, body string, status int) {
		t.Helper()
		r := ev.do("PATCH", "/api/nodes/"+ip, body, admin)
		if r.Code != status {
			t.Fatalf("patch %s: %d %s", body, r.Code, r.Body)
		}
	}
	links := func() string {
		t.Helper()
		r := ev.do("GET", "/sub/test12345?format=base64", "", nil)
		b, err := base64.StdEncoding.DecodeString(r.Body.String())
		if err != nil || r.Code != http.StatusOK {
			t.Fatalf("subscription: %d %v", r.Code, err)
		}
		return string(b)
	}
	original := links()
	for _, addr := range []string{"127.0.0.1", "::1", "::ffff:10.0.0.1", "fe80::1%eth0", "2001:db8::1/64", "[2001:db8::1]:443"} {
		patch("10.0.0.1", `{"ipv6":"`+addr+`"}`, 400)
	}
	patch("10.0.0.1", `{"ipv6":"2001:0db8::1"}`, 204)
	if links() != original {
		t.Fatal("address published without opt-in")
	}
	patch("10.0.0.2", `{"ipv6":"2001:db8::1"}`, 409)
	patch("10.0.0.2", `{"ipv6":"2001:db8::2","direct_family":"ipv6"}`, 204)
	if ev.syncAs(bridge).Exits[0].IPv6 != "" {
		t.Fatal("unexpected cascade change")
	}
	patch("10.0.0.1", `{"publish_ipv6":true,"cascade_ipv6":true}`, 204)
	if got := links(); !strings.HasPrefix(got, original+"\n") || strings.Count(got, "@[2001:db8::1]:443") != 2 || strings.Contains(got, "2001:db8::2") {
		t.Fatal("incorrect IPv6 variants")
	}
	if got := ev.syncAs(bridge).Exits[0]; got.IPv6 != "2001:db8::2" || got.Address != "10.0.0.2" {
		t.Fatalf("cascade: %+v", got)
	}
	if ev.syncAs(exit).DirectFamily != "ipv6" {
		t.Fatal("missing direct preference")
	}
	patch("10.0.0.1", `{"ipv6":""}`, 204)
	if links() != original {
		t.Fatal("IPv6 link survived removal")
	}
}

func TestIPv6SubscriptionHosts(t *testing.T) {
	n := models.Node{IP: "10.0.0.1", IPv6: "2001:db8::1", Domain: "vpn.example.org", SNI: "www.example.org", Hy2TrustedName: "vpn.example.org"}
	srv := subServer{Node: n, IPv6: true, MieruPorts: "40000-40001"}
	for _, link := range []string{mieruLink("u", srv), hy2Link("u", srv), vlessLink("u", srv)} {
		u, err := url.Parse(link)
		if err != nil || u.Hostname() != n.IPv6 {
			t.Fatalf("invalid host: %s", link)
		}
	}
	body, err := singboxConfig("u", "test", []subServer{srv}, true)
	if err != nil || !strings.Contains(string(body), `"2001:db8::1"`) {
		t.Fatalf("invalid sing-box IPv6: %s", body)
	}
}
