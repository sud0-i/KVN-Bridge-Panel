package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"golang.org/x/crypto/ssh"
)

func TestDiagnosticDNSCheckRejectsPrivateTargets(t *testing.T) {
	for _, tt := range []struct{ network, address string }{
		{"tcp4", "127.0.0.1:443"},
		{"tcp4", "100.100.100.200:443"},
		{"tcp6", "[::1]:443"},
		{"tcp6", "[fd00::1]:443"},
	} {
		got := checkNodeSiteOnNetwork(context.Background(), "site", "example.com", tt.address, tt.network)
		if got.OK || !strings.Contains(got.Result, "non-public DNS address") {
			t.Errorf("%s to %s: %+v", tt.network, tt.address, got)
		}
	}
}

func TestParseEgressAddress(t *testing.T) {
	for _, tt := range []struct {
		response string
		ipv4     bool
		want     string
	}{
		{" 198.51.100.8\n", true, "198.51.100.8"},
		{"2001:0db8::8\n", false, "2001:db8::8"},
		{"198.51.100.8", false, "invalid_egress_response"},
		{"2001:db8::8", true, "invalid_egress_response"},
		{"192.168.10.8", true, "invalid_egress_response"},
		{"::ffff:198.51.100.8", false, "invalid_egress_response"},
		{"<html>bad gateway</html>", false, "invalid_egress_response"},
	} {
		got := parseEgressAddress("egress", tt.response, tt.ipv4)
		if got.Name != "egress" || got.Result != tt.want || got.OK != (tt.want != "invalid_egress_response") {
			t.Errorf("%q IPv4=%t: %+v", tt.response, tt.ipv4, got)
		}
	}
}

func TestDirectEgressCheckOverSSH(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	server := newFakeSSHDWithExec(t, signer.PublicKey(), func(command string) (string, uint32) {
		switch command {
		case "curl -q --noproxy '*' --proto '=https' --fail --silent --max-time 4 --max-filesize 64 -4 'https://api.ipify.org/'":
			return "198.51.100.8\n", 0
		case "curl -q --noproxy '*' --proto '=https' --fail --silent --max-time 4 --max-filesize 64 -6 'https://api6.ipify.org/'":
			return "", 7
		default:
			return "", 127
		}
	})
	client, err := ssh.Dial("tcp", server.addr, &ssh.ClientConfig{
		User: "root", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if got := directEgressCheck(client, "egress_ipv4", egressCurl+"-4 'https://api.ipify.org/'", true); !got.OK || got.Result != "198.51.100.8" {
		t.Fatalf("IPv4 success: %+v", got)
	}
	if got := directEgressCheck(client, "egress_ipv6", egressCurl+"-6 'https://api6.ipify.org/'", false); got.OK || got.Result != "egress_connect" {
		t.Fatalf("IPv6 connection error: %+v", got)
	}
}

func TestNodeEgressDiagnosticsRequiresAdminAndPanelKey(t *testing.T) {
	ev := newEnv(t)
	const path = "/api/nodes/192.0.2.1/diagnostics/egress"
	if got := ev.do(http.MethodPost, path, "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous probe: got %d", got.Code)
	}
	if err := ev.s.db.Create(&models.Node{IP: "192.0.2.1", Type: "exit"}).Error; err != nil {
		t.Fatal(err)
	}
	got := ev.do(http.MethodPost, path, "", ev.adminToken())
	if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(got.Body.String()) != `{"error":"ssh_key"}` {
		t.Fatalf("probe without key: %d %s", got.Code, got.Body)
	}
}
