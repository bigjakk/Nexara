package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auditkey"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// The cluster-wide and per-guest firewall, the aliases, IP sets and security
// groups built on top of it, and the log. The declarations are
// registerFirewallEndpoints in internal/api/registry_firewall.go.

// firewallRuleMissingPhrases is the one die PVE's rule endpoints use for a
// position that is no longer there. Deliberately just the one: "no such alias"
// is a different object on a neighbouring endpoint and must keep its 502.
var firewallRuleMissingPhrases = []string{"no rule at position"}

// firewallAliasStaleMessage is the 409 an alias update answers when the alias
// list changed since the digest it carried was read.
const firewallAliasStaleMessage = "The firewall alias list changed since it was loaded, so nothing was " +
	"changed. Reload it and try again."

// firewallRuleStaleMessage is the 409 a rule update or delete answers when the
// digest it carried no longer matches the rule list. Nothing was changed: PVE
// compares the digest before it touches the list.
const firewallRuleStaleMessage = "The firewall rule list changed since it was loaded, so nothing was " +
	"changed — reload the list and try again."

// mapFirewallRuleError adds the two ways a positional rule write can find its
// view of the list stale, on top of mapProxmoxError. Both are plain 500 die()
// strings with no rejection map (pve-firewall src/PVE/API2/Firewall/Rules.pm,
// update_rule and delete_rule), which mapProxmoxError alone can only call a
// gateway failure. Neither is one: two operators with the same list open will
// do this to each other routinely.
//
//   - A digest mismatch — PVE::Tools::assert_if_modified's "detected modified
//     configuration" (staleDigestPhrases, acme.go) — is 409: the caller sent
//     the digest of the list it read, and the list has changed since. It fires
//     only when the request carried a digest, which the SPA always sends.
//   - "no rule at position N" is 404: the position is past the end of the
//     list. Without a digest this is the ONLY staleness PVE can report, and
//     with one it is still reachable when the list was unchanged and the
//     caller simply named a position that was never there.
//
// The digest is checked first, as Rules.pm does: assert_if_modified runs
// before the position check, so a stale request never reaches the 404.
func mapFirewallRuleError(err error) error {
	stale := mapProxmoxDieError(fiber.StatusConflict, firewallRuleStaleMessage, staleDigestPhrases, err)
	var fe *fiber.Error
	if errors.As(stale, &fe) && fe.Code == fiber.StatusConflict {
		return stale
	}
	return mapMissingObjectError("No firewall rule at that position — the list may be out of date",
		firewallRuleMissingPhrases, err)
}

// firewallRuleDigest reads the optional list digest a rule update or delete
// forwards to Proxmox (see firewallRuleDigestParam in
// internal/api/registry_firewall.go). Absent and empty are the same request —
// PVE's assert_if_modified skips the check unless both digests are non-empty —
// and the client omits the key for either, so the "supplied" half of OptString
// has nothing to decide here.
func firewallRuleDigest(p *apischema.Params) string {
	digest, _ := p.OptString("digest")
	return digest
}

// firewallRuleFromParams reads the rule body in the shape the
// Proxmox client takes. Four route pairs declare it — the node, cluster,
// guest and security-group rule sets — through firewallRuleBody in
// internal/api/registry_firewall.go.
//
// Every key is read with a string literal so that
// registry_paramkey_guard_test.go can check it against each route's own
// schema — the reason internal/api/handlers/params.go takes values rather
// than keys everywhere else.
func firewallRuleFromParams(p *apischema.Params) proxmox.FirewallRuleParams {
	return proxmox.FirewallRuleParams{
		Type:     p.String("type"),
		Action:   p.String("action"),
		Source:   p.String("source"),
		Dest:     p.String("dest"),
		Sport:    p.String("sport"),
		Dport:    p.String("dport"),
		Proto:    p.String("proto"),
		Enable:   int(p.Int("enable")),
		Comment:  p.String("comment"),
		Macro:    p.String("macro"),
		Log:      p.String("log"),
		Iface:    p.String("iface"),
		IcmpType: p.String("icmp-type"),
	}
}

