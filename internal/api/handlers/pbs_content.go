package handlers

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// ListNamespaces handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/namespaces:
// the datastore's namespaces from parent down, max_depth levels, read live.
// Neither is sent to PBS unless the caller named it; an empty parent is the
// root, which PBS lists by default.
func (h *BackupHandler) ListNamespaces(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	parent, _ := p.OptString("parent")
	namespaces, err := client.ListNamespaces(c.Context(), p.String("store"), parent, optIntPtr(p.OptInt("max_depth")))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, namespaces)
}

// pbsNSLabel names a namespace in a task's description; the root has no name.
func pbsNSLabel(ns string) string {
	if ns == "" {
		return "the root namespace"
	}
	return ns
}

// pbsNamespaceAuditDetails labels a namespace's audit row <store>/<ns>.
func pbsNamespaceAuditDetails(store, ns string) map[string]any {
	return map[string]any{"ns": ns, "resource_name": store + "/" + ns}
}

// pbsPartialRemovalPhrases are PBS's words for a removal it made in part: it
// removes what it can, then refuses for what it kept (protected snapshots,
// groups without delete-groups, directories the old locking left;
// api2/admin/namespace.rs delete_namespace, admin/datastore.rs delete_group).
var pbsPartialRemovalPhrases = []string{"partially deleted", "could not remove empty group"}

// pbsPartialRemoval is PBS's sentence when err is such a refusal, which is a
// removal too, and false for any other error, after which nothing was removed.
func pbsPartialRemoval(err error) (string, bool) {
	var apiErr *proxmox.APIError
	if !errors.As(err, &apiErr) {
		return "", false
	}
	msg := strings.ToLower(apiErr.Message)
	for _, phrase := range pbsPartialRemovalPhrases {
		if strings.Contains(msg, phrase) {
			return apiErr.Message, true
		}
	}
	return "", false
}

// dropCachedGroup takes a backup group PBS removed whole out of the snapshots
// the last sync stored, as DeleteSnapshot does for one: left, it stays offered
// until the next sync and a second removal fails on the PBS. A failure here is
// only that delay.
func (h *BackupHandler) dropCachedGroup(ctx context.Context, group db.DeletePBSGroupSnapshotsParams) {
	if err := h.queries.DeletePBSGroupSnapshots(ctx, group); err != nil {
		slog.Warn("drop a removed backup group from the cache", "pbs_id", group.PbsServerID, "error", err)
	}
}

// dropCachedNamespace is dropCachedGroup for every group the last sync stored
// in namespace ns of a datastore and below it, after PBS removed them with it.
func (h *BackupHandler) dropCachedNamespace(ctx context.Context, server db.ListPBSSnapshotsByDatastoreParams, ns string) {
	snapshots, err := h.queries.ListPBSSnapshotsByDatastore(ctx, server)
	if err != nil {
		slog.Warn("read the cache to drop a removed namespace", "pbs_id", server.PbsServerID, "error", err)
		return
	}
	dropped := map[db.DeletePBSGroupSnapshotsParams]bool{}
	for _, snap := range snapshots {
		if snap.Ns != ns && !strings.HasPrefix(snap.Ns, ns+"/") {
			continue
		}
		group := db.DeletePBSGroupSnapshotsParams{PbsServerID: server.PbsServerID, Datastore: server.Datastore,
			Ns: snap.Ns, BackupType: snap.BackupType, BackupID: snap.BackupID}
		if !dropped[group] {
			dropped[group] = true
			h.dropCachedGroup(ctx, group)
		}
	}
}

// CreateNamespace handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/namespaces,
// PBS's Add Namespace: name below parent, the root when it is left out.
func (h *BackupHandler) CreateNamespace(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store, name := p.String("store"), p.String("name")
	parent, _ := p.OptString("parent")
	created, err := client.CreateNamespace(c.Context(), store, parent, name)
	if err != nil {
		return mapProxmoxError(err)
	}
	// PBS answers the namespace it made: parent and name joined.
	ns := created
	if ns == "" {
		ns = name
		if parent != "" {
			ns = parent + "/" + name
		}
	}

	h.auditPBS(c, cluster, pbsID, store, "namespace_created", pbsNamespaceAuditDetails(store, ns))
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "namespace_created")
	return c.JSON(fiber.Map{"ns": ns})
}

