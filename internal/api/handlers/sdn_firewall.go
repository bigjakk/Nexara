package handlers

import (
	"encoding/json"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A VNet's firewall: its rules and options, on /sdn/vnets/:vnet/firewall. The
// rule bodies, digest and 409/404 mapping are the cluster rule set's; the
// audit rows are filed as the other rule sets' are, firewall_rule and
// firewall_options under the scope vnet/<vnet>.

// vnetFirewallScope is the object id a VNet firewall's audit rows are filed under.
func vnetFirewallScope(vnet string) string { return "vnet/" + vnet }

// vnetFirewallOptionsStaleMessage is the 409 an options write answers when the
// options changed since the digest it carried was read.
const vnetFirewallOptionsStaleMessage = "This VNet's firewall options changed since they were loaded, so " +
	"nothing was changed. Reload them and try again."

// ListSDNVNetFirewallRules handles GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules.
func (h *NetworkHandler) ListSDNVNetFirewallRules(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	rules, err := pxClient.GetVNetFirewallRules(c.Context(), p.String("vnet"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, rules)
}

// CreateSDNVNetFirewallRule handles POST /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules.
func (h *NetworkHandler) CreateSDNVNetFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")
	req := firewallRuleFromParams(p)
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateVNetFirewallRule(c.Context(), vnet, req); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"vnet": vnet, "action": req.Action, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", vnetFirewallScope(vnet),
		"firewall_rule_created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNVNetFirewallRule handles PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules/:pos.
func (h *NetworkHandler) UpdateSDNVNetFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")
	pos := int(p.Int("pos"))
	req := firewallRuleUpdateFromParams(p)
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.UpdateVNetFirewallRule(c.Context(), vnet, pos, req, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}
	var audit map[string]any
	_ = json.Unmarshal(firewallRuleUpdateAudit(req, pos), &audit)
	audit["vnet"] = vnet
	details, _ := json.Marshal(audit)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", vnetFirewallScope(vnet),
		"firewall_rule_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNVNetFirewallRule handles DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules/:pos.
func (h *NetworkHandler) DeleteSDNVNetFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")
	pos := int(p.Int("pos"))
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteVNetFirewallRule(c.Context(), vnet, pos, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}
	details, _ := json.Marshal(map[string]any{"vnet": vnet, "position": pos})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", vnetFirewallScope(vnet),
		"firewall_rule_deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// GetSDNVNetFirewallOptions handles GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/options.
func (h *NetworkHandler) GetSDNVNetFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetVNetFirewallOptions(c.Context(), p.String("vnet"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(opts)
}

// SetSDNVNetFirewallOptions handles PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/options.
// Each option is sent only when the caller sent it, delete resets the ones it
// names (none of them also sent), and a stale digest is a 409.
func (h *NetworkHandler) SetSDNVNetFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")
	req := proxmox.VNetFirewallOptionsUpdate{
		Enable:          optIntPtr(p.OptInt("enable")),
		PolicyForward:   optStringPtr(p.OptString("policy_forward")),
		LogLevelForward: optStringPtr(p.OptString("log_level_forward")),
		Delete:          p.Strings("delete"),
	}
	req.Digest, _ = p.OptString("digest")
	set := map[string]string{}
	for key, sent := range map[string]bool{
		"enable": req.Enable != nil, "policy_forward": req.PolicyForward != nil,
		"log_level_forward": req.LogLevelForward != nil,
	} {
		if sent {
			set[key] = ""
		}
	}
	if err := refuseSentAndDeleted(set, req.Delete); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.SetVNetFirewallOptions(c.Context(), vnet, req); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, vnetFirewallOptionsStaleMessage, staleDigestPhrases, err)
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	fields := map[string]any{"vnet": vnet, "set": keys}
	if len(req.Delete) > 0 {
		cleared := slices.Clone(req.Delete)
		slices.Sort(cleared)
		fields["cleared"] = cleared
	}
	details, _ := json.Marshal(fields)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_options", vnetFirewallScope(vnet),
		"firewall_options_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