// firewallRuleUpdateFromParams reads a rule update's body. Unlike the create
// body, a field the caller left out stays nil (not sent to Proxmox, so the rule
// keeps it) and one sent as "" is non-nil (cleared). See proxmox.FirewallRuleUpdate.
func firewallRuleUpdateFromParams(p *apischema.Params) proxmox.FirewallRuleUpdate {
	req := proxmox.FirewallRuleUpdate{
		Type:     optStringPtr(p.OptString("type")),
		Action:   optStringPtr(p.OptString("action")),
		Source:   optStringPtr(p.OptString("source")),
		Dest:     optStringPtr(p.OptString("dest")),
		Sport:    optStringPtr(p.OptString("sport")),
		Dport:    optStringPtr(p.OptString("dport")),
		Proto:    optStringPtr(p.OptString("proto")),
		Enable:   optIntPtr(p.OptInt("enable")),
		Comment:  optStringPtr(p.OptString("comment")),
		Macro:    optStringPtr(p.OptString("macro")),
		Log:      optStringPtr(p.OptString("log")),
		Iface:    optStringPtr(p.OptString("iface")),
		IcmpType: optStringPtr(p.OptString("icmp-type")),
		MoveTo:   optIntPtr(p.OptInt("moveto")),
	}
	// Proxmox moves only when moveto differs from pos; equal, it applies the
	// other fields (Rules.pm), so the no-op move must not drop them here.
	if req.MoveTo != nil && *req.MoveTo == int(p.Int("pos")) {
		req.MoveTo = nil
	}
	return req
}

// firewallRuleUpdateAudit renders an update for the audit log: the fields it
// sent with their values, and the names it cleared. The comment, as in
// firewallRuleAudit, is recorded only as comment_set (whether it now has one).
// A move is {position, moveto}: Proxmox ignores the rest of such a request.
func firewallRuleUpdateAudit(rule proxmox.FirewallRuleUpdate, pos int) []byte {
	fields := map[string]any{"position": pos}
	if rule.MoveTo != nil {
		fields["moveto"] = *rule.MoveTo
		details, _ := json.Marshal(fields)
		return details
	}
	var cleared []string
	for key, v := range map[string]*string{
		"type": rule.Type, "action": rule.Action, "source": rule.Source, "dest": rule.Dest,
		"sport": rule.Sport, "dport": rule.Dport, "proto": rule.Proto, "macro": rule.Macro,
		"log": rule.Log, "iface": rule.Iface, "icmp-type": rule.IcmpType,
	} {
		switch {
		case v == nil:
		case *v == "" && key != "type" && key != "action":
			cleared = append(cleared, key)
		case *v != "":
			fields[key] = *v
		}
	}
	if rule.Comment != nil {
		fields["comment_set"] = *rule.Comment != ""
	}
	if rule.Enable != nil {
		fields["enable"] = *rule.Enable
	}
	if len(cleared) > 0 {
		slices.Sort(cleared)
		fields["cleared"] = cleared
	}
	details, _ := json.Marshal(fields)
	return details
}

// firewallRuleAudit renders a rule CREATE for the audit log.
//
// Only the node create uses it, even though it lives here with the rule body
// it renders. The cluster, guest and security-group creates deliberately keep
// the narrower {action, type} payloads they recorded before this migration:
// widening them would make a row written today incomparable with one written
// last week. Updates use firewallRuleUpdateAudit.
//
// It exists rather than marshalling the proxmox.FirewallRuleParams value
// directly because that type carries `omitempty` on eight of its twelve
// fields, while the request struct it replaced carried none. Marshalling
// the params value would silently drop source, dest, sport, dport, proto,
// comment, macro, log and iface from the audit row whenever they are
// empty — so a row recorded after this migration would not be comparable
// with one recorded before it, and on an UPDATE "the caller cleared dport"
// would become indistinguishable from "the caller never sent it".
//
// pos is the rule's position when the edit named one: it is in the row
// beside the rule, where it reads as of that moment.
func firewallRuleAudit(rule proxmox.FirewallRuleParams, pos *int) []byte {
	fields := map[string]any{
		"type":   rule.Type,
		"action": rule.Action,
		"source": rule.Source,
		"dest":   rule.Dest,
		"sport":  rule.Sport,
		"dport":  rule.Dport,
		"proto":  rule.Proto,
		"enable": rule.Enable,
		"macro":  rule.Macro,
		"log":    rule.Log,
		"iface":  rule.Iface,
	}
	if rule.IcmpType != "" {
		fields["icmp-type"] = rule.IcmpType
	}
	// Whether the rule has a comment, never its text: a Viewer reads this row.
	fields["comment_set"] = rule.Comment != ""
	if pos != nil {
		fields["position"] = *pos
	}
	details, _ := json.Marshal(fields)
	return details
}

// --- Cluster Firewall Endpoints ---
//
// A firewall rule has no id of its own: its position is its only address, and
// it moves with every insert and delete above it. So a rule's audit row files
// under the rule SET it belongs to — resource_type firewall_rule, resource_id
// the scope ("cluster", or "vm/<vmid>" for a guest) — with the position in the
// details, where it reads as of that moment. A key built on the position would
// give one rule a different identity after each change to its neighbours.

