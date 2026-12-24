package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
	"github.com/bigjakk/nexara/internal/portalrestore"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const restoreUID = "aaaaaaaaaaaaaaaaaaaa"

// restoreBackupText is a VM backup's configuration, placeholders only (plan §17): two disks on two
// storages, a CD-ROM, a plain-text cipassword.
const restoreBackupText = "#linux01\nboot: order=scsi0\ncipassword: plainsecret\ncores: 2\n" +
	"ide2: store01:iso/example.iso,media=cdrom,size=366M\nmemory: 1048576\nmeta: creation-qemu=9.0.0,ctime=1700000000,uid=" + restoreUID + "\n" +
	"name: linux01\nnet0: virtio=02:00:00:00:00:01,bridge=vmbr0\nscsi0: store01:vm-100-disk-0,iothread=1,size=32G\n" +
	"scsi1: store02:vm-100-disk-1,size=64G\nscsihw: virtio-scsi-single\n" +
	"#qmdump#map:scsi0:drive-scsi0:store01:raw:\n#qmdump#map:scsi1:drive-scsi1:store02:raw:\n"

// restoreLeaks are values of the fixture's backend that no answer may carry.
var restoreLeaks = []string{"store01", "store02", "store-sentinel", "node-sentinel", "pbs-sentinel", "vzdump", restoreUID, "192.0.2", "UPID", "plainsecret"}

// restoreVolid and restoreTime identify the one backup of the fixture.
const restoreVolid = "store-sentinel:backup/vzdump-qemu-987654321-pbs-sentinel.vma.zst"

var restoreTime = time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)

type fakeRestoreStore struct {
	fakeBackupStore
	dir         *portaltest.Directory
	defaults    portal.Defaults
	pools       []db.StoragePool
	snapRows    []db.ListPortalSnapshotsRow
	placeholder *portalrestore.Before
	claimOut    portalClaim // zero: a claim is made
	claimErr    error
	claims      []portalRestoreClaim
	claimID     uuid.UUID
	before      []byte
	upid        string
	runningErr  error
	released    []uuid.UUID
	rereads     []uuid.UUID
	flagged     bool // NeedsProvider answers this
}

func (f *fakeRestoreStore) NeedsProvider(context.Context, uuid.UUID) (bool, error) {
	return f.flagged, nil
}

func (f *fakeRestoreStore) Defaults(context.Context) (portal.Defaults, error) { return f.defaults, nil }
func (f *fakeRestoreStore) Pools(context.Context, uuid.UUID) ([]db.StoragePool, error) {
	return f.pools, nil
}
func (f *fakeRestoreStore) SnapshotRows(context.Context, uuid.UUID) ([]db.ListPortalSnapshotsRow, error) {
	return f.snapRows, nil
}
func (f *fakeRestoreStore) PlaceholderBefore(context.Context, uuid.UUID) (*portalrestore.Before, error) {
	return f.placeholder, nil
}
func (f *fakeRestoreStore) Claim(_ context.Context, in portalRestoreClaim) (portalClaim, error) {
	f.claims = append(f.claims, in)
	if f.claimErr != nil || f.claimOut.Code != "" {
		return f.claimOut, f.claimErr
	}
	f.claimID = uuid.New()
	return portalClaim{ID: f.claimID}, nil
}
func (f *fakeRestoreStore) Dispatching(_ context.Context, _ uuid.UUID, before []byte) error {
	f.before = before
	return nil
}
func (f *fakeRestoreStore) Running(_ context.Context, _ uuid.UUID, upid string) error {
	f.upid = upid
	return f.runningErr
}
func (f *fakeRestoreStore) Release(_ context.Context, id uuid.UUID) error {
	f.released = append(f.released, id)
	return nil
}
func (f *fakeRestoreStore) RereadFacts(_ context.Context, _, id uuid.UUID) error {
	f.rereads = append(f.rereads, id)
	return nil
}
func (f *fakeRestoreStore) Reload(ctx context.Context, user, machine uuid.UUID) (portal.Access, error) {
	return f.dir.Load(ctx, user, machine)
}

type fakeRestoreBackend struct {
	status    string
	cfg       proxmox.VMConfig
	pending   proxmox.VMConfig
	snaps     []proxmox.Snapshot
	ha        *portal.RestoreHA
	fw        portalrestore.Firewall
	extract   string
	failRead  string // the read that fails: status, config, pending, snapshots, ha, firewall, extract
	failSend  error
	onRead    func(read string, n int) // runs as each read starts, with its count
	reads     map[string]int
	sent      []proxmox.RestoreParams
	sentExtra map[string]any
	audits    []string // action + " " + details
}

func (f *fakeRestoreBackend) read(name string) error {
	if f.reads == nil {
		f.reads = map[string]int{}
	}
	f.reads[name]++
	if f.onRead != nil {
		f.onRead(name, f.reads[name])
	}
	if f.failRead == name {
		return errors.New("500 on node-sentinel 192.0.2.5: " + restoreVolid + " UPID:node-sentinel:0000A1B2")
	}
	return nil
}