// DeleteNamespace handles DELETE /api/v1/pbs-servers/:pbs_id/datastores/:store/namespaces,
// PBS's Destroy Namespace: ns and those below it, and with delete_groups every
// backup group there too. The root is refused by the declaration (and by
// the client), as PBS refuses it.
func (h *BackupHandler) DeleteNamespace(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store, ns := p.String("store"), p.String("ns")
	deleteGroups, _ := p.OptBool("delete_groups")
	err = client.DeleteNamespace(c.Context(), store, ns, deleteGroups)
	// PBS removes what it can before it refuses for the rest, so a removal in
	// part is recorded as one, with PBS's sentence, and still answered as its
	// refusal. Its remains are left to the next sync, which reads what is left.
	sentence, partial := pbsPartialRemoval(err)
	if err != nil && !partial {
		return mapProxmoxError(err)
	}

	details := pbsNamespaceAuditDetails(store, ns)
	details["delete_groups"] = deleteGroups
	if partial {
		details["partial"] = true
		details["error"] = sentence
	} else if deleteGroups {
		h.dropCachedNamespace(c.Context(), db.ListPBSSnapshotsByDatastoreParams{PbsServerID: pbsID, Datastore: store}, ns)
	}
	h.auditPBS(c, cluster, pbsID, store, "namespace_deleted", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "namespace_deleted")
	if partial {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}

// MoveNamespace handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/namespaces/move,
// PBS's Move Namespace (proxmox-backup 4.1.9), a task whose UPID it answers.
// Each option is sent only when the caller named it.
func (h *BackupHandler) MoveNamespace(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store := p.String("store")
	move := proxmox.PBSMoveNamespace{
		NS:           p.String("ns"),
		TargetNS:     p.String("target_ns"),
		MaxDepth:     optIntPtr(p.OptInt("max_depth")),
		MergeGroups:  optBoolPtr(p.OptBool("merge_groups")),
		DeleteSource: optBoolPtr(p.OptBool("delete_source")),
	}
	upid, err := client.MoveNamespace(c.Context(), store, move)
	if err != nil {
		return mapProxmoxError(err)
	}

	details := pbsNamespaceAuditDetails(store, move.NS)
	details["target_ns"] = move.TargetNS
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "namespace_moved",
		UPID: upid, Description: "Move namespace " + pbsNSLabel(move.NS) + " to " + pbsNSLabel(move.TargetNS) + " on datastore " + store, Extra: details})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "namespace_moved")
	return c.JSON(fiber.Map{"upid": upid})
}

// ListBackupGroups handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/groups:
// the backup groups of one namespace (the root when ns is left out), read live,
// with each one's note's first line, as PBS's Content view lists them.
func (h *BackupHandler) ListBackupGroups(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	groups, err := client.ListBackupGroups(c.Context(), p.String("store"), p.String("ns"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, groups)
}

// DeleteBackupGroup handles DELETE /api/v1/pbs-servers/:pbs_id/datastores/:store/groups:
// every snapshot of one group, named in the body. PBS keeps the protected ones
// and refuses in its own words once it has removed the rest.
func (h *BackupHandler) DeleteBackupGroup(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store, ns := p.String("store"), p.String("ns")
	backupType, backupID := p.String("backup_type"), p.String("backup_id")
	err = client.DeleteBackupGroup(c.Context(), store, ns, backupType, backupID)
	// PBS removes every unprotected snapshot before it refuses for the
	// protected ones: recorded as a removal, with its sentence, and still
	// answered as its refusal. What it kept is left to the next sync.
	sentence, partial := pbsPartialRemoval(err)
	if err != nil && !partial {
		return mapProxmoxError(err)
	}

	details := pbsGroupAuditDetails(store, ns, backupType, backupID)
	if partial {
		details["partial"] = true
		details["error"] = sentence
	} else {
		h.dropCachedGroup(c.Context(), db.DeletePBSGroupSnapshotsParams{PbsServerID: pbsID, Datastore: store,
			Ns: ns, BackupType: backupType, BackupID: backupID})
	}
	h.auditPBS(c, cluster, pbsID, store, "backup_group_deleted", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "backup_group_deleted")
	if partial {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}

// GetGroupNotes handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/groups/notes:
// a backup group's whole note, answered as {"comment"} as a snapshot's is.
func (h *BackupHandler) GetGroupNotes(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	notes, err := client.GetGroupNotes(c.Context(), p.String("store"), p.String("ns"),
		p.String("backup_type"), p.String("backup_id"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"comment": notes})
}

// ListGroupSnapshots handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/groups/snapshots:
// one backup group's snapshots, read live, with the files and key fingerprint
// the collected list does not keep, as PBS's Content view lists them.
func (h *BackupHandler) ListGroupSnapshots(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	snapshots, err := client.GetGroupSnapshots(c.Context(), p.String("store"), p.String("ns"),
		p.String("backup_type"), p.String("backup_id"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, snapshots)
}

// UpdateGroupNotes handles PUT /api/v1/pbs-servers/:pbs_id/datastores/:store/groups/notes:
// a backup group's whole note replaced.
func (h *BackupHandler) UpdateGroupNotes(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store, ns := p.String("store"), p.String("ns")
	backupType, backupID := p.String("backup_type"), p.String("backup_id")
	if err := client.UpdateGroupNotes(c.Context(), store, ns, backupType, backupID, p.String("comment")); err != nil {
		return mapProxmoxError(err)
	}

	// The comment itself is not recorded: a note is free text.
	h.auditPBS(c, cluster, pbsID, store, "backup_group_notes_updated", pbsGroupAuditDetails(store, ns, backupType, backupID))
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "backup_group_notes_updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// MoveBackupGroup handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/groups/move,
// PBS's Move Group (proxmox-backup 4.1.9), a task whose UPID it answers.
func (h *BackupHandler) MoveBackupGroup(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store := p.String("store")
	move := proxmox.PBSMoveGroup{
		NS:         p.String("ns"),
		BackupType: p.String("backup_type"),
		BackupID:   p.String("backup_id"),
		TargetNS:   p.String("target_ns"),
		MergeGroup: optBoolPtr(p.OptBool("merge_group")),
	}
	upid, err := client.MoveBackupGroup(c.Context(), store, move)
	if err != nil {
		return mapProxmoxError(err)
	}

	details := pbsGroupAuditDetails(store, move.NS, move.BackupType, move.BackupID)
	details["target_ns"] = move.TargetNS
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "backup_group_moved",
		UPID: upid, Description: "Move backup group " + move.BackupType + "/" + move.BackupID + " to " + pbsNSLabel(move.TargetNS) +
			" on datastore " + store, Extra: details})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "backup_group_moved")
	return c.JSON(fiber.Map{"upid": upid})
}

// pbsVerifyAuditDetails labels a verify's audit row by what it verifies: the
// namespace (<store>/<ns>; the datastore at the root), a group of it, or one
// snapshot.
func pbsVerifyAuditDetails(store string, verify proxmox.PBSVerify) map[string]any {
	if verify.BackupType == "" && verify.BackupID == "" {
		if verify.NS == "" {
			return map[string]any{}
		}
		return pbsNamespaceAuditDetails(store, verify.NS)
	}
	details := pbsGroupAuditDetails(store, verify.NS, verify.BackupType, verify.BackupID)
	if verify.BackupTime != 0 {
		details["backup_time"] = verify.BackupTime
	}
	return details
}

// VerifyDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/verify:
// PBS's Verify All of a namespace, and a group's or a snapshot's Verify, as a
// task whose UPID it answers. Each option is sent only when the caller named it.
func (h *BackupHandler) VerifyDatastore(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store := p.String("store")
	backupTime, _ := p.OptInt("backup_time")
	verify := proxmox.PBSVerify{
		NS:             p.String("ns"),
		BackupType:     p.String("backup_type"),
		BackupID:       p.String("backup_id"),
		BackupTime:     backupTime,
		IgnoreVerified: optBoolPtr(p.OptBool("ignore_verified")),
		OutdatedAfter:  optIntPtr(p.OptInt("outdated_after")),
		MaxDepth:       optIntPtr(p.OptInt("max_depth")),
		ReadThreads:    optIntPtr(p.OptInt("read_threads")),
		VerifyThreads:  optIntPtr(p.OptInt("verify_threads")),
	}
	upid, err := client.StartVerify(c.Context(), store, verify)
	if err != nil {
		return mapProxmoxError(err)
	}

	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "datastore_verify_started",
		UPID: upid, Description: "Verify datastore " + store, Extra: pbsVerifyAuditDetails(store, verify)})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_verify_started")
	return c.JSON(fiber.Map{"upid": upid})
}