// ListClusterFirewallRules handles GET /api/v1/clusters/:cluster_id/firewall/rules.
func (h *NetworkHandler) ListClusterFirewallRules(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	rules, err := pxClient.GetClusterFirewallRules(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, rules)
}

// CreateClusterFirewallRule handles POST /api/v1/clusters/:cluster_id/firewall/rules.
func (h *NetworkHandler) CreateClusterFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// type and action are REQUIRED and non-empty by the schema on this route
	// (firewallRuleBody's create spelling) and optional on the update one,
	// which is the split the handlers already had — including their refusal
	// of an empty value, which is what the declared MinLength restates.
	req := firewallRuleFromParams(p)

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.CreateClusterFirewallRule(c.Context(), req); err != nil {
		return mapProxmoxError(err)
	}

	details, _ := json.Marshal(map[string]string{"action": req.Action, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", "cluster", "firewall_rule_created", details)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateClusterFirewallRule handles PUT /api/v1/clusters/:cluster_id/firewall/rules/:pos.
func (h *NetworkHandler) UpdateClusterFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// The schema declares :pos as a non-negative integer, so "abc" and "-1"
	// are both a 400 that names the parameter before this runs. The
	// hand-rolled Atoi caught the first and never the second.
	pos := int(p.Int("pos"))
	req := firewallRuleUpdateFromParams(p)

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.UpdateClusterFirewallRule(c.Context(), pos, req, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}

	details := firewallRuleUpdateAudit(req, pos)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", "cluster", "firewall_rule_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteClusterFirewallRule handles DELETE /api/v1/clusters/:cluster_id/firewall/rules/:pos.
func (h *NetworkHandler) DeleteClusterFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pos := int(p.Int("pos"))

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteClusterFirewallRule(c.Context(), pos, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}

	details, _ := json.Marshal(map[string]interface{}{"position": pos})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", "cluster", "firewall_rule_deleted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// --- Guest (VM and container) Firewall Endpoints ---
//
// These routes serve BOTH guest kinds: :vm_id is a Proxmox VMID, and a VMID
// names a VM or a container. Proxmox keeps the two firewalls under separate
// trees (/nodes/{node}/qemu/{vmid}/firewall and /nodes/{node}/lxc/{vmid}/
// firewall), so the handler hands the client the guest's type from its vms
// row alongside its node — see proxmox.guestFirewallRulesPath for the
// upstream citation and for why an unknown type is refused, not defaulted.

// resolveGuest looks up the node a guest runs on and its Proxmox type
// ("qemu" or "lxc", the vms row's type column) in the database.
//
// The lookup is CLUSTER-SCOPED — GetVMByClusterAndVmid takes the cluster the
// route's path named — so a VMID that exists on some other cluster is a 404
// here rather than a read of another cluster's guest.
func (h *NetworkHandler) resolveGuest(c fiber.Ctx, clusterID uuid.UUID, vmid int32) (node, guestType string, err error) {
	vm, err := h.queries.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{
		ClusterID: clusterID,
		Vmid:      vmid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", fiber.NewError(fiber.StatusNotFound, "Guest not found")
		}
		return "", "", fiber.NewError(fiber.StatusInternalServerError, "Failed to look up guest")
	}

	n, err := h.queries.GetNode(c.Context(), vm.NodeID)
	if err != nil {
		return "", "", fiber.NewError(fiber.StatusInternalServerError, "Failed to look up node")
	}

	return n.Name, vm.Type, nil
}

// ListVMFirewallRules handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/rules.
func (h *NetworkHandler) ListVMFirewallRules(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// :vm_id is the PROXMOX VMID on this route, not Nexara's row uuid — see
	// firewallVMIDParam in internal/api/registry_firewall.go. The schema
	// declares it as a bounded integer, so the hand-rolled Atoi is gone.
	vmid := int(p.Int("vm_id"))

	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	rules, err := pxClient.GetVMFirewallRules(c.Context(), nodeName, guestType, vmid)
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, rules)
}