func (f *fakeRestoreBackend) Status(fiber.Ctx, db.Vm) (string, error) {
	return f.status, f.read("status")
}
func (f *fakeRestoreBackend) Config(fiber.Ctx, db.Vm) (proxmox.VMConfig, error) {
	return f.cfg, f.read("config")
}
func (f *fakeRestoreBackend) PendingConfig(fiber.Ctx, db.Vm) (proxmox.VMConfig, error) {
	return f.pending, f.read("pending")
}
func (f *fakeRestoreBackend) Snapshots(fiber.Ctx, db.Vm) ([]proxmox.Snapshot, error) {
	return f.snaps, f.read("snapshots")
}
func (f *fakeRestoreBackend) HA(fiber.Ctx, db.Vm) (*portal.RestoreHA, error) {
	return f.ha, f.read("ha")
}
func (f *fakeRestoreBackend) Firewall(fiber.Ctx, db.Vm) (portalrestore.Firewall, error) {
	return f.fw, f.read("firewall")
}
func (f *fakeRestoreBackend) ExtractConfig(fiber.Ctx, db.Vm, string) (string, error) {
	return f.extract, f.read("extract")
}
func (f *fakeRestoreBackend) Dispatch(_ fiber.Ctx, _ db.Vm, p proxmox.RestoreParams, extra map[string]any) (string, error) {
	if f.failSend != nil {
		return "", f.failSend
	}
	f.sent, f.sentExtra = append(f.sent, p), extra
	return "UPID:node-sentinel:0000A1B2:00000001:restore", nil
}
func (f *fakeRestoreBackend) Audit(_ fiber.Ctx, _ db.Vm, action string, details map[string]any) {
	raw, _ := json.Marshal(details)
	f.audits = append(f.audits, action+" "+string(raw))
}

// restoreWorld is one machine with a restorable backup and the fakes behind its restore routes.
type restoreWorld struct {
	dir   *portaltest.Directory
	id    uuid.UUID
	m     *portaltest.Machine
	store *fakeRestoreStore
	back  *fakeRestoreBackend
	fact  uuid.UUID
	app   *fiber.App
	// proxmox, when set, is a real backend over a stand-in cluster, in place of back.
	proxmox portalRestoreBackend
	cache   *proxmox.ClientCache
}

func newRestoreWorld(t *testing.T) *restoreWorld {
	t.Helper()
	w := &restoreWorld{dir: &portaltest.Directory{On: true}, fact: uuid.New()}
	w.id, w.m = w.dir.Add()
	w.m.VM.NodeID, w.m.VM.Uid, w.m.Row.PveUid = portaltest.NodeID, restoreUID, restoreUID
	w.m.Row.TenureStartedAt = restoreTime.Add(-time.Hour)

	cfg, err := portal.ParseBackupConfig(restoreBackupText)
	if err != nil {
		t.Fatal(err)
	}
	facts := portal.FactsFromConfig(cfg, portal.GuestQemu)
	rawFacts, _ := json.Marshal(facts)
	live := proxmox.VMConfig{}
	for k, v := range cfg.Settings {
		live[k] = v
	}
	live["cores"], live["memory"] = float64(2), float64(1048576)
	live["cipassword"], live["digest"], live["description"], live["tags"] = portal.MaskedCipassword, "digest-1", "the provider's note", "web;prod"
	pending := proxmox.VMConfig{}
	for k, v := range live {
		pending[k] = v
	}

	w.store = &fakeRestoreStore{
		dir:      w.dir,
		defaults: portal.Defaults{MinFreePct: 15, RestoreConcurrency: 2},
		pools: []db.StoragePool{
			{Storage: "store01", Active: true, Total: 1000, Avail: 500},
			{Storage: "store02", Active: true, Total: 1000, Avail: 500},
		},
	}
	w.store.scope = db.GetPortalMachineBackupScopeRow{ClusterID: portaltest.ClusterID, Vmid: portaltest.Vmid, GuestType: "qemu", PveUid: restoreUID, TenureStartedAt: restoreTime.Add(-time.Hour)}
	w.store.chosen = []string{"store-sentinel"}
	w.store.archives = []db.ListPortalBackupArchiveCandidatesRow{{
		Vmid: portaltest.Vmid, Storage: "store-sentinel", Volid: restoreVolid, GuestType: "qemu", Size: 4096, Ctime: restoreTime.Unix(),
	}}
	w.store.facts = []db.BackupFact{{
		ID: w.fact, ClusterID: portaltest.ClusterID, Volid: restoreVolid, Ctime: restoreTime.Unix(), Size: 4096,
		State: portal.FactsOK, Uid: restoreUID, GuestType: "qemu", Facts: rawFacts,
	}}
	w.back = &fakeRestoreBackend{
		status: "stopped", cfg: live, pending: pending, ha: &portal.RestoreHA{}, extract: restoreBackupText,
		fw: portalrestore.Firewall{Options: map[string]string{"policy_in": "DROP"}},
	}
	return w
}

func (w *restoreWorld) mount(t *testing.T) {
	t.Helper()
	h := &PortalRestoreHandler{store: w.store, backend: w.back}
	if w.proxmox != nil {
		h.backend = w.proxmox
	}
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		SetProxmoxCacheLocal(c, w.cache)
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", uuid.New())
		c.Locals(LocalsPortalLoader, PortalDirectory(w.dir))
		return c.Next()
	})
	props := apischema.Properties{
		"machine_id":   {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"backup_id":    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"confirm_name": {Type: apischema.String, Optional: true},
	}
	path := "/portal/machines/:machine_id/backups/:backup_id"
	app.Post(path+"/check", RequirePortalPermission(portal.BackupRestore), withRequestParams(t, props, []string{"machine_id", "backup_id"}, h.Check))
	app.Post(path+"/restore", RequirePortalPermission(portal.BackupRestore), withRequestParams(t, props, []string{"machine_id", "backup_id"}, h.Restore))
	w.app = app
}

