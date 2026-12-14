package backup

import (
	"context"
	"slices"
	"strings"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"gorm.io/gorm"
)

type PlannedNode struct {
	IP             string `json:"ip"`
	Name           string `json:"name"`
	Role           string `json:"role"`
	Domain         string `json:"domain"`
	PreviousDomain string `json:"previous_domain,omitempty"`
	Local          bool   `json:"local"`
	KeptLocal      bool   `json:"kept_local"`
	Rebind         bool   `json:"rebind"`
}

type RestorePlan struct {
	Users            int64         `json:"users"`
	Nodes            []PlannedNode `json:"nodes"`
	RemovedLocalIPs  []string      `json:"removed_local_ips"`
	HasCurrentBridge bool          `json:"has_current_bridge"`
}

// InspectRestore validates the same tables as Restore and reports its effect
// without writing to either the backup or the live database.
func InspectRestore(ctx context.Context, database *gorm.DB, path string) (RestorePlan, error) {
	plan := RestorePlan{Nodes: []PlannedNode{}, RemovedLocalIPs: []string{}}
	err := withIncomingBackup(ctx, database, path, func(conn *gorm.DB, columns map[string]string) error {
		if err := conn.Raw("SELECT count(*) FROM incoming.users").Scan(&plan.Users).Error; err != nil {
			return err
		}
		var current, incoming []models.Node
		if err := conn.Find(&current).Error; err != nil {
			return err
		}
		if err := conn.Raw("SELECT " + columns["nodes"] + " FROM incoming.nodes ORDER BY ip").Scan(&incoming).Error; err != nil {
			return err
		}
		plan = buildRestorePlan(plan, current, incoming)
		return nil
	})
	return plan, err
}

func buildRestorePlan(plan RestorePlan, current, incoming []models.Node) RestorePlan {
	byIP := make(map[string]models.Node, len(current))
	previous := make(map[string]models.Node, len(incoming))
	for _, node := range current {
		byIP[node.IP] = node
		if node.IsLocalBridge() {
			plan.HasCurrentBridge = true
		}
	}
	for _, node := range incoming {
		previous[node.IP] = node
		local := node.IsLocalBridge()
		existing := byIP[node.IP]
		if plan.HasCurrentBridge && (local || existing.IsLocalBridge()) {
			if local && !existing.IsLocalBridge() {
				plan.RemovedLocalIPs = append(plan.RemovedLocalIPs, node.IP)
			}
			continue
		}
		entry := plannedNode(node)
		entry.Rebind = local || node.TokenHash == "" || (existing.IP != "" && node.TokenHash != existing.TokenHash)
		if existing.IP != "" && entry.Domain != restoreDomains(existing) {
			entry.PreviousDomain = restoreDomains(existing)
		}
		plan.Nodes = append(plan.Nodes, entry)
	}
	for _, node := range current {
		if node.IsLocalBridge() {
			entry := plannedNode(node)
			entry.KeptLocal = true
			if old, ok := previous[node.IP]; ok && entry.Domain != restoreDomains(old) {
				entry.PreviousDomain = restoreDomains(old)
			}
			plan.Nodes = append(plan.Nodes, entry)
		}
	}
	slices.SortFunc(plan.Nodes, func(a, b PlannedNode) int { return strings.Compare(a.IP, b.IP) })
	return plan
}

func plannedNode(node models.Node) PlannedNode {
	return PlannedNode{IP: node.IP, Name: node.Label, Role: node.Type, Domain: restoreDomains(node), Local: node.IsLocalBridge()}
}

func restoreDomains(node models.Node) string {
	var domains []string
	for _, domain := range []string{node.Domain, node.SelfStealDomain, node.CDNDomain} {
		if domain != "" && !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}
	return strings.Join(domains, ", ")
}
