package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// sdnLockHeld is the 423 for a write that met Proxmox's SDN lock without its
// token (Network/SDN.pm lock_sdn_config dies "invalid lock token provided!").
// 423, not 409: the editors read a 409 as a stale digest and offer Reload,
// which can never clear a lock. Proxmox's lock has no expiry, so the sentence
// names the way out for a holder that is gone.
const sdnLockHeld = "Proxmox's SDN lock is held and this request did not carry its lock-token. " +
	"If the holder is gone, release the lock with DELETE /sdn/lock and force=true: Proxmox's lock never expires."

// sdnLockOr answers an SDN write the lock refused with 423, and any other
// failure with mapped. Neither reads the token: a Proxmox error text does not
// quote it, and the client has scrubbed it from the rest.
func sdnLockOr(err error, mapped error) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && strings.Contains(strings.ToLower(apiErr.Message), "invalid lock token") {
		return fiber.NewError(fiber.StatusLocked, sdnLockHeld)
	}
	return mapped
}

// sdnWriteError maps an SDN create or delete's error.
func sdnWriteError(err error) error { return sdnLockOr(err, mapProxmoxError(err)) }

// sdnReleaseLock is an apply's or a rollback's release-lock, nil when the
// caller left it out (Proxmox's default is to release).
func sdnReleaseLock(p *apischema.Params) *bool {
	if v, ok := p.OptBool("release-lock"); ok {
		return &v
	}
	return nil
}

// sdnLockNeeds is the sentence a 422 gets: the routes are Proxmox VE 9.0's.
const sdnLockNeeds = "The SDN lock and rollback need Proxmox VE 9.0 or later."

// sdnLockError maps a failed lock, release or rollback call.
func sdnLockError(err error) error {
	var apiErr *proxmox.APIError
	switch {
	case errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented:
		return fiber.NewError(fiber.StatusUnprocessableEntity, sdnLockNeeds)
	case errors.As(err, &apiErr) && strings.Contains(strings.ToLower(apiErr.Message), "has pending changes"):
		return fiber.NewError(fiber.StatusConflict,
			"The SDN configuration has pending changes. Apply or revert them first, or take the lock with allow-pending.")
	}
	return sdnLockOr(err, mapProxmoxError(err))
}

// sdnPendingKinds are the kinds a rollback discards that Nexara can read. A
// rollback also discards pending fabrics, route maps and prefix lists; they are
// outside this phase, so they are neither listed nor in the fingerprint, and
// the audit row says so (sdnRevertUnlisted).

var sdnPendingKinds = []string{"zones", "vnets", "subnets", "controllers"}

// sdnPendingItem is one staged object: its id and what is staged for it.
type sdnPendingItem struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Values are the staged fields. They count in the fingerprint, so a second
	// edit of an object already "changed" moves it, and they are not listed.
	Values map[string]json.RawMessage `json:"-"`
}