// do posts to the route of the backup (the fixture's when backup is nil) and returns the status and body.
func (w *restoreWorld) do(t *testing.T, route string, backup *uuid.UUID, body string) (int, map[string]any, string) {
	t.Helper()
	id := w.fact
	if backup != nil {
		id = *backup
	}
	req := httptest.NewRequest("POST", "/portal/machines/"+w.id.String()+"/backups/"+id.String()+"/"+route, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	for _, leak := range restoreLeaks {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%s answered %q: carries %q", route, raw, leak)
		}
	}
	return resp.StatusCode, out, string(raw)
}

func flagRestore(w *restoreWorld) {
	w.m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: restoreTime, Valid: true}
	w.m.Restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "finalize_failed", CreatedAt: restoreTime}
}

// placeholderWorld makes the guest the placeholder of a failed restore whose before holds the
// firewall given.
func placeholderWorld(w *restoreWorld, policy map[string]string) {
	prior := portalrestore.Before{
		Facts: portal.FactsFromLive(w.back.cfg, portal.GuestQemu), Description: "the provider's note", Tags: "web;prod",
		Digest: "digest-old", Firewall: &portalrestore.Firewall{Options: policy}, CDROMs: &portal.CDROMs{Boot: "order=scsi0"},
	}
	w.store.placeholder = &prior
	placeholder := proxmox.VMConfig{"memory": "128", "meta": "uid=" + restoreUID, "digest": "digest-ph"}
	w.back.cfg, w.back.pending = placeholder, maps.Clone(placeholder)
}

func openRestoreRow() *db.GetPortalRestoreStateRow {
	return &db.GetPortalRestoreStateRow{State: "running", IsOpen: true, CreatedAt: restoreTime, BackupTime: restoreTime}
}