// PruneAll handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/prune-datastore,
// PBS's Prune All: every group of ns and of the namespaces max_depth levels
// below it, as a task whose UPID it answers. A real prune removes snapshots and
// takes delete:backup, as deleting one does; a dry run only reports, in its
// task's log, and takes manage:backup (operator decision 4, 2026-11-26).
func (h *BackupHandler) PruneAll(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	dryRun := p.Bool("dry_run")
	var cluster pgtype.UUID
	if dryRun {
		cluster, err = h.requirePBSPerm(c, pbsID, "manage")
	} else {
		cluster, err = h.requirePBSPerm(c, pbsID, "delete")
	}
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	store := p.String("store")
	keeps := map[string]*int{}
	for _, key := range []string{"keep_last", "keep_hourly", "keep_daily", "keep_weekly", "keep_monthly", "keep_yearly"} {
		keeps[key] = optIntPtr(p.OptInt(key))
	}
	prune := proxmox.PBSPruneDatastore{
		NS:          p.String("ns"),
		MaxDepth:    optIntPtr(p.OptInt("max_depth")),
		KeepLast:    keeps["keep_last"],
		KeepHourly:  keeps["keep_hourly"],
		KeepDaily:   keeps["keep_daily"],
		KeepWeekly:  keeps["keep_weekly"],
		KeepMonthly: keeps["keep_monthly"],
		KeepYearly:  keeps["keep_yearly"],
		DryRun:      dryRun,
	}
	upid, err := client.StartPruneDatastore(c.Context(), store, prune)
	if err != nil {
		return mapProxmoxError(err)
	}

	// A dry run changes nothing, and writes no row, as the per-group one.
	if !dryRun {
		details := map[string]any{}
		if prune.NS != "" {
			details = pbsNamespaceAuditDetails(store, prune.NS)
		}
		if prune.MaxDepth != nil {
			details["max_depth"] = *prune.MaxDepth
		}
		for key, keep := range keeps {
			if keep != nil {
				details[key] = *keep
			}
		}
		h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "datastore_prune_started",
			UPID: upid, Description: "Prune datastore " + store, Extra: details})
		h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_prune_started")
	}
	return c.JSON(fiber.Map{"upid": upid})
}
