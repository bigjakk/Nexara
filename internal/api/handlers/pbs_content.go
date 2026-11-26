package handlers

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/gofiber/fiber/v3"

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
	details["pbs_upid"] = upid
	h.auditPBS(c, cluster, pbsID, store, "namespace_moved", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "namespace_moved")
	return c.JSON(fiber.Map{"upid": upid})
}