// sdnPending reads what is staged, by kind, in the pending view. Any read that
// fails fails the whole answer: an unreadable list is not an empty one.
func sdnPending(ctx context.Context, px *proxmox.Client) (map[string][]sdnPendingItem, error) {
	view := proxmox.SDNView{Pending: true}
	out := map[string][]sdnPendingItem{}
	add := func(kind, id, state string, values map[string]json.RawMessage) {
		if state != "" {
			out[kind] = append(out[kind], sdnPendingItem{ID: id, State: state, Values: values})
		}
	}
	zones, err := px.GetSDNZones(ctx, view)
	if err != nil {
		return nil, err
	}
	for _, z := range zones {
		add("zones", z.Zone, z.State, z.Pending)
	}
	vnets, err := px.GetSDNVNets(ctx, view)
	if err != nil {
		return nil, err
	}
	for _, v := range vnets {
		add("vnets", v.VNet, v.State, v.Pending)
		subnets, err := px.GetSDNSubnets(ctx, v.VNet, view)
		if errors.Is(err, proxmox.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, sn := range subnets {
			add("subnets", v.VNet+"/"+sn.Subnet, sn.State, sn.Pending)
		}
	}
	controllers, err := px.GetSDNControllers(ctx, view)
	if err != nil {
		return nil, err
	}
	for _, ctl := range controllers {
		add("controllers", ctl.Controller, ctl.State, ctl.Pending)
	}
	for _, items := range out {
		sort.Slice(items, func(a, b int) bool { return items[a].ID < items[b].ID })
	}
	return out, nil
}

// sdnPendingFingerprint is the digest of a pending list (each object's id, state
// and staged values), which a revert must quote: it proves the caller saw this
// list, and a change staged since moves it.
func sdnPendingFingerprint(pending map[string][]sdnPendingItem) string {
	h := sha256.New()
	for _, kind := range sdnPendingKinds {
		for _, it := range pending[kind] {
			// encoding/json writes a map's keys sorted: a canonical form.
			values, _ := json.Marshal(it.Values)
			_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\n", kind, it.ID, it.State, values)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SDNPending handles GET /api/v1/clusters/:cluster_id/sdn/pending: what a
// revert would discard, with the fingerprint that revert asks for.
func (h *NetworkHandler) SDNPending(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	pending, err := sdnPending(c.Context(), pxClient)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"pending": pending, "fingerprint": sdnPendingFingerprint(pending)})
}

// sdnRevertUnlisted is what a revert discards that Nexara does not read.
var sdnRevertUnlisted = []string{"fabrics", "route-maps", "prefix-lists"}

// sdnPendingMoved answers a revert whose fingerprint is not the pending list's.
const sdnPendingMoved = "The pending changes moved since the dialog opened; reload"

// sdnRevertFailure is what an audit of a failed revert says, and whether files
// may already have been rewritten (Proxmox writes seven in turn). An answer
// that refuses (a 4xx, a 501, the lock) came before the first write: partial is
// false and the refusal is named. Only a 5xx, which can die mid-way, or no
// answer at all is partial.
func sdnRevertFailure(err error) (sentence string, partial bool) {
	var apiErr *proxmox.APIError
	switch {
	case errors.Is(err, proxmox.ErrForbidden):
		return "Proxmox refused: permission denied", false
	case errors.Is(err, proxmox.ErrNotFound):
		return "Proxmox refused: not found", false
	case errors.Is(err, proxmox.ErrInvalidInput):
		return "refused before it was sent", false
	case errors.As(err, &apiErr):
		sentence = strings.TrimSpace(apiErr.Message)
		if strings.Contains(strings.ToLower(sentence), "invalid lock token") {
			return "SDN lock held", false
		}
		if len(sentence) > 300 {
			sentence = sentence[:300]
		}
		return sentence, apiErr.StatusCode >= 500 && apiErr.StatusCode != fiber.StatusNotImplemented
	}
	return "no answer from Proxmox", true
}

// RevertSDN handles POST /api/v1/clusters/:cluster_id/sdn/rollback. It discards
// every pending SDN change in the cluster, whoever made it. confirm must be the
// fingerprint of the pending list as read now, so a change staged after the
// caller looked is never discarded unseen; the audit row lists what went. It
// also discards pending fabrics, route maps and prefix lists, which Nexara does
// not read (out of this phase): they are not in confirm, and the audit row names
// them as unlisted.
func (h *NetworkHandler) RevertSDN(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	pending, err := sdnPending(c.Context(), pxClient)
	if err != nil {
		return mapProxmoxError(err)
	}
	if subtle.ConstantTimeCompare([]byte(p.String("confirm")), []byte(sdnPendingFingerprint(pending))) != 1 {
		return fiber.NewError(fiber.StatusConflict, sdnPendingMoved)
	}
	discarded := map[string][]string{}
	for kind, items := range pending {
		for _, it := range items {
			discarded[kind] = append(discarded[kind], it.ID)
		}
	}
	details := map[string]any{"discarded": discarded, "unlisted": sdnRevertUnlisted}
	rbErr := pxClient.RollbackSDN(c.Context(), p.String("lock-token"), sdnReleaseLock(p))
	if rbErr != nil {
		details["error"], details["partial"] = sdnRevertFailure(rbErr)
	}
	raw, _ := json.Marshal(details)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn", "cluster", "sdn_reverted", raw)
	if rbErr != nil {
		return sdnLockError(rbErr)
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

// AcquireSDNLock handles POST /api/v1/clusters/:cluster_id/sdn/lock. The answer
// carries the token, which is a credential for the SDN configuration: it is
// never stored, logged or audited, and the response is not cacheable.
func (h *NetworkHandler) AcquireSDNLock(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	allowPending, _ := p.OptBool("allow-pending")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	token, err := pxClient.AcquireSDNLock(c.Context(), allowPending)
	if err != nil {
		return sdnLockError(err)
	}
	details, _ := json.Marshal(map[string]bool{"allow_pending": allowPending})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn", "cluster", "sdn_lock_acquired", details)
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(fiber.Map{"lock_token": token})
}

// ReleaseSDNLock handles DELETE /api/v1/clusters/:cluster_id/sdn/lock. force
// frees a lock without its token, ending someone else's hold.
func (h *NetworkHandler) ReleaseSDNLock(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	force, _ := p.OptBool("force")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.ReleaseSDNLock(c.Context(), p.String("lock-token"), force); err != nil {
		return sdnLockError(err)
	}
	fields := map[string]any{"force": force}
	if force {
		// Whoever took the lock last and never released it: the likely holder.
		if row, err := h.queries.GetLatestSDNLockAction(c.Context(), ClusterUUID(clusterID)); err == nil &&
			row.Action == "sdn_lock_acquired" && row.UserID.Valid {
			fields["likely_holder"] = uuid.UUID(row.UserID.Bytes).String()
		}
	}
	details, _ := json.Marshal(fields)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn", "cluster", "sdn_lock_released", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