// Restore and Check across every refusal path: the answer is always one of the fixed codes, never a
// word of the fixture's backend (storage, node, volume, uid, PBS name, Proxmox's text), the precise
// reason goes to the staff audit row, a refused claim is deleted, and nothing reaches Proxmox but a
// restore that passed every step.
func TestPortalRestoreRoutes(t *testing.T) {
	t.Parallel()
	const confirm = `{"confirm_name":"linux01"}`
	tests := []struct {
		name       string
		route      string
		body       string
		edit       func(w *restoreWorld)
		backup     *uuid.UUID
		status     int
		slug       string
		reason     string // in the audit row of a Restore
		claimed    bool   // a claim was made
		released   bool   // and deleted again
		dispatched bool
	}{
		{name: "restore", route: "restore", body: confirm, status: 202, claimed: true, dispatched: true},
		{name: "the name is trimmed", route: "restore", body: `{"confirm_name":"  linux01 "}`, status: 202, claimed: true, dispatched: true},
		{name: "the name is case-sensitive", route: "restore", body: `{"confirm_name":"Linux01"}`, status: 422, slug: "confirm_mismatch"},
		{name: "no name", route: "restore", body: `{}`, status: 422, slug: "confirm_mismatch"},
		{name: "a default-named machine is not confirmed by nothing", route: "restore", body: `{"confirm_name":""}`, status: 422, slug: "confirm_mismatch",
			edit: func(w *restoreWorld) { w.m.VM.Name = "VM 100" }},
		{name: "a default-named machine is confirmed by the word restore", route: "restore", body: `{"confirm_name":"restore"}`, status: 202, claimed: true, dispatched: true,
			edit: func(w *restoreWorld) { w.m.VM.Name = "VM 100" }},
		{name: "a backup that is not listed", route: "restore", body: confirm, backup: new(uuid.UUID), status: 404, slug: "backup_not_found"},
		{name: "a backup of another machine", route: "restore", body: confirm, status: 404, slug: "backup_not_found",
			edit: func(w *restoreWorld) { w.store.facts[0].Uid = "bbbbbbbbbbbbbbbbbbbb" }},
		{name: "a backup that failed verification", route: "restore", body: confirm, status: 409, slug: "backup_unavailable", reason: reasonVerifyFailed,
			edit: func(w *restoreWorld) { w.store.archives[0].VerifyState = "failed" }},
		{name: "restore: a flagged machine goes to the provider", route: "restore", body: confirm, status: 409, slug: "needs_provider", reason: reasonNeedsAttention,
			edit: func(w *restoreWorld) { flagRestore(w) }},
		{name: "check: a flagged machine goes to the provider", route: "check", status: 409, slug: "needs_provider", reason: reasonNeedsAttention,
			edit: func(w *restoreWorld) { flagRestore(w) }},
		{name: "the last look: staff flagged the machine meanwhile", route: "restore", body: confirm, status: 409, slug: "needs_provider", reason: reasonNeedsAttention, claimed: true, released: true,
			edit: func(w *restoreWorld) {
				w.back.onRead = func(read string, n int) {
					if read == "firewall" {
						w.store.flagged = true
					}
				}
			}},
		{name: "a retry over a placeholder whose firewall changed", route: "restore", body: confirm, status: 409, slug: "needs_provider", reason: reasonFirewallDiffers, claimed: true, released: true,
			edit: func(w *restoreWorld) { placeholderWorld(w, map[string]string{"policy_in": "ACCEPT"}) }},
		{name: "a retry over a placeholder whose firewall is as it was", route: "restore", body: confirm, status: 202, claimed: true, dispatched: true,
			edit: func(w *restoreWorld) { placeholderWorld(w, map[string]string{"policy_in": "DROP"}) }},
		{name: "a restore is open", route: "restore", body: confirm, status: 409, slug: "restore_running", reason: reasonOpenRestore,
			edit: func(w *restoreWorld) { w.m.Restore = openRestoreRow() }},
		{name: "claim: the owner has another open", route: "restore", body: confirm, status: 429, slug: "restores_busy", reason: reasonOwnerBusy, claimed: true,
			edit: func(w *restoreWorld) { w.store.claimOut = portalClaim{Code: codeRestoresBusy, Reason: reasonOwnerBusy} }},
		{name: "claim: the day's limit", route: "restore", body: confirm, status: 429, slug: "too_many_restores", reason: reasonDayLimit, claimed: true,
			edit: func(w *restoreWorld) {
				w.store.claimOut = portalClaim{Code: codeTooManyRestores, Reason: reasonDayLimit}
			}},
		{name: "claim: restores off", route: "restore", body: confirm, status: 409, slug: "needs_provider", reason: reasonRestoresOff, claimed: true,
			edit: func(w *restoreWorld) {
				w.store.claimOut = portalClaim{Code: portal.CodeNeedsProvider, Reason: reasonRestoresOff}
			}},
		{name: "claim: the cluster's cap", route: "restore", body: confirm, status: 429, slug: "restores_busy", reason: reasonClusterBusy, claimed: true,
			edit: func(w *restoreWorld) {
				w.store.claimOut = portalClaim{Code: codeRestoresBusy, Reason: reasonClusterBusy}
			}},
		{name: "claim: the database fails", route: "restore", body: confirm, status: 503, slug: "check_failed", claimed: true,
			edit: func(w *restoreWorld) { w.store.claimErr = errors.New("db down at node-sentinel") }},
		{name: "a check refuses: running", route: "restore", body: confirm, status: 409, slug: "machine_running", reason: portal.ReasonRunning, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.status = "running" }},
		{name: "a check refuses: the provider changed a setting", route: "restore", body: confirm, status: 409, slug: "changed_since_backup", reason: portal.ReasonSettingsChanged, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.cfg["cores"], w.back.pending["cores"] = float64(8), float64(8) }},
		{name: "a check refuses: a provider snapshot", route: "restore", body: confirm, status: 409, slug: "provider_snapshots", reason: portal.ReasonProviderSnapshot, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.snaps = []proxmox.Snapshot{{Name: "current"}, {Name: "before-upgrade"}} }},
		{name: "a check refuses: low space", route: "restore", body: confirm, status: 409, slug: "unavailable_now", reason: portal.ReasonLowSpace, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.store.pools[1].Avail = 10 }},
		{name: "a read fails: status", route: "restore", body: confirm, status: 503, slug: "check_failed", reason: reasonRead, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.failRead = "status" }},
		{name: "a read fails: HA", route: "restore", body: confirm, status: 503, slug: "check_failed", reason: reasonRead, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.failRead = "ha" }},
		{name: "the backup's configuration cannot be read", route: "restore", body: confirm, status: 503, slug: "check_failed", reason: reasonRead, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.failRead = "extract" }},
		{name: "the backup's configuration changed", route: "restore", body: confirm, status: 409, slug: "backup_unavailable", reason: reasonBackupChanged, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.extract = strings.Replace(restoreBackupText, "cores: 2", "cores: 4", 1) }},
		{name: "the firewall cannot be read", route: "restore", body: confirm, status: 503, slug: "check_failed", reason: reasonFirewallRead, claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.failRead = "firewall" }},
		{name: "the last look: the configuration changed", route: "restore", body: confirm, status: 409, slug: "machine_busy", reason: reasonLastLook, claimed: true, released: true,
			edit: func(w *restoreWorld) {
				w.back.onRead = func(read string, n int) {
					if read == "config" && n == 2 {
						w.back.cfg["digest"] = "digest-2"
					}
				}
			}},
		{name: "the last look: the machine started", route: "restore", body: confirm, status: 409, slug: "machine_busy", reason: reasonLastLook, claimed: true, released: true,
			edit: func(w *restoreWorld) {
				w.back.onRead = func(read string, n int) {
					if read == "status" && n == 2 {
						w.back.status = "running"
					}
				}
			}},
		{name: "the last look: the record was suspended", route: "restore", body: confirm, status: 409, slug: "machine_busy", reason: reasonLastLook, claimed: true, released: true,
			edit: func(w *restoreWorld) {
				w.back.onRead = func(read string, n int) {
					if read == "firewall" {
						w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: restoreTime, Valid: true}
					}
				}
			}},
		{name: "proxmox refuses", route: "restore", body: confirm, status: 409, slug: "unavailable_now", claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.failSend = errors.New("500 on node-sentinel: " + restoreVolid) }},
		{name: "proxmox says the guest is locked", route: "restore", body: confirm, status: 409, slug: "machine_busy", claimed: true, released: true,
			edit: func(w *restoreWorld) { w.back.failSend = errors.New("VM is locked (backup)") }},
		{name: "an unanswered dispatch keeps the row", route: "restore", body: confirm, status: 202, claimed: true,
			edit: func(w *restoreWorld) { w.back.failSend = context.DeadlineExceeded }},
		{name: "the task is not recorded", route: "restore", body: confirm, status: 202, claimed: true, dispatched: true,
			edit: func(w *restoreWorld) { w.store.runningErr = errors.New("db down") }},
		{name: "check", route: "check", status: 200, dispatched: false},
		{name: "check does not audit a refusal that is not for the provider", route: "check", status: 409, slug: "machine_running",
			edit: func(w *restoreWorld) { w.back.status = "running" }},
		{name: "check with restores off for the machine", route: "check", status: 409, slug: "needs_provider", reason: reasonRestoresOff,
			edit: func(w *restoreWorld) { w.m.Row.RestoreLimit = 0 }},
		{name: "a member without the permission", route: "restore", body: confirm, status: 403,
			edit: func(w *restoreWorld) {
				w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{string(portal.BackupRead)}
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newRestoreWorld(t)
			if tc.edit != nil {
				tc.edit(w)
			}
			w.mount(t)
			status, out, raw := w.do(t, tc.route, tc.backup, tc.body)
			if status != tc.status || tc.slug != "" && out["slug"] != tc.slug {
				t.Fatalf("answer %d %s, want %d %s", status, raw, tc.status, tc.slug)
			}
			if got := len(w.store.claims) > 0; got != tc.claimed {
				t.Errorf("claim made = %v, want %v", got, tc.claimed)
			}
			if got := slices.Contains(w.store.released, w.store.claimID) && w.store.claimID != uuid.Nil; got != tc.released {
				t.Errorf("claim released = %v, want %v", got, tc.released)
			}
			if got := len(w.back.sent) > 0; got != tc.dispatched {
				t.Errorf("sent to Proxmox = %v, want %v", got, tc.dispatched)
			}
			refusals := 0
			for _, a := range w.back.audits {
				if strings.HasPrefix(a, "portal_restore_refused ") {
					refusals++
					if tc.reason == "" || !strings.Contains(a, `"reason":"`+tc.reason+`"`) || !strings.Contains(a, `"via":"portal"`) || !strings.Contains(a, `"code":"`+tc.slug+`"`) || !strings.Contains(a, `"phase":"`+tc.route+`"`) {
						t.Errorf("refusal audit %s, want reason %q and code %q", a, tc.reason, tc.slug)
					}
				}
			}
			if wantAudit := tc.reason != ""; (refusals == 1) != wantAudit {
				t.Errorf("%d refusal audit rows (%v), want one: %v", refusals, w.back.audits, wantAudit)
			}
		})
	}
}