// CreateVMFirewallRule handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/rules.
func (h *NetworkHandler) CreateVMFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	req := firewallRuleFromParams(p)

	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.CreateVMFirewallRule(c.Context(), nodeName, guestType, vmid, req); err != nil {
		return mapProxmoxError(err)
	}

	details, _ := json.Marshal(map[string]interface{}{"vmid": vmid, "guest_type": guestType, "node": nodeName, "action": req.Action, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", fmt.Sprintf("vm/%d", vmid), "firewall_rule_created", details)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateVMFirewallRule handles PUT /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/rules/:pos.
func (h *NetworkHandler) UpdateVMFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	pos := int(p.Int("pos"))
	req := firewallRuleUpdateFromParams(p)

	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.UpdateVMFirewallRule(c.Context(), nodeName, guestType, vmid, pos, req, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}

	var audit map[string]any
	_ = json.Unmarshal(firewallRuleUpdateAudit(req, pos), &audit)
	audit["vmid"], audit["guest_type"], audit["node"] = vmid, guestType, nodeName
	details, _ := json.Marshal(audit)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", fmt.Sprintf("vm/%d", vmid), "firewall_rule_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteVMFirewallRule handles DELETE /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/rules/:pos.
func (h *NetworkHandler) DeleteVMFirewallRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	pos := int(p.Int("pos"))

	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteVMFirewallRule(c.Context(), nodeName, guestType, vmid, pos, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}

	details, _ := json.Marshal(map[string]interface{}{"vmid": vmid, "guest_type": guestType, "node": nodeName, "position": pos})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_rule", fmt.Sprintf("vm/%d", vmid), "firewall_rule_deleted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// --- Firewall Options Endpoints ---

// GetFirewallOptions handles GET /api/v1/clusters/:cluster_id/firewall/options.
func (h *NetworkHandler) GetFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	opts, err := pxClient.GetClusterFirewallOptions(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}

	return c.JSON(opts)
}

// firewallOptionsStaleMessage is the 409 a cluster options write answers when
// the options changed since the digest it carried was read.
const firewallOptionsStaleMessage = "The cluster firewall options changed since they were loaded, so " +
	"nothing was changed. Reload them and try again."

// SetFirewallOptions handles PUT /api/v1/clusters/:cluster_id/firewall/options.
func (h *NetworkHandler) SetFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// An empty policy or log rate limit is not sent, as the declaration says:
	// Proxmox would refuse the one and write the other as a line it cannot parse.
	nonEmpty := func(key string) *string {
		v, _ := p.OptString(key)
		return optStringPtr(v, v != "")
	}
	digest, _ := p.OptString("digest")
	req := proxmox.ClusterFirewallOptionsUpdate{
		// A POINTER, and the OptInt read is what keeps it one: the options
		// card sends {"policy_in": "DROP"} with no enable at all, and a plain
		// read would turn that into enable=0 — silently disabling the
		// cluster firewall on a policy change.
		Enable:        optIntPtr(p.OptInt("enable")),
		Ebtables:      optIntPtr(p.OptInt("ebtables")),
		PolicyIn:      nonEmpty("policy_in"),
		PolicyOut:     nonEmpty("policy_out"),
		PolicyForward: nonEmpty("policy_forward"),
		LogRatelimit:  nonEmpty("log_ratelimit"),
		Delete:        p.Strings("delete"),
		Digest:        digest,
	}

	if err := refuseSentAndDeleted(sentOptionKeys(req), req.Delete); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	// The options card sends its whole form, so the row records only what the
	// write moved, read before and after it as the observer reads the options.
	read := readBefore(c.Context(), pxClient)
	before := read(proxmox.ObserveFirewall("options"))
	if err := pxClient.SetClusterFirewallOptions(c.Context(), req); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, firewallOptionsStaleMessage, staleDigestPhrases, err)
	}
	moved, ok := movedFields(before, read(proxmox.ObserveFirewall("options")), pvefield.FirewallOptions)
	// Each option sent by its value, and each one reset as null: the observer's
	// keys rule names an option by its key, a reset one included.
	set := map[string]any{}
	for _, key := range req.Delete {
		set[key] = nil
	}
	var sent map[string]any
	fields, _ := json.Marshal(req)
	_ = json.Unmarshal(fields, &sent)
	delete(sent, "delete")
	delete(sent, "digest")
	maps.Copy(set, sent)
	details, _ := json.Marshal(keepMoved(map[string]any{}, set, moved, ok))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_options", "cluster", "firewall_options_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// --- What a rule editor offers ---

// ListFirewallRefs handles GET /api/v1/clusters/:cluster_id/firewall/refs.
func (h *NetworkHandler) ListFirewallRefs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	refType, _ := p.OptString("type")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	refs, err := pxClient.GetClusterFirewallRefs(c.Context(), refType)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, refs)
}

// ListFirewallMacros handles GET /api/v1/clusters/:cluster_id/firewall/macros.
func (h *NetworkHandler) ListFirewallMacros(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	macros, err := pxClient.GetFirewallMacros(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, macros)
}

