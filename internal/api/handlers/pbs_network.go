package handlers

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// A PBS server's network interfaces. Every write is staged on the server and
// takes effect only when ApplyPBSNetwork runs; none of it is secret, so the
// file's raw digest goes back with a write.

// pbsInterfaceTextOptions, pbsInterfaceCountOptions and pbsInterfaceFlagOptions
// are the interface options a write sets, under PBS's own names; the lists
// (bridge_ports, slaves) are handled apart, joined by commas as PBS takes them.
var (
	pbsInterfaceTextOptions = []string{
		"type", "method", "method6", "cidr", "cidr6", "gateway", "gateway6", "comments", "comments6",
		"bond_mode", "bond-primary", "bond_xmit_hash_policy", "vlan-raw-device",
	}
	pbsInterfaceCountOptions = []string{"mtu", "vlan-id"}
	pbsInterfaceFlagOptions  = []string{"autostart", "bridge_vlan_aware"}
	pbsInterfaceListOptions  = []string{"bridge_ports", "slaves"}
)

// pbsInterfaceForm is the form of the options a create or change names. An
// empty list on a change clears the key.
func pbsInterfaceForm(p *apischema.Params, change bool) url.Values {
	form := url.Values{}
	for _, key := range pbsInterfaceTextOptions {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range pbsInterfaceCountOptions {
		if n, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(n, 10))
		}
	}
	for _, key := range pbsInterfaceFlagOptions {
		if on, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(on))
		}
	}
	for _, key := range pbsInterfaceListOptions {
		if !p.Has(key) {
			continue
		}
		if items := p.Strings(key); len(items) > 0 {
			form.Set(key, strings.Join(items, ","))
		} else if change {
			form.Add("delete", key)
		}
	}
	return form
}

// ListPBSInterfaces handles GET /api/v1/pbs-servers/:pbs_id/node/network: the
// interfaces as staged, the diff against what is running, and the file's digest.
func (h *BackupHandler) ListPBSInterfaces(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	list, changes, digest, err := client.ListInterfaces(ctx)
	if err != nil {
		return mapPBSHostError(err, "network")
	}
	return c.JSON(fiber.Map{"interfaces": list, "changes": changes, "digest": digest})
}

// GetPBSInterface handles GET /api/v1/pbs-servers/:pbs_id/node/network/:iface.
func (h *BackupHandler) GetPBSInterface(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	iface, err := client.GetInterface(ctx, p.String("iface"))
	if err != nil {
		return mapPBSHostError(err, "network")
	}
	return c.JSON(iface)
}

// CreatePBSInterface handles POST /api/v1/pbs-servers/:pbs_id/node/network.
func (h *BackupHandler) CreatePBSInterface(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	name := p.String("iface")
	form := pbsInterfaceForm(p, false)
	form.Set("iface", name)
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.CreateInterface(c.Context(), form); err != nil {
		return mapPBSWriteError(err, "network-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_interface_created", map[string]any{
		"resource_name": name, "interface": name, "type": form.Get("type"),
		"fields": slices.DeleteFunc(pbsFormFieldNames(form), func(k string) bool { return k == "iface" }),
	})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_interface_created")
	return c.JSON(fiber.Map{"status": "created", "iface": name})
}

// UpdatePBSInterface handles PUT /api/v1/pbs-servers/:pbs_id/node/network/:iface.
func (h *BackupHandler) UpdatePBSInterface(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	name := p.String("iface")
	form := pbsInterfaceForm(p, true)
	for _, key := range p.Strings("delete") {
		if !slices.Contains(form["delete"], key) {
			form.Add("delete", key)
		}
	}
	if len(form) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Nothing to change")
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateInterface(c.Context(), name, form); err != nil {
		return mapPBSWriteError(err, "network-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_interface_updated", map[string]any{
		"resource_name": name, "interface": name, "fields": pbsFormFieldNames(form),
	})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_interface_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePBSInterface handles DELETE /api/v1/pbs-servers/:pbs_id/node/network/:iface.
func (h *BackupHandler) DeletePBSInterface(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	name := p.String("iface")
	digest, _ := p.OptString("digest")
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.DeleteInterface(c.Context(), name, digest); err != nil {
		return mapPBSWriteError(err, "network-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_interface_deleted", map[string]any{"resource_name": name, "interface": name})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_interface_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// ApplyPBSNetwork handles PUT /api/v1/pbs-servers/:pbs_id/node/network: it
// applies what is staged, as a task. The reload can change the address Nexara
// reaches the server on, so the task may be left running until the server
// answers again (trackPBSTask's row, which the collector settles).
func (h *BackupHandler) ApplyPBSNetwork(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	upid, err := client.ReloadNetwork(c.Context())
	if err != nil {
		return mapPBSWriteError(err, "network-write")
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_network_applied", UPID: upid,
		Description: "Apply network configuration", Extra: map[string]any{"resource_name": "network configuration"}})
	return c.JSON(fiber.Map{"status": "started", "upid": upid})
}

// RevertPBSNetwork handles DELETE /api/v1/pbs-servers/:pbs_id/node/network.
func (h *BackupHandler) RevertPBSNetwork(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.RevertNetwork(c.Context()); err != nil {
		return mapPBSWriteError(err, "network-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_network_reverted", map[string]any{"resource_name": "network configuration"})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_network_reverted")
	return c.JSON(fiber.Map{"status": "reverted"})
}