// The success path as Proxmox and the row see it: the form the staff restore builds with force and
// nothing that would start, keep an identity or restore live; before holds what finalize needs; the
// task is tracked as the portal's.
func TestPortalRestoreDispatch(t *testing.T) {
	t.Parallel()
	w := newRestoreWorld(t)
	w.store.defaults.RestoreBWLimit = 2048
	w.back.pending = maps.Clone(w.back.cfg)
	w.back.pending["ide2"] = "none,media=cdrom" // the provider took the disc out since the backup
	w.back.fw = portalrestore.Firewall{
		Options: map[string]string{"policy_in": "DROP"},
		Rules:   []portalrestore.FirewallRule{{Type: "in", Action: "ACCEPT", Dport: "22"}},
	}
	w.mount(t)
	status, out, raw := w.do(t, "restore", nil, `{"confirm_name":"linux01"}`)
	restore, _ := out["restore"].(map[string]any)
	if status != 202 || restore["state"] != "running" || restore["backup_time"] != restoreTime.Format(time.RFC3339) || restore["id"] != w.store.claimID.String() || len(restore) != 3 {
		t.Fatalf("answer %d %s", status, raw)
	}
	if len(w.back.sent) != 1 {
		t.Fatalf("sent %d restores", len(w.back.sent))
	}
	bw := 2048
	want := proxmox.RestoreParams{VMID: portaltest.Vmid, Archive: restoreVolid, Force: true, BWLimit: &bw}
	got := w.back.sent[0]
	if got.VMID != want.VMID || got.Archive != want.Archive || !got.Force || got.BWLimit == nil || *got.BWLimit != bw ||
		got.Storage != "" || got.Start || got.Unique || got.AllowIdentityMismatch || got.LiveRestore {
		t.Errorf("params = %+v, want %+v and nothing else", got, want)
	}
	if w.back.sentExtra["backup_time"] != restoreTime.Format(time.RFC3339) || w.back.sentExtra["volid"] != restoreVolid ||
		w.back.sentExtra["restore_id"] != w.store.claimID.String() {
		t.Errorf("task details = %v", w.back.sentExtra)
	}
	if !strings.HasPrefix(w.store.upid, "UPID:") || len(w.store.released) != 0 {
		t.Errorf("row: upid %q, released %v; want the task on it and nothing deleted", w.store.upid, w.store.released)
	}
	before, err := portalrestore.ParseBefore(w.store.before)
	if err != nil {
		t.Fatal(err)
	}
	if before.Digest != "digest-1" || before.Description != "the provider's note" || before.Tags != "web;prod" || before.Facts.UID != restoreUID ||
		before.Firewall.Options["policy_in"] != "DROP" || len(before.Firewall.Rules) != 1 ||
		before.CDROMs == nil || before.CDROMs.Drives["ide2"] != "none,media=cdrom" || before.CDROMs.Boot != "order=scsi0" {
		t.Errorf("before = %s", w.store.before)
	}
	if strings.Contains(string(w.store.before), "plainsecret") {
		t.Error("before holds the backup's password")
	}
	if c := w.store.claims[0]; c.BackupID != w.fact || c.Volid != restoreVolid || c.Concurrency != 2 || !c.BackupTime.Equal(restoreTime) {
		t.Errorf("claim = %+v", c)
	}
}

