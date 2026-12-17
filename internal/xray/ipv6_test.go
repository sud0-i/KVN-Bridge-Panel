package xray

import (
	"testing"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
)

func TestIPv6DirectAndCascade(t *testing.T) {
	for family, want := range map[string]string{"ipv4": "UseIPv4v6", "ipv6": "UseIPv6v4", "": ""} {
		cfg := build(t, protocol.SyncResponse{Role: protocol.RoleBridge, DirectFamily: family, WarpTransit: true,
			Reality: protocol.Reality{SNI: "www.example.org"},
			Exits:   []protocol.Exit{{Address: "10.0.0.1", IPv6: "2001:db8::1"}}})
		seen := map[string]bool{}
		for _, raw := range cfg["outbounds"].([]any) {
			o := raw.(map[string]any)
			tag := o["tag"].(string)
			seen[tag] = true
			switch tag {
			case "direct":
				if want == "" {
					if o["streamSettings"] != nil {
						t.Fatal("changed default")
					}
				} else if o["streamSettings"].(map[string]any)["sockopt"].(map[string]any)["domainStrategy"] != want {
					t.Fatal(family)
				}
			case "exit-0", "warp-exit-0":
				addr := o["settings"].(map[string]any)["vnext"].([]any)[0].(map[string]any)["address"]
				if (tag == "exit-0" && addr != "2001:db8::1") || (tag == "warp-exit-0" && addr != "10.0.0.1") {
					t.Fatalf("%s: %v", tag, addr)
				}
			}
		}
		if !seen["direct"] || !seen["exit-0"] || !seen["warp-exit-0"] {
			t.Fatal(seen)
		}
	}
}
