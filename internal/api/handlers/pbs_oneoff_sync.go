package handlers

import (
	"net/url"
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A one-off pull or push (proxmox-backup src/api2/pull.rs and push.rs): a sync
// job's options run once, as a task, without a job. It needs what the matching
// job does: manage:backup, delete:backup with remove-vanished (PBS deletes what
// the source no longer has), and manage:pbs when it names an encryption key.

var (
	oneOffTextOptions   = []string{"remote", "remote-store", "rate-in", "burst-in", "rate-out", "burst-out"}
	oneOffCountOptions  = []string{"max-depth", "transfer-last", "worker-threads"}
	oneOffFlagOptions   = []string{"remove-vanished", "encrypted-only", "verified-only"}
	oneOffNamespaceKeys = []string{"ns", "remote-ns"}
)

// oneOffForm is the form PBS is sent for either direction: store, then each
// option the caller named. A namespace is sent only when it names one (the root
// is PBS's default). Each direction adds its own keys (PullDatastore, PushDatastore).
func oneOffForm(p *apischema.Params) url.Values {
	form := url.Values{"store": {p.String("store")}}
	for _, key := range oneOffTextOptions {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range oneOffNamespaceKeys {
		if ns, ok := p.OptString(key); ok && ns != "" {
			form.Set(key, ns)
		}
	}
	for _, key := range oneOffCountOptions {
		if n, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(n, 10))
		}
	}
	for _, key := range oneOffFlagOptions {
		if on, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(on))
		}
	}
	for _, v := range p.Strings("group-filter") {
		form.Add("group-filter", v)
	}
	return form
}

// pbsOneOffNeedsPush is the refusal for a PBS older than push.
const pbsOneOffNeedsPush = "A push needs Proxmox Backup Server " + proxmox.CapPBSOneOffPush + " or newer."

// startOneOffSync is a pull's and a push's route: gate, form, version, task.
func (h *BackupHandler) startOneOffSync(c fiber.Ctx, p *apischema.Params, push bool, form url.Values) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	// Naming a key decides what PBS decrypts or sends unencrypted: manage:pbs, as a job's keys.
	if form.Has("encryption-key") || form.Has("decryption-keys") {
		if err := h.requireKeyManage(c, pbsID, "Naming an encryption key needs manage:pbs."); err != nil {
			return err
		}
	}
	if err := h.requireVanishedPerm(c, pbsID, form.Get("remove-vanished") == "true"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store, action, verb := form.Get("store"), "datastore_pull_started", "Pull into "
	var upid string
	if push {
		action, verb = "datastore_push_started", "Push from "
		ctx, cancel := h.readContext(c)
		older := pbsKnownBelow(ctx, client, proxmox.CapPBSOneOffPush)
		cancel()
		if older {
			return fiber.NewError(fiber.StatusNotImplemented, pbsOneOffNeedsPush)
		}
		upid, err = client.PushDatastore(c.Context(), form)
	} else {
		upid, err = client.PullDatastore(c.Context(), form)
	}
	if err != nil {
		return pbsClientRefusal(err, mapProxmoxError(err))
	}

	details := map[string]any{"resource_name": store, "remote_store": form.Get("remote-store"),
		"remove_vanished": form.Get("remove-vanished") == "true"}
	for key, detail := range map[string]string{"remote": "remote", "ns": "ns", "remote-ns": "remote_ns"} {
		if v := form.Get(key); v != "" {
			details[detail] = v
		}
	}
	// Key ids, not key material.
	if v := form.Get("encryption-key"); v != "" {
		details["encryption_key"] = v
	}
	if v := form["decryption-keys"]; len(v) > 0 {
		details["decryption_keys"] = v
	}
	details["fields"] = slices.DeleteFunc(auditFieldNames(form), func(name string) bool { return name == "store" })
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: action,
		UPID: upid, Description: verb + store, Extra: details})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, action)
	return c.JSON(fiber.Map{"upid": upid})
}

// PullDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/pull.
func (h *BackupHandler) PullDatastore(c fiber.Ctx, p *apischema.Params) error {
	form := oneOffForm(p)
	if on, ok := p.OptBool("resync-corrupt"); ok {
		form.Set("resync-corrupt", strconv.FormatBool(on))
	}
	for _, v := range p.Strings("decryption-keys") {
		form.Add("decryption-keys", v)
	}
	return h.startOneOffSync(c, p, false, form)
}

// PushDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/push.
func (h *BackupHandler) PushDatastore(c fiber.Ctx, p *apischema.Params) error {
	form := oneOffForm(p)
	if v, ok := p.OptString("encryption-key"); ok {
		form.Set("encryption-key", v)
	}
	return h.startOneOffSync(c, p, true, form)
}
