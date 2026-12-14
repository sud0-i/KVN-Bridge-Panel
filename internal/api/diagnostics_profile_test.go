package api

import (
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
)

func TestProfileProbeMatchesSubscription(t *testing.T) {
	node := models.Node{
		IP: "192.0.2.1", Type: protocol.RoleBridge, Domain: "edge.example.org", SNI: "edge.example.org",
		PubKey: "test-key", SID: "1122", XHTTPPath: "/tunnel", CDNDomain: "cdn.example.org",
	}
	routing := Routing{XHTTP: true, CDN: true}
	if got := probeProfiles(node, routing); !slices.Equal(got, []string{"vision", "xhttp", "cdn"}) {
		t.Fatalf("profiles: %v", got)
	}
	node.Type = protocol.RoleExit
	if got := probeProfiles(node, routing); !slices.Equal(got, []string{"cdn"}) {
		t.Fatalf("exit without direct links: %v", got)
	}
	const userID = "238e3a9d-b806-472c-b65a-f98179ffc382"
	for _, profile := range []string{"vision", "xhttp", "cdn"} {
		srv := subServer{Node: node, CDN: profile == "cdn"}
		if profile != "vision" {
			srv.XHTTPPath = node.XHTTPPath
		}
		link, err := url.Parse(vlessLink(userID, srv))
		if err != nil {
			t.Fatal(err)
		}
		out := profileProbeOutbound(node, userID, profile, srv.fingerprint())
		peer := out["settings"].(map[string]any)["vnext"].([]map[string]any)[0]
		account := peer["users"].([]map[string]any)[0]
		stream := out["streamSettings"].(map[string]any)
		q := link.Query()
		if peer["address"] != link.Hostname() || strconv.Itoa(peer["port"].(int)) != link.Port() || account["id"] != link.User.Username() ||
			stream["network"] != q.Get("type") || stream["security"] != q.Get("security") {
			t.Fatalf("%s: endpoint or transport differs from subscription", profile)
		}
		if profile != "vision" {
			xhttp := stream["xhttpSettings"].(map[string]any)
			if xhttp["path"] != q.Get("path") || xhttp["mode"] != q.Get("mode") {
				t.Fatalf("%s: XHTTP settings differ from subscription", profile)
			}
		} else if account["flow"] != q.Get("flow") {
			t.Fatal("Vision flow differs from subscription")
		}
	}
}
