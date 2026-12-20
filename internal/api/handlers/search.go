package handlers

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// The single route is declared in internal/api/registry_search.go, which
// states its Advisory permission and its one query parameter. The filtering
// below IS the authorization — see that declaration's Reason.

// SearchHandler handles global search endpoints.
type SearchHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewSearchHandler creates a new SearchHandler.
func NewSearchHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *SearchHandler {
	return &SearchHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

type searchResult struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Node        string `json:"node,omitempty"`
	Status      string `json:"status,omitempty"`
	RunState    string `json:"run_state,omitempty"`  // a running VM's halted QEMU state
	LockState   string `json:"lock_state,omitempty"` // its Proxmox lock; "suspended" when hibernated
	ClusterID   string `json:"cluster_id"`
	ClusterName string `json:"cluster_name"`
	VMID        int    `json:"vmid,omitempty"`
	Template    bool   `json:"template,omitempty"`
	// Server is a UPS's NUT server.
	Server string `json:"server,omitempty"`
}

// GlobalSearch handles GET /api/v1/search?q=...
//
// Results are filtered per-row against the caller's view:cluster permissions
// so users with cluster-scoped roles only see entries in clusters they have
// access to. UPS devices are added for a holder of global view:ups alone, so a
// caller with no clusters in scope receives those, or an empty list.
func (h *SearchHandler) GlobalSearch(c fiber.Ctx, p *apischema.Params) error {
	access, err := accessibleClusters(c, "view", "cluster")
	if err != nil {
		return err
	}

	query := strings.TrimSpace(p.String("q"))
	if query == "" || len(query) < 2 {
		return RespondItems(c, []searchResult{})
	}
	queryLower := strings.ToLower(query)

	var results []searchResult

	// Search VMs and containers from database.
	allVMs, err := h.queries.ListAllVMs(c.Context())
	if err == nil {
		// Build a node name cache.
		nodeNames := make(map[string]string)

		for _, vm := range allVMs {
			if !access.PermitsCluster(vm.ClusterID) {
				continue
			}
			nameLower := strings.ToLower(vm.Name)
			vmidStr := fmt.Sprintf("%d", vm.Vmid)
			// A guest's whole uid finds it, as Proxmox's search does; part of one
			// does not, so short terms never match a uid by chance
			// (pve-manager www/manager6/form/GlobalSearchField.js).
			uidMatch := vm.Uid != "" && queryLower == vm.Uid
			if strings.Contains(nameLower, queryLower) || strings.Contains(vmidStr, queryLower) || uidMatch {
				// Resolve node name lazily.
				nodeID := vm.NodeID.String()
				nodeName, ok := nodeNames[nodeID]
				if !ok {
					node, nodeErr := h.queries.GetNode(c.Context(), vm.NodeID)
					if nodeErr == nil {
						nodeName = node.Name
					}
					nodeNames[nodeID] = nodeName
				}

				resType := "vm"
				if vm.Type == "lxc" {
					resType = "ct"
				}
				results = append(results, searchResult{
					Type:        resType,
					ID:          vm.ID.String(),
					Name:        vm.Name,
					Node:        nodeName,
					Status:      vm.Status,
					RunState:    vm.RunState,
					LockState:   vm.LockState,
					ClusterID:   vm.ClusterID.String(),
					ClusterName: vm.ClusterName,
					VMID:        int(vm.Vmid),
					Template:    vm.Template,
				})
			}
			if len(results) > 100 {
				return RespondItems(c, results)
			}
		}
	}

	// Search nodes from database.
	clusters, err := h.queries.ListClusters(c.Context())
	if err == nil {
		for _, cluster := range clusters {
			if !access.PermitsCluster(cluster.ID) {
				continue
			}
			// Nodes.
			nodes, nodeErr := h.queries.ListNodesByCluster(c.Context(), cluster.ID)
			if nodeErr == nil {
				for _, node := range nodes {
					if strings.Contains(strings.ToLower(node.Name), queryLower) {
						results = append(results, searchResult{
							Type:        "node",
							ID:          node.ID.String(),
							Name:        node.Name,
							Status:      node.Status,
							ClusterID:   cluster.ID.String(),
							ClusterName: cluster.Name,
						})
					}
				}
			}

			// Storage pools.
			pools, poolErr := h.queries.ListStoragePoolsByCluster(c.Context(), cluster.ID)
			if poolErr == nil {
				// Deduplicate shared storage (same name appears on multiple nodes).
				seen := make(map[string]bool)
				for _, pool := range pools {
					dedupKey := cluster.ID.String() + ":" + pool.Storage
					if seen[dedupKey] {
						continue
					}
					seen[dedupKey] = true

					if strings.Contains(strings.ToLower(pool.Storage), queryLower) {
						// Resolve node name for context.
						node, nodeErr := h.queries.GetNode(c.Context(), pool.NodeID)
						nodeName := ""
						if nodeErr == nil {
							nodeName = node.Name
						}
						results = append(results, searchResult{
							Type:        "storage",
							ID:          pool.ID.String(),
							Name:        pool.Storage,
							Node:        nodeName,
							Status:      fmt.Sprintf("%s (%s)", pool.Type, pool.Content),
							ClusterID:   cluster.ID.String(),
							ClusterName: cluster.Name,
						})
					}
				}
			}

			if len(results) > 100 {
				break
			}
		}
	}

	// Search clusters themselves.
	for _, cluster := range clusters {
		if !access.PermitsCluster(cluster.ID) {
			continue
		}
		if strings.Contains(strings.ToLower(cluster.Name), queryLower) {
			results = append(results, searchResult{
				Type:        "cluster",
				ID:          cluster.ID.String(),
				Name:        cluster.Name,
				ClusterID:   cluster.ID.String(),
				ClusterName: cluster.Name,
			})
		}
	}

	// UPS devices, for a holder of global view:ups, as every UPS route is: a
	// NUT server belongs to no cluster. Matched on the UPS's name, description
	// and model, and its NUT server's name.
	if canUps, permErr := hasGlobalPerm(c, "view", "ups"); permErr == nil && canUps && len(results) <= 100 {
		if devices, devErr := h.queries.ListUpsDevices(c.Context()); devErr == nil {
			for _, d := range devices {
				if !upsMatches(queryLower, d) {
					continue
				}
				// No status: the stored state is the last one Nexara read, and the UPS
				// routes show "unknown" for one they cannot read now.
				results = append(results, searchResult{Type: "ups", ID: d.ID.String(), Name: d.UpsName,
					Server: d.ServerName})
				if len(results) > 100 {
					break
				}
			}
		}
	}

	if results == nil {
		results = []searchResult{}
	}

	return RespondItems(c, results)
}

// upsMatches reports whether a lowercased query is part of a UPS's name,
// description or model, or its NUT server's name.
func upsMatches(queryLower string, d db.ListUpsDevicesRow) bool {
	for _, field := range []string{d.UpsName, d.Description, d.Model, d.ServerName} {
		if strings.Contains(strings.ToLower(field), queryLower) {
			return true
		}
	}
	return false
}