// --- Firewall Aliases ---

// listFirewallAliases is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// ListFirewallAliases handles GET /api/v1/clusters/:cluster_id/firewall/aliases.
func (h *NetworkHandler) listFirewallAliases(c fiber.Ctx, t fwSetTarget) error {
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	aliases, err := pxClient.GetFirewallAliasesIn(c.Context(), t.scope)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, aliases)
}

// createFirewallAlias is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// CreateFirewallAlias handles POST /api/v1/clusters/:cluster_id/firewall/aliases.
func (h *NetworkHandler) createFirewallAlias(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	// name and cidr are both required by the schema, which is the pair the
	// handler refused an empty value for. `rename` is not declared on this
	// route because CreateFirewallAlias never read it.
	req := proxmox.FirewallAliasParams{
		Name:    p.String("name"),
		CIDR:    p.String("cidr"),
		Comment: p.String("comment"),
	}
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateFirewallAliasIn(c.Context(), t.scope, req); err != nil {
		return mapDuplicateNameError("A firewall alias with that name already exists", err)
	}
	details, _ := json.Marshal(map[string]string{"name": req.Name, "cidr": req.CIDR})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_alias", auditkey.InGuest(t.vmid, auditkey.FirewallName(req.Name)), "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// updateFirewallAlias is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// UpdateFirewallAlias handles PUT /api/v1/clusters/:cluster_id/firewall/aliases/:name.
func (h *NetworkHandler) updateFirewallAlias(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	// No Name here: the alias being changed comes from the PATH, and the
	// schema declares no body field for it — so a body that named a
	// different alias, which used to be silently dropped, is now a 400.
	// cidr and comment are pointers so a comment sent as "" clears it. Before
	// pve-firewall 6.0.7 Proxmox requires cidr and drops an omitted comment, so
	// an omitted one is filled from the alias as it stands, and the write
	// carries that read's digest (or the caller's) so a change in between is
	// refused rather than overwritten.
	digest, _ := p.OptString("digest")
	req := proxmox.FirewallAliasUpdate{
		CIDR:    optStringPtr(p.OptString("cidr")),
		Comment: optStringPtr(p.OptString("comment")),
		Rename:  p.String("rename"),
		Digest:  digest,
	}
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	// Read through the LIST: it is the only read that carries the digest
	// update_alias compares (the by-name read has none), and PVE keys aliases
	// by their lower-cased name.
	aliases, err := pxClient.GetFirewallAliasesIn(c.Context(), t.scope)
	if err != nil {
		return mapProxmoxError(err)
	}
	i := slices.IndexFunc(aliases, func(a proxmox.FirewallAlias) bool { return strings.EqualFold(a.Name, name) })
	if i < 0 {
		return mapProxmoxError(fmt.Errorf("firewall alias %s: %w", name, proxmox.ErrNotFound))
	}
	current := aliases[i]
	if current.CIDR == "" {
		// A read with no address is not the alias; writing from it would clear
		// its comment, so nothing is written.
		return fiber.NewError(fiber.StatusBadGateway, "Proxmox returned the alias without an address; nothing was changed")
	}
	send := req
	if send.CIDR == nil {
		send.CIDR = &current.CIDR
	}
	if send.Comment == nil {
		send.Comment = &current.Comment
	}
	if send.Digest == "" {
		send.Digest = current.Digest
	}
	if err := pxClient.UpdateFirewallAliasIn(c.Context(), t.scope, name, send); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, firewallAliasStaleMessage, staleDigestPhrases, err)
	}
	// A rename moves the alias to another key, so the row names where it went:
	// without it the old name's History ends there and the new name's begins
	// with no link between them.
	detailMap := map[string]any{"name": name, "fields": auditFieldNames(req)}
	if req.Rename != "" {
		detailMap["rename"] = auditkey.InGuest(t.vmid, auditkey.FirewallName(req.Rename))
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_alias", auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// deleteFirewallAlias is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// DeleteFirewallAlias handles DELETE /api/v1/clusters/:cluster_id/firewall/aliases/:name.
func (h *NetworkHandler) deleteFirewallAlias(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	digest, _ := p.OptString("digest")
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteFirewallAliasIn(c.Context(), t.scope, name, digest); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, firewallAliasStaleMessage, staleDigestPhrases, err)
	}
	details, _ := json.Marshal(map[string]string{"name": name})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_alias", auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- Firewall IP Sets ---

// listFirewallIPSets is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// ListFirewallIPSets handles GET /api/v1/clusters/:cluster_id/firewall/ipset.
func (h *NetworkHandler) listFirewallIPSets(c fiber.Ctx, t fwSetTarget) error {
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	sets, err := pxClient.GetFirewallIPSetsIn(c.Context(), t.scope)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, sets)
}

