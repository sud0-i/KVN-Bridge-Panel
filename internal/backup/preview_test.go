package backup

import (
	"testing"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
)

func TestRestorePlanKeepsLocalAndFlagsChangedRegistration(t *testing.T) {
	active := models.Node{IP: "192.0.2.1", Domain: "panel.example.org", LocalBridge: true}
	exit := models.Node{IP: "192.0.2.3", Domain: "new.example.org", TokenHash: "current"}
	old := models.Node{IP: "192.0.2.2", Domain: "backup.example.org", LocalBridge: true}
	oldExit := models.Node{IP: exit.IP, Domain: "old.example.org", TokenHash: "old"}
	plan := buildRestorePlan(RestorePlan{Users: 4}, []models.Node{active, exit}, []models.Node{old, oldExit})
	if !plan.HasCurrentBridge || len(plan.Nodes) != 2 || !plan.Nodes[0].KeptLocal || plan.Nodes[0].IP != active.IP ||
		len(plan.RemovedLocalIPs) != 1 || plan.RemovedLocalIPs[0] != old.IP ||
		!plan.Nodes[1].Rebind || plan.Nodes[1].PreviousDomain != exit.Domain || plan.Nodes[1].Domain != oldExit.Domain {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	plan = buildRestorePlan(RestorePlan{}, nil, []models.Node{old})
	if plan.HasCurrentBridge || len(plan.Nodes) != 1 || !plan.Nodes[0].Local || !plan.Nodes[0].Rebind {
		t.Fatalf("fresh panel should warn about the imported local bridge: %+v", plan)
	}
}