// A container's restore through the real client: every read is the container's own path, and the call
// carries exactly the fields a token's restore over a container needs, its one storage among them.
func TestPortalRestoreOfAContainer(t *testing.T) {
	t.Parallel()
	w := newRestoreWorld(t)
	const volid = "store-sentinel:backup/vzdump-lxc-987654321.tar.zst"
	const text = "#the provider's note\nhostname: linux01\nmemory: 512\nmeta: uid=" + restoreUID + "\n" +
		"mp0: store01:subvol-987654321-disk-1,mp=/srv,backup=1,size=4G\nrootfs: store01:subvol-987654321-disk-0,size=8G\nunprivileged: 1\n"
	cfg, err := portal.ParseBackupConfig(text)
	if err != nil {
		t.Fatal(err)
	}
	facts, _ := json.Marshal(portal.FactsFromConfig(cfg, portal.GuestLXC))
	w.m.VM.Type, w.m.Row.GuestType, w.store.scope.GuestType = "lxc", "lxc", "lxc"
	w.store.archives[0].GuestType, w.store.archives[0].Volid = "lxc", volid
	w.store.facts[0].GuestType, w.store.facts[0].Volid, w.store.facts[0].Facts = "lxc", volid, facts
	w.store.defaults.RestoreBWLimit = 2048

	const config = `{"hostname":"linux01","memory":512,"meta":"uid=` + restoreUID + `","description":"the provider's note\n","digest":"digest-1",` +
		`"mp0":"store01:subvol-987654321-disk-1,mp=/srv,backup=1,size=4G","rootfs":"store01:subvol-987654321-disk-0,size=8G","unprivileged":1}`
	guest := "/nodes/pve-01/lxc/987654321"
	extract, _ := json.Marshal(text)
	answers := map[string]string{
		"GET /nodes/pve-01/lxc":    `[{"vmid":987654321,"status":"stopped"}]`,
		"GET " + guest + "/config": config, "GET " + guest + "/snapshot": `[{"name":"current"}]`,
		"GET /cluster/ha/resources":              `[{"sid":"ct:987654321","state":"started"}]`,
		"GET " + guest + "/firewall/options":     `{"enable":1}`,
		"GET " + guest + "/firewall/rules":       `[]`,
		"GET " + guest + "/firewall/aliases":     `[]`,
		"GET " + guest + "/firewall/ipset":       `[]`,
		"GET /nodes/pve-01/vzdump/extractconfig": string(extract),
		"POST /nodes/pve-01/lxc":                 `"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:vzrestore:987654321:nexara@pve:"`,
	}
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body, ok := answers[r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api2/json")]
		mu.Unlock()
		if !ok {
			t.Errorf("asked Proxmox %s %s", r.Method, r.URL.Path)
			http.Error(rw, "no", http.StatusNotImplemented)
			return
		}
		if r.Method != http.MethodGet {
			_ = r.ParseForm()
			mu.Lock()
			sent = append(sent, r.PostForm.Encode())
			mu.Unlock()
		}
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"data":` + body + `}`))
	}))
	t.Cleanup(srv.Close)
	secret, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
	if err != nil {
		t.Fatal(err)
	}
	cluster := db.Cluster{ID: portaltest.ClusterID, Name: "cluster01", ApiUrl: srv.URL, TokenID: "user@pam!test", TokenSecretEncrypted: secret, IsActive: true}
	w.cache = proxmox.NewClientCache(pathParamCacheQueries{cluster: cluster}, pathParamEncKey, nil, nil)
	dbtx := &pbsUPIDDBTX{}
	dbtx.allow("GetNode", db.Node{ID: portaltest.NodeID, Name: "pve-01"})
	dbtx.allow("GetCluster", cluster)
	dbtx.allow("InsertTaskHistory", db.TaskHistory{})
	q := db.New(dbtx)
	w.proxmox = &portalRestoreProxmox{guests: &portalGuestBackend{queries: q, encryptionKey: pathParamEncKey}, q: q}
	w.mount(t)

	if status, _, raw := w.do(t, "restore", nil, `{"confirm_name":"linux01"}`); status != 409 || !strings.Contains(raw, "needs_provider") {
		t.Errorf("HA would start the container during its restore: answer %d %s", status, raw)
	}
	mu.Lock()
	answers["GET /cluster/ha/resources"] = `[{"sid":"vm:987654321","state":"started"}]`
	mu.Unlock()
	audited := len(dbtx.auditInserts(t))
	if status, _, raw := w.do(t, "restore", nil, `{"confirm_name":"linux01"}`); status != 202 {
		t.Fatalf("answer %d %s; audits %+v", status, raw, dbtx.auditInserts(t))
	}
	want := url.Values{"vmid": {"987654321"}, "ostemplate": {volid}, "restore": {"1"}, "force": {"1"}, "storage": {"store01"}, "bwlimit": {"2048"}}.Encode()
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || sent[0] != want {
		t.Errorf("sent %v, want only %s", sent, want)
	}
	if a := dbtx.auditInserts(t)[audited:]; len(a) != 1 || a[0].ResourceType != "container" || a[0].Action != "backup_restored" {
		t.Errorf("audit rows %+v, want the container's restore", a)
	}
	before, err := portalrestore.ParseBefore(w.store.before)
	if err != nil || before.Facts.GuestType != "lxc" || before.Description != "the provider's note\n" || before.Firewall.Options["enable"] != "1" ||
		!maps.Equal(before.Volumes, map[string]string{"rootfs": "store01:subvol-987654321-disk-0", "mp0": "store01:subvol-987654321-disk-1"}) {
		t.Errorf("before = %s, %v", w.store.before, err)
	}
}

// A check over a failed restore's placeholder compares against that restore's before, and the check's
// answer says how many of the portal's own snapshots a restore deletes.
func TestPortalRestoreCheckAnswer(t *testing.T) {
	t.Parallel()
	w := newRestoreWorld(t)
	w.back.snaps = []proxmox.Snapshot{{Name: "current"}, {Name: "portal-20261201"}, {Name: "portal-previous-owner"}}
	w.store.snapRows = []db.ListPortalSnapshotsRow{
		{Name: "portal-20261201", State: "present", CreatedAt: restoreTime},
		{Name: "portal-previous-owner", State: "present", CreatedAt: restoreTime.Add(-48 * time.Hour)}, // before the tenure: the provider's now
	}
	w.mount(t)
	if status, _, raw := w.do(t, "check", nil, ``); status != 409 || !strings.Contains(raw, "provider_snapshots") {
		t.Fatalf("a previous tenure's snapshot is the provider's: %d %s", status, raw)
	}
	w.store.snapRows[1].CreatedAt = restoreTime
	if status, out, raw := w.do(t, "check", nil, ``); status != 200 || out["ok"] != true || out["snapshots"] != float64(2) || len(out) != 2 {
		t.Fatalf("check = %d %s, want ok and the two snapshots a restore deletes", status, raw)
	}
}

type fakeClaimTx struct {
	slots    db.CountPortalRestoreSlotsRow
	limit    int32
	owner    pgtype.UUID
	flagged  bool
	gone     bool
	insertEr error
	log      []string
	blocks   db.GetPortalBackupBlocksRestoreRow // a portal backup open on the machine, or the chosen one deleting
	asked    int32                              // the VMID the request resolved, where not the record's
}

func (f *fakeClaimTx) GetPortalBackupBlocksRestore(context.Context, db.GetPortalBackupBlocksRestoreParams) (db.GetPortalBackupBlocksRestoreRow, error) {
	f.log = append(f.log, "backups")
	return f.blocks, nil
}

func (f *fakeClaimTx) LockPortalMachineForRestore(context.Context, uuid.UUID) (db.LockPortalMachineForRestoreRow, error) {
	if f.gone {
		return db.LockPortalMachineForRestoreRow{}, pgx.ErrNoRows
	}
	f.log = append(f.log, "machine")
	return db.LockPortalMachineForRestoreRow{ID: uuid.New(), ClusterID: portaltest.ClusterID, Vmid: portaltest.Vmid, OwnerID: f.owner, RestoreLimit: f.limit, NeedsProvider: f.flagged}, nil
}
func (f *fakeClaimTx) LockPortalRestoreOwner(context.Context, string) error {
	f.log = append(f.log, "owner")
	return nil
}
func (f *fakeClaimTx) LockPortalRestoreCluster(context.Context, string) error {
	f.log = append(f.log, "cluster")
	return nil
}
func (f *fakeClaimTx) DeleteStalePortalRestoreClaims(context.Context, uuid.UUID) (int64, error) {
	f.log = append(f.log, "stale")
	return 0, nil
}
func (f *fakeClaimTx) CountPortalRestoreSlots(context.Context, db.CountPortalRestoreSlotsParams) (db.CountPortalRestoreSlotsRow, error) {
	f.log = append(f.log, "count")
	return f.slots, nil
}
func (f *fakeClaimTx) InsertPortalRestoreClaim(context.Context, db.InsertPortalRestoreClaimParams) (uuid.UUID, error) {
	f.log = append(f.log, "insert")
	return uuid.New(), f.insertEr
}

// The caps of plan §8.3 step 2, in the order the table gives them, read under the locks in their one
// order (machine, owner, cluster) after the stale claims are dropped; a refusal inserts nothing.
func TestClaimPortalRestore(t *testing.T) {
	t.Parallel()
	owner := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	tests := []struct {
		name   string
		tx     fakeClaimTx
		want   portal.Code
		reason string
	}{
		{"free", fakeClaimTx{limit: 3}, "", ""},
		{"free at the limit minus one", fakeClaimTx{limit: 3, slots: db.CountPortalRestoreSlotsRow{Today: 2, ClusterOpen: 1}}, "", ""},
		{"this machine has one open", fakeClaimTx{limit: 3, slots: db.CountPortalRestoreSlotsRow{MachineOpen: 1, OwnerOpen: 1}}, codeRestoreRunning, reasonOpenRestore},
		{"the machine waits for staff", fakeClaimTx{limit: 3, flagged: true}, portal.CodeNeedsProvider, reasonNeedsAttention},
		{"this machine has one open and is flagged", fakeClaimTx{limit: 3, flagged: true, slots: db.CountPortalRestoreSlotsRow{MachineOpen: 1}}, codeRestoreRunning, reasonOpenRestore},
		{"a portal backup is open on the machine", fakeClaimTx{limit: 3, blocks: db.GetPortalBackupBlocksRestoreRow{BackupOpen: true}}, portal.CodeMachineBusy, reasonBackupOpen},
		{"the chosen backup is being deleted", fakeClaimTx{limit: 3, blocks: db.GetPortalBackupBlocksRestoreRow{BackupDeleting: true}}, codeBackupDeleting, reasonBackupDeleting},
		{"a restore open wins over a backup open", fakeClaimTx{limit: 3, blocks: db.GetPortalBackupBlocksRestoreRow{BackupOpen: true}, slots: db.CountPortalRestoreSlotsRow{MachineOpen: 1}}, codeRestoreRunning, reasonOpenRestore},
		{"the owner has another open", fakeClaimTx{limit: 3, slots: db.CountPortalRestoreSlotsRow{OwnerOpen: 1}}, codeRestoresBusy, reasonOwnerBusy},
		{"restores off", fakeClaimTx{limit: 0}, portal.CodeNeedsProvider, reasonRestoresOff},
		{"the day's limit", fakeClaimTx{limit: 3, slots: db.CountPortalRestoreSlotsRow{Today: 3}}, codeTooManyRestores, reasonDayLimit},
		{"the day's limit of one", fakeClaimTx{limit: 1, slots: db.CountPortalRestoreSlotsRow{Today: 1}}, codeTooManyRestores, reasonDayLimit},
		{"the cluster's cap", fakeClaimTx{limit: 3, slots: db.CountPortalRestoreSlotsRow{ClusterOpen: 2}}, codeRestoresBusy, reasonClusterBusy},
		{"the one-open index says no", fakeClaimTx{limit: 3, insertEr: &pgconn.PgError{Code: "23505"}}, codeRestoreRunning, reasonOpenRestore},
		{"the record was detached", fakeClaimTx{gone: true}, portal.CodeMachineBusy, "record_detached"},
		{"the record moved since the request resolved it", fakeClaimTx{limit: 3, asked: portaltest.Vmid + 1}, portal.CodeMachineBusy, reasonMoved},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.tx.owner = owner
			got, err := claimPortalRestore(context.Background(), &tc.tx, portalRestoreClaim{Concurrency: 2,
				ClusterID: portaltest.ClusterID, Vmid: cmp.Or(tc.tx.asked, portaltest.Vmid)})
			if err != nil || got.Code != tc.want || got.Reason != tc.reason || (tc.want == "") != (got.ID != uuid.Nil) {
				t.Fatalf("claim = %+v, %v; want %q %q", got, err, tc.want, tc.reason)
			}
			if inserted := slices.Contains(tc.tx.log, "insert"); inserted != (tc.want == "" || tc.tx.insertEr != nil) {
				t.Errorf("insert ran = %v for %q: %v", inserted, tc.want, tc.tx.log)
			}
			if !tc.tx.gone && tc.tx.asked == 0 && !slices.Equal(tc.tx.log[:4], []string{"machine", "owner", "cluster", "stale"}) {
				t.Errorf("order = %v, want the locks (machine, owner, cluster) then the stale claims", tc.tx.log)
			}
		})
	}
}

// What is open on a machine answers 409 restore_running from every route the restore would collide
// with. (Power, console, password and the snapshots each carry this case in their own tables; the
// snapshots here, with their harness.)
func TestPortalSnapshotsRefuseWhileARestoreIsOpen(t *testing.T) {
	t.Parallel()
	// A flagged machine holds a rollback too (a snapshot with memory starts it).
	{
		w := newSnapWorld(t)
		w.m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: restoreTime, Valid: true}
		status, out, raw := w.do(t, "POST", "/snapshots/portal-1/rollback", ``)
		if status != 409 || out["slug"] != "needs_provider" || len(w.back.rolled) != 0 {
			t.Errorf("flagged rollback = %d %s, want 409 needs_provider and nothing sent", status, raw)
		}
	}
	for _, tc := range []struct{ method, suffix, body string }{
		{"POST", "/snapshots", `{}`},
		{"POST", "/snapshots/portal-1/rollback", ``},
		{"DELETE", "/snapshots/portal-1", ``},
	} {
		w := newSnapWorld(t)
		w.m.Restore = openRestoreRow()
		status, out, raw := w.do(t, tc.method, tc.suffix, tc.body)
		if status != 409 || out["slug"] != "restore_running" || len(w.back.created)+len(w.back.rolled)+len(w.back.deleted) != 0 {
			t.Errorf("%s %s = %d %s, want 409 restore_running and nothing sent", tc.method, tc.suffix, status, raw)
		}
	}
}

// The fixed answers are exactly the plan's table, and the core's own codes agree with it on status.
func TestPortalRestoreAnswersAreTheFixedTable(t *testing.T) {
	t.Parallel()
	want := map[portal.Code]int{
		"backup_not_found": 404, "machine_running": 409, "machine_busy": 409, "restore_running": 409, "changed_since_backup": 409,
		"provider_snapshots": 409, "needs_provider": 409, "unavailable_now": 409, "backup_unavailable": 409, "confirm_mismatch": 422,
		"too_many_restores": 429, "restores_busy": 429, "check_failed": 503, "backup_deleting": 409,
	}
	if len(portalRestoreAnswers) != len(want) {
		t.Errorf("%d answers, want the table's %d", len(portalRestoreAnswers), len(want))
	}
	for code, status := range want {
		if a, ok := portalRestoreAnswers[code]; !ok || a.status != status || a.text == "" {
			t.Errorf("%s: %+v, want status %d", code, a, status)
		}
	}
	for _, code := range []portal.Code{portal.CodeBackupNotFound, portal.CodeMachineRunning, portal.CodeNeedsProvider, portal.CodeCheckFailed} {
		if portal.Code.HTTPStatus(code) != portalRestoreAnswers[code].status {
			t.Errorf("%s: the core says %d, the route %d", code, code.HTTPStatus(), portalRestoreAnswers[code].status)
		}
	}
}

// A retry over a failed restore's placeholder records the failed restore's own facts, description and
// tags as before, not the placeholder's (finalize would put the placeholder's back), and keeps the
// guest's digest and firewall as they are now.
func TestPortalRestoreOverAPlaceholderKeepsThePriorBefore(t *testing.T) {
	t.Parallel()
	w := newRestoreWorld(t)
	placeholderWorld(w, map[string]string{"policy_in": "DROP"})
	prior := *w.store.placeholder
	w.mount(t)
	if status, _, raw := w.do(t, "restore", nil, `{"confirm_name":"linux01"}`); status != 202 {
		t.Fatalf("answer %d %s", status, raw)
	}
	got, err := portalrestore.ParseBefore(w.store.before)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != "the provider's note" || got.Tags != "web;prod" || len(got.Facts.Disks) != len(prior.Facts.Disks) || len(got.Facts.Disks) == 0 ||
		got.CDROMs == nil || got.CDROMs.Boot != "order=scsi0" || got.Digest != "digest-ph" || got.Firewall.Options["policy_in"] != "DROP" {
		t.Errorf("before = %s, want the prior facts, description, tags and CD-ROM drives, with the live digest and firewall", w.store.before)
	}
}