// createFirewallIPSet is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// CreateFirewallIPSet handles POST /api/v1/clusters/:cluster_id/firewall/ipset.
func (h *NetworkHandler) createFirewallIPSet(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name, comment := p.String("name"), p.String("comment")
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateFirewallIPSetIn(c.Context(), t.scope, name, comment); err != nil {
		return mapDuplicateNameError("An IP set with that name already exists", err)
	}
	details, _ := json.Marshal(map[string]string{"name": name})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_ipset", auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// firewallIPSetStaleMessage is the 409 an IP set or entry edit answers when
// the set changed since the digest it carried was read.
const firewallIPSetStaleMessage = "The IP set changed since it was loaded, so nothing was changed. " +
	"Reload it and try again."

// updateFirewallIPSet is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// UpdateFirewallIPSet handles PUT /api/v1/clusters/:cluster_id/firewall/ipset/:name.
func (h *NetworkHandler) updateFirewallIPSet(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	digest, _ := p.OptString("digest")
	req := proxmox.FirewallIPSetUpdate{
		Rename:  p.String("rename"),
		Comment: optStringPtr(p.OptString("comment")),
		Digest:  digest,
	}
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.UpdateFirewallIPSetIn(c.Context(), t.scope, name, req); err != nil {
		if proxmox.IsAlreadyExistsError(err) {
			return fiber.NewError(fiber.StatusConflict, "An IP set with that name already exists")
		}
		return mapProxmoxDieError(fiber.StatusConflict, firewallIPSetStaleMessage, staleDigestPhrases, err)
	}
	// As an alias's: a rename is filed under the old name, naming the new.
	detailMap := map[string]any{"name": name, "fields": auditFieldNames(req)}
	if req.Rename != "" && auditkey.FirewallName(req.Rename) != auditkey.FirewallName(name) {
		detailMap["rename"] = auditkey.InGuest(t.vmid, auditkey.FirewallName(req.Rename))
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_ipset", auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// deleteFirewallIPSet is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// DeleteFirewallIPSet handles DELETE /api/v1/clusters/:cluster_id/firewall/ipset/:name.
func (h *NetworkHandler) deleteFirewallIPSet(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	force, _ := p.OptBool("force")
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteFirewallIPSetIn(c.Context(), t.scope, name, force); err != nil {
		// delete_ipset dies "IPSet '<name>' is not empty" as a plain 500; the caller
		// can resolve it (empty the set or send force), so it is a 409, not a 502.
		return mapProxmoxDieError(fiber.StatusConflict,
			"The IP set is not empty: remove its entries first.",
			[]string{"is not empty"}, err)
	}
	detailMap := map[string]any{"name": name}
	if force {
		// Its entries went with it.
		detailMap["force"] = true
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_ipset", auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// listFirewallIPSetEntries is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// ListFirewallIPSetEntries handles GET /api/v1/clusters/:cluster_id/firewall/ipset/:name/entries.
func (h *NetworkHandler) listFirewallIPSetEntries(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	entries, err := pxClient.GetFirewallIPSetEntriesIn(c.Context(), t.scope, name)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, entries)
}

// addFirewallIPSetEntry is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// AddFirewallIPSetEntry handles POST /api/v1/clusters/:cluster_id/firewall/ipset/:name/entries.
func (h *NetworkHandler) addFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	req := proxmox.FirewallIPSetEntryParams{
		CIDR: p.String("cidr"),
		// A POINTER: the key is sent only when the caller chose, so
		// "omitted" and "0" stay different requests.
		NoMatch: optIntPtr(p.OptInt("nomatch")),
		Comment: p.String("comment"),
	}
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.AddFirewallIPSetEntryIn(c.Context(), t.scope, name, req); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]string{"set": auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "cidr": req.CIDR})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_ipset_entry", auditkey.InGuest(t.vmid, auditkey.IPSetEntry(name, req.CIDR)), "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// updateFirewallIPSetEntry is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// UpdateFirewallIPSetEntry handles PUT /api/v1/clusters/:cluster_id/firewall/ipset/:name/entries/:cidr.
// Proxmox's update_ip replaces both nomatch and comment, so the entry is read
// first and what the caller left out is sent as it stands: a comment edit
// keeps an exclusion an exclusion.
func (h *NetworkHandler) updateFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	// Decoded as the delete decodes it: the slash of a CIDR arrives escaped.
	cidr, err := accessParam(p.String("cidr"), "IP set entry")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	entries, err := pxClient.GetFirewallIPSetEntriesIn(c.Context(), t.scope, name)
	if err != nil {
		return mapProxmoxError(err)
	}
	i := slices.IndexFunc(entries, func(e proxmox.FirewallIPSetEntry) bool { return e.CIDR == cidr })
	if i < 0 {
		return mapProxmoxError(fmt.Errorf("IP set %s entry %s: %w", name, cidr, proxmox.ErrNotFound))
	}
	current := entries[i]
	req := proxmox.FirewallIPSetEntryUpdate{NoMatch: current.NoMatch != 0, Comment: current.Comment, Digest: current.Digest}
	if nomatch, ok := p.OptInt("nomatch"); ok {
		req.NoMatch = nomatch == 1
	}
	if comment, ok := p.OptString("comment"); ok {
		req.Comment = comment
	}
	if digest, _ := p.OptString("digest"); digest != "" {
		req.Digest = digest
	}
	if err := pxClient.UpdateFirewallIPSetEntryIn(c.Context(), t.scope, name, cidr, req); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, firewallIPSetStaleMessage, staleDigestPhrases, err)
	}
	details, _ := json.Marshal(map[string]any{
		"set": auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "cidr": cidr, "nomatch": req.NoMatch, "comment_set": req.Comment != "",
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_ipset_entry", auditkey.InGuest(t.vmid, auditkey.IPSetListed(name, cidr)), "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// deleteFirewallIPSetEntry is the one body behind the cluster's route and a guest's (firewall_guest_sets.go).
// DeleteFirewallIPSetEntry handles DELETE /api/v1/clusters/:cluster_id/firewall/ipset/:name/entries/:cidr.
func (h *NetworkHandler) deleteFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params, t fwSetTarget) error {
	name := p.String("name")
	// An entry id is a CIDR, so a correct client percent-encodes its slash and
	// Fiber hands back exactly that: "192.0.2.0%2F24". Decoding is what makes
	// the entry Proxmox receives the entry the caller meant — without it
	// DeleteFirewallIPSetEntry escapes the "%" a second time and the request
	// addresses an entry literally named "192.0.2.0%2F24", which is why no
	// CIDR entry could be removed through this route at all. The set NAME is
	// not decoded because its declared rule (pve-object-id) admits no escape.
	cidr, err := accessParam(p.String("cidr"), "IP set entry")
	if err != nil {
		return err
	}
	digest, _ := p.OptString("digest")
	pxClient, err := h.createProxmoxClient(c, t.clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteFirewallIPSetEntryIn(c.Context(), t.scope, name, cidr, digest); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, firewallIPSetStaleMessage, staleDigestPhrases, err)
	}
	details, _ := json.Marshal(map[string]string{"set": auditkey.InGuest(t.vmid, auditkey.FirewallName(name)), "cidr": cidr})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(t.clusterID), "firewall_ipset_entry", auditkey.InGuest(t.vmid, auditkey.IPSetListed(name, cidr)), "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- Firewall Security Groups ---

// ListSecurityGroups handles GET /api/v1/clusters/:cluster_id/firewall/groups.
func (h *NetworkHandler) ListSecurityGroups(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	groups, err := pxClient.GetFirewallSecurityGroups(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, groups)
}

// CreateSecurityGroup handles POST /api/v1/clusters/:cluster_id/firewall/groups.
func (h *NetworkHandler) CreateSecurityGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.FirewallSecurityGroupParams{
		Group:   p.String("group"),
		Comment: p.String("comment"),
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateFirewallSecurityGroup(c.Context(), req); err != nil {
		return mapDuplicateNameError("A security group with that name already exists", err)
	}
	details, _ := json.Marshal(map[string]string{"group": req.Group})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_security_group", auditkey.FirewallName(req.Group), "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// firewallGroupStaleMessage is the 409 a security group edit answers when the
// group list changed since the digest it carried was read.
const firewallGroupStaleMessage = "The security group list changed since it was loaded, so nothing was " +
	"changed. Reload it and try again."

// UpdateSecurityGroup handles PUT /api/v1/clusters/:cluster_id/firewall/groups/:group.
func (h *NetworkHandler) UpdateSecurityGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := p.String("group")
	digest, _ := p.OptString("digest")
	req := proxmox.FirewallSecurityGroupUpdate{
		Rename:  p.String("rename"),
		Comment: optStringPtr(p.OptString("comment")),
		Digest:  digest,
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.UpdateFirewallSecurityGroup(c.Context(), group, req); err != nil {
		if proxmox.IsAlreadyExistsError(err) {
			return fiber.NewError(fiber.StatusConflict, "A security group with that name already exists")
		}
		return mapProxmoxDieError(fiber.StatusConflict, firewallGroupStaleMessage, staleDigestPhrases, err)
	}
	// As an IP set's: a rename is filed under the old name, naming the new.
	detailMap := map[string]any{"group": group, "fields": auditFieldNames(req)}
	if req.Rename != "" && auditkey.FirewallName(req.Rename) != auditkey.FirewallName(group) {
		detailMap["rename"] = auditkey.FirewallName(req.Rename)
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_security_group", auditkey.FirewallName(group), "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSecurityGroup handles DELETE /api/v1/clusters/:cluster_id/firewall/groups/:group.
func (h *NetworkHandler) DeleteSecurityGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := p.String("group")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteFirewallSecurityGroup(c.Context(), group); err != nil {
		// delete_security_group dies "Security group '<group>' is not empty" as a
		// plain 500; the caller can resolve it by deleting the rules first.
		return mapProxmoxDieError(fiber.StatusConflict,
			"The security group still has rules: delete its rules first.",
			[]string{"is not empty"}, err)
	}
	details, _ := json.Marshal(map[string]string{"group": group})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_security_group", auditkey.FirewallName(group), "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// ListSecurityGroupRules handles GET /api/v1/clusters/:cluster_id/firewall/groups/:group/rules.
func (h *NetworkHandler) ListSecurityGroupRules(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := p.String("group")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	rules, err := pxClient.GetSecurityGroupRules(c.Context(), group)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, rules)
}

// CreateSecurityGroupRule handles POST /api/v1/clusters/:cluster_id/firewall/groups/:group/rules.
func (h *NetworkHandler) CreateSecurityGroupRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := p.String("group")
	// type and action are OPTIONAL on this route, unlike the cluster and
	// node rule creates: this handler never required them.
	req := firewallRuleFromParams(p)
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateSecurityGroupRule(c.Context(), group, req); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]string{"group": group, "action": req.Action})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_security_group_rule", auditkey.FirewallName(group), "rule_created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSecurityGroupRule handles PUT /api/v1/clusters/:cluster_id/firewall/groups/:group/rules/:pos.
func (h *NetworkHandler) UpdateSecurityGroupRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := p.String("group")
	pos := int(p.Int("pos"))
	req := firewallRuleUpdateFromParams(p)
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.UpdateSecurityGroupRule(c.Context(), group, pos, req, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}
	detailMap := map[string]string{"group": group, "pos": strconv.Itoa(pos)}
	if req.MoveTo != nil {
		detailMap["moveto"] = strconv.Itoa(*req.MoveTo)
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_security_group_rule", auditkey.FirewallName(group), "rule_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSecurityGroupRule handles DELETE /api/v1/clusters/:cluster_id/firewall/groups/:group/rules/:pos.
func (h *NetworkHandler) DeleteSecurityGroupRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := p.String("group")
	pos := int(p.Int("pos"))
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteSecurityGroupRule(c.Context(), group, pos, firewallRuleDigest(p)); err != nil {
		return mapFirewallRuleError(err)
	}
	details, _ := json.Marshal(map[string]string{"group": group, "pos": strconv.Itoa(pos)})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_security_group_rule", auditkey.FirewallName(group), "rule_deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- Firewall Log ---

// firewallLogQuery is a firewall log read's page and window, as the cluster's
// and the node's log routes both declare them: since and until are sent only
// when the caller gave them.
func firewallLogQuery(p *apischema.Params) proxmox.FirewallLogQuery {
	return proxmox.FirewallLogQuery{
		Limit: int(p.Int("limit")),
		Start: int(p.Int("start")),
		Since: optInt64Ptr(p.OptInt("since")),
		Until: optInt64Ptr(p.OptInt("until")),
	}
}

// GetFirewallLog handles GET /api/v1/clusters/:cluster_id/firewall/log.
func (h *NetworkHandler) GetFirewallLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// node is required by the schema and carries the node-name format, which
	// additionally rejects the empty string the hand-rolled c.Query could not
	// tell from absent. Both bounds on limit and start live in the schema
	// now; a negative one used to reach GetNodeFirewallLog, which drops any
	// value that is not positive, so it read like 0.
	nodeName := p.String("node")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entries, total, err := pxClient.GetNodeFirewallLog(c.Context(), nodeName, firewallLogQuery(p))
	if err != nil {
		return mapProxmoxError(err)
	}
	// Proxmox's total, which a pager needs: a page holds limit lines of it.
	return RespondList(c, entries, int64(total))
}
