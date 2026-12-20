import { Fragment, useRef, useState } from "react";
import { Pencil, Plus, Trash2, X } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  QueryFailureNote,
  QueryStateNotice,
} from "@/components/QueryStateNotice";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  useClusterDirMappings,
  useCreateDirMapping,
  useDeleteDirMapping,
  useDirMappingsSettled,
  useUpdateDirMapping,
  type ClusterDirMapping,
} from "../api/mapping-queries";
import { useMappingRowHolds } from "../hooks/useMappingRowHolds";
import { usePinnedMapping } from "../hooks/usePinnedMapping";
import {
  buildDirMappingEntry,
  dirMappingNodes,
  dirPathProblem,
  parseDirMappingEntry,
} from "../lib/dir-mapping";
import { isConflict, workLabel } from "../lib/mapping-edits";
import {
  characterCount,
  cleanDeviceText,
  MAPPING_ID_PATTERN,
} from "../lib/usb-mapping";
import { NodeCheckResult } from "./NodeCheckResult";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs transition-colors focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/** Proxmox's cap on a mapping's comment (src/PVE/Mapping/Dir.pm). */
const DESCRIPTION_MAX = 4096;

/** Why a save, removal or delete came back 409: the digest covers the file. */
const CONFLICT_NOTE =
  "The cluster's directory mappings changed since this was loaded — a change to any directory mapping counts, not only to this one.";

interface ShownEntry {
  raw: string;
  node: string;
  path: string;
}

function shownEntries(map: readonly string[]): ShownEntry[] {
  return map
    .map((raw) => ({ raw, ...parseDirMappingEntry(raw) }))
    .sort((a, b) => a.node.localeCompare(b.node));
}

type EditTarget =
  | { kind: "add-entry"; mapping: ClusterDirMapping }
  | { kind: "edit-entry"; mapping: ClusterDirMapping; entry: ShownEntry }
  | { kind: "comment"; mapping: ClusterDirMapping };

/**
 * The cluster's directory mappings — host directories a VM's virtiofs device
 * shares by id — each with its node entries and Proxmox's check of each on its
 * own node, and, with manage:cluster, the actions that change them. Every
 * change is a compare-and-swap on the listing's digest, pinned when a dialog
 * opens (usePinnedMapping), as the USB card does.
 */
export function DirMappingsCard({ clusterId }: { clusterId: string }) {
  const { canManage } = usePermissions();
  const canEdit = canManage("cluster");
  const listQuery = useClusterDirMappings(clusterId);
  const nodesQuery = useClusterNodes(clusterId);
  const updateMapping = useUpdateDirMapping(clusterId);
  const deleteMapping = useDeleteDirMapping(clusterId);
  const settled = useDirMappingsSettled(clusterId);
  const regionRef = useRef<HTMLDivElement>(null);
  const confirmed = useRef(false);
  const { holdRow, workFor } = useMappingRowHolds(settled);

  const [creating, setCreating] = useState(false);
  const [edit, setEdit] = useState<EditTarget | null>(null);
  const [removeTarget, setRemoveTarget] = useState<{
    mapping: ClusterDirMapping;
    entry: ShownEntry;
  } | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<{
    mapping: ClusterDirMapping;
    lastEntry: boolean;
  } | null>(null);
  const [actionError, setActionError] = useState("");

  const mappings = [...(listQuery.data ?? [])].sort((a, b) =>
    a.id.localeCompare(b.id),
  );
  const clusterNodes = (nodesQuery.data ?? [])
    .map((n) => n.name)
    .sort((a, b) => a.localeCompare(b));
  const focusFallback = () => regionRef.current;

  const focusAfterConfirm = (event: Event) => {
    if (!confirmed.current) return;
    confirmed.current = false;
    event.preventDefault();
    regionRef.current?.focus();
  };

  const openEdit = (target: EditTarget) => {
    setActionError("");
    setEdit(target);
  };

  const confirmRemove = (mapping: ClusterDirMapping, entry: ShownEntry) => {
    const index = mapping.map.indexOf(entry.raw);
    if (index < 0) return;
    confirmed.current = true;
    holdRow(
      mapping.id,
      "removing",
      updateMapping
        .mutateAsync({
          id: mapping.id,
          map: mapping.map.filter((_, i) => i !== index),
          digest: mapping.digest,
        })
        .catch((err: unknown) => {
          setActionError(
            isConflict(err)
              ? `Nothing was removed from ${mapping.id}. ${CONFLICT_NOTE} The mappings have been reloaded; check the entry and remove it again.`
              : `Could not remove the entry from ${mapping.id}: ${describeError(err) || "the request failed."}`,
          );
        }),
    );
  };

  const confirmDelete = (mapping: ClusterDirMapping) => {
    confirmed.current = true;
    holdRow(
      mapping.id,
      "deleting",
      deleteMapping
        .mutateAsync({ id: mapping.id, digest: mapping.digest })
        .catch((err: unknown) => {
          setActionError(
            isConflict(err)
              ? `Nothing was deleted. ${CONFLICT_NOTE} The mappings have been reloaded; check ${mapping.id} and delete it again.`
              : `Could not delete ${mapping.id}: ${describeError(err) || "the request failed."}`,
          );
        }),
    );
  };

  return (
    <Panel
      flush
      title="Directories"
      aside={
        mappings.length === 0
          ? undefined
          : `${String(mappings.length)} ${mappings.length === 1 ? "mapping" : "mappings"}`
      }
      actions={
        canEdit ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setActionError("");
              setCreating(true);
            }}
          >
            <Plus className="h-4 w-4" />
            Add mapping
          </Button>
        ) : undefined
      }
    >
      <div className="max-w-[80ch] space-y-1 px-[18px] pb-3 text-sm text-muted-foreground">
        <p>
          A VM shares a host directory through a virtiofs device by the
          mapping&apos;s name. Each node needs its own entry, and the directory
          must exist there.
        </p>
        {!canEdit && (
          <p className="text-[12.5px]">
            Viewing only: changing mappings needs the Manage Cluster permission.
          </p>
        )}
      </div>
      <div
        ref={regionRef}
        role="region"
        aria-label="Directory mappings"
        tabIndex={-1}
        className="space-y-3 outline-none"
      >
        {actionError !== "" && (
          <div
            role="alert"
            className="mx-[18px] flex items-start gap-2 rounded-[8px] bg-destructive/[0.08] px-3.5 py-2.5 text-sm"
          >
            <p className="min-w-0 flex-1 [overflow-wrap:anywhere]">
              {actionError}
            </p>
            <button
              type="button"
              aria-label="Dismiss"
              className="shrink-0 opacity-70 hover:opacity-100"
              onClick={() => {
                setActionError("");
              }}
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        )}
        {mappings.length > 0 ? (
          <>
            <QueryFailureNote
              query={listQuery}
              subject="the directory mappings"
              className="px-[18px]"
            />
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Node</TableHead>
                  <TableHead>Path</TableHead>
                  <TableHead>Status</TableHead>
                  {canEdit && (
                    <TableHead className="w-0">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  )}
                </TableRow>
              </TableHeader>
              <TableBody>
                {mappings.map((m) => (
                  <MappingRows
                    key={m.id}
                    clusterId={clusterId}
                    mapping={m}
                    canEdit={canEdit}
                    clusterNodes={clusterNodes}
                    working={workFor(m.id)}
                    onEdit={openEdit}
                    onDelete={() => {
                      setActionError("");
                      setDeleteTarget({ mapping: m, lastEntry: false });
                    }}
                    onRemove={(entry) => {
                      setActionError("");
                      if (m.map.length === 1) {
                        // Proxmox's own UI deletes a mapping rather than
                        // empty it, and the server refuses an empty list.
                        setDeleteTarget({ mapping: m, lastEntry: true });
                      } else {
                        setRemoveTarget({ mapping: m, entry });
                      }
                    }}
                  />
                ))}
              </TableBody>
            </Table>
          </>
        ) : (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={listQuery}
              subject="the directory mappings"
              empty="This cluster has no directory mappings yet."
            />
          </div>
        )}
      </div>

      {creating && (
        <NewMappingDialog
          clusterId={clusterId}
          clusterNodes={clusterNodes}
          onClose={() => {
            setCreating(false);
          }}
          fallbackFocus={focusFallback}
        />
      )}
      {edit !== null && (
        <EditMappingDialog
          clusterId={clusterId}
          target={edit}
          clusterNodes={clusterNodes}
          onSaved={(id) => {
            holdRow(id, "saving", Promise.resolve());
          }}
          onClose={() => {
            setEdit(null);
          }}
          fallbackFocus={focusFallback}
        />
      )}
      <ConfirmDeleteDialog
        target={removeTarget}
        onClose={() => {
          setRemoveTarget(null);
        }}
        onConfirm={({ mapping, entry }) => {
          confirmRemove(mapping, entry);
        }}
        title={({ mapping, entry }) =>
          `Remove ${entry.node}'s entry from ${mapping.id}?`
        }
        description={({ mapping, entry }) =>
          `A VM using ${mapping.id} will not start on ${entry.node} until the mapping has an entry for it again. The mapping's other entries stay.`
        }
        confirmLabel="Remove entry"
        onCloseAutoFocus={focusAfterConfirm}
      />
      <ConfirmDeleteDialog
        target={deleteTarget}
        onClose={() => {
          setDeleteTarget(null);
        }}
        onConfirm={({ mapping }) => {
          confirmDelete(mapping);
        }}
        title={({ mapping }) => `Delete directory mapping ${mapping.id}?`}
        description={({ mapping, lastEntry }) =>
          `${lastEntry ? "This is the mapping's only entry, so removing it deletes the mapping. " : ""}A VM with a virtiofs device using ${mapping.id} will not start until a mapping of that name exists again.`
        }
        confirmLabel="Delete mapping"
        onCloseAutoFocus={focusAfterConfirm}
      />
    </Panel>
  );
}

function MappingRows({
  clusterId,
  mapping,
  canEdit,
  clusterNodes,
  working,
  onEdit,
  onDelete,
  onRemove,
}: {
  clusterId: string;
  mapping: ClusterDirMapping;
  canEdit: boolean;
  clusterNodes: string[];
  working: keyof typeof workLabel | undefined;
  onEdit: (target: EditTarget) => void;
  onDelete: () => void;
  onRemove: (entry: ShownEntry) => void;
}) {
  const entries = shownEntries(mapping.map);
  const taken = dirMappingNodes(mapping.map);
  const description = cleanDeviceText(mapping.description);
  const addressable = MAPPING_ID_PATTERN.test(mapping.id);
  const actions = canEdit && addressable;
  const nodeFree =
    clusterNodes.length === 0 || clusterNodes.some((n) => !taken.has(n));
  const busy = working !== undefined;

  return (
    <Fragment>
      <TableRow className="bg-foreground/[0.03] hover:bg-foreground/[0.03]">
        <TableCell colSpan={3}>
          <span className="font-mono font-medium">{mapping.id}</span>
          {addressable && (
            <ClusterHistoryButton
              history={clusterHistories.dirMapping(clusterId, mapping.id)}
              title={mapping.id}
            />
          )}
          {description !== "" && (
            <span className="ml-2 text-muted-foreground">{description}</span>
          )}
          {working !== undefined && (
            <span className="ml-2 text-xs text-muted-foreground">
              {workLabel[working]}
            </span>
          )}
          {!addressable && (
            <span className="block text-xs text-amber-700 dark:text-amber-400">
              Nexara manages mapping names of up to 128 characters. Change this
              one in the Proxmox web UI.
            </span>
          )}
        </TableCell>
        {canEdit && (
          <TableCell className="text-right whitespace-nowrap">
            {actions && (
              <div className="flex justify-end gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={!nodeFree || busy}
                  onClick={() => {
                    onEdit({ kind: "add-entry", mapping });
                  }}
                >
                  <Plus className="h-3.5 w-3.5" />
                  Add entry
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  onClick={() => {
                    onEdit({ kind: "comment", mapping });
                  }}
                >
                  <Pencil className="h-3.5 w-3.5" />
                  Edit comment
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  className="text-muted-foreground hover:text-destructive"
                  disabled={busy}
                  onClick={onDelete}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  {working === "deleting" ? "Deleting…" : "Delete"}
                </Button>
              </div>
            )}
          </TableCell>
        )}
      </TableRow>
      {entries.map((e, i) => (
        <TableRow key={`${e.raw}#${String(i)}`}>
          <TableCell className="pl-9">{e.node || "—"}</TableCell>
          <TableCell>
            <span className="font-mono [overflow-wrap:anywhere]">
              {cleanDeviceText(e.path) || "—"}
            </span>
          </TableCell>
          <TableCell>
            {e.node === "" ? (
              <p className="text-xs text-destructive">
                This entry names no node, so no VM can use it.
              </p>
            ) : (
              <NodeCheckResult
                node={e.node}
                unchecked={mapping.unchecked}
                checks={mapping.node_checks}
              />
            )}
          </TableCell>
          {canEdit && (
            <TableCell className="text-right whitespace-nowrap">
              {actions && (
                <div className="flex justify-end gap-1">
                  {e.node !== "" && (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={busy}
                      onClick={() => {
                        onEdit({ kind: "edit-entry", mapping, entry: e });
                      }}
                    >
                      <Pencil className="h-3.5 w-3.5" />
                      Edit entry
                    </Button>
                  )}
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-muted-foreground hover:text-destructive"
                    disabled={busy}
                    onClick={() => {
                      onRemove(e);
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    Remove entry
                  </Button>
                </div>
              )}
            </TableCell>
          )}
        </TableRow>
      ))}
    </Fragment>
  );
}

// ---------------------------------------------------------------------------
// Add mapping
// ---------------------------------------------------------------------------

function NewMappingDialog({
  clusterId,
  clusterNodes,
  onClose,
  fallbackFocus,
}: {
  clusterId: string;
  clusterNodes: string[];
  onClose: () => void;
  fallbackFocus: () => HTMLElement | null;
}) {
  const create = useCreateDirMapping(clusterId);
  const settle = useSaveOutcome();
  const [name, setName] = useState("");
  const [node, setNode] = useState("");
  const [path, setPath] = useState("");
  const [comment, setComment] = useState("");
  const busy = create.isPending;

  const nameError =
    name !== "" && !MAPPING_ID_PATTERN.test(name)
      ? "2 to 128 characters: a letter, then letters, digits, _ or -."
      : "";
  const pathError = path !== "" ? dirPathProblem(path) : "";
  const commentError =
    characterCount(comment) > DESCRIPTION_MAX
      ? `At most ${String(DESCRIPTION_MAX)} characters.`
      : "";
  const canCreate =
    !busy &&
    name !== "" &&
    nameError === "" &&
    node !== "" &&
    path !== "" &&
    pathError === "" &&
    commentError === "";

  const clearError = () => {
    if (!create.isPending) create.reset();
  };

  function handleCreate() {
    if (!canCreate) return;
    settle(
      create.mutateAsync({
        mapping_id: name,
        node,
        path,
        ...(comment.trim() !== "" ? { description: comment.trim() } : {}),
      }),
      {
        action: `Creating directory mapping ${name}`,
        onSuccess: onClose,
        onError: () => undefined, // rendered below from create.error
      },
    );
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="max-w-md" fallbackFocus={fallbackFocus}>
        <DialogHeader>
          <DialogTitle>Add directory mapping</DialogTitle>
        </DialogHeader>
        <div className="grid gap-3">
          <div className="space-y-1">
            <Label htmlFor="new-dir-mapping-name" className="text-xs">
              Name
            </Label>
            <Input
              id="new-dir-mapping-name"
              value={name}
              disabled={busy}
              onChange={(e) => {
                setName(e.target.value);
                clearError();
              }}
              aria-invalid={nameError !== ""}
            />
            {nameError && (
              <p className="text-xs text-destructive">{nameError}</p>
            )}
          </div>
          <NodeAndPath
            idPrefix="new-dir-mapping"
            nodes={clusterNodes}
            node={node}
            onNodeChange={(v) => {
              setNode(v);
              clearError();
            }}
            path={path}
            onPathChange={(v) => {
              setPath(v);
              clearError();
            }}
            pathError={pathError}
            disabled={busy}
          />
          <div className="space-y-1">
            <Label htmlFor="new-dir-mapping-comment" className="text-xs">
              Comment
            </Label>
            <Input
              id="new-dir-mapping-comment"
              value={comment}
              disabled={busy}
              onChange={(e) => {
                setComment(e.target.value);
                clearError();
              }}
              aria-invalid={commentError !== ""}
            />
            {commentError && (
              <p className="text-xs text-destructive">{commentError}</p>
            )}
          </div>
          {create.isError && (
            <p className="text-xs text-destructive">
              {describeError(create.error) || "Could not create the mapping."}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={handleCreate} disabled={!canCreate}>
            {busy ? "Creating…" : "Create mapping"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** The node and path fields shared by Add mapping, Add entry and Edit entry. */
function NodeAndPath({
  idPrefix,
  nodes,
  node,
  onNodeChange,
  path,
  onPathChange,
  pathError,
  disabled,
}: {
  idPrefix: string;
  /** The nodes to pick from; null shows the node as fixed text. */
  nodes: string[] | null;
  node: string;
  onNodeChange: (node: string) => void;
  path: string;
  onPathChange: (path: string) => void;
  pathError: string;
  disabled: boolean;
}) {
  return (
    <>
      <div className="space-y-1">
        <Label htmlFor={`${idPrefix}-node`} className="text-xs">
          Node
        </Label>
        {nodes === null ? (
          <p id={`${idPrefix}-node`} className="text-sm">
            {node}
          </p>
        ) : (
          <select
            id={`${idPrefix}-node`}
            className={selectClass}
            value={node}
            disabled={disabled}
            onChange={(e) => {
              onNodeChange(e.target.value);
            }}
          >
            <option value="">Select a node...</option>
            {nodes.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        )}
      </div>
      <div className="space-y-1">
        <Label htmlFor={`${idPrefix}-path`} className="text-xs">
          Path
        </Label>
        <Input
          id={`${idPrefix}-path`}
          value={path}
          disabled={disabled}
          placeholder="/mnt/share"
          onChange={(e) => {
            onPathChange(e.target.value);
          }}
          aria-invalid={pathError !== ""}
        />
        {pathError ? (
          <p className="text-xs text-destructive">{pathError}</p>
        ) : (
          <p className="text-xs text-muted-foreground">
            Make sure the directory exists on the node.
          </p>
        )}
      </div>
    </>
  );
}

// ---------------------------------------------------------------------------
// Add entry, Edit entry, Edit comment
// ---------------------------------------------------------------------------

/**
 * The three edits that PUT the mapping's whole entry list, against the
 * mapping pinned when the dialog opened (usePinnedMapping).
 */
function EditMappingDialog({
  clusterId,
  target,
  clusterNodes,
  onSaved,
  onClose,
  fallbackFocus,
}: {
  clusterId: string;
  target: EditTarget;
  clusterNodes: string[];
  onSaved: (id: string) => void;
  onClose: () => void;
  fallbackFocus: () => HTMLElement | null;
}) {
  const listQuery = useClusterDirMappings(clusterId);
  const update = useUpdateDirMapping(clusterId);
  const settle = useSaveOutcome();
  const { pinned, reread, onSaveError } = usePinnedMapping(
    target.mapping,
    listQuery,
  );
  const busy = update.isPending;

  const entryIndex =
    target.kind === "edit-entry"
      ? pinned.map.findIndex((raw) => raw === target.entry.raw)
      : -1;
  const entryGone = target.kind === "edit-entry" && entryIndex < 0;
  const taken = dirMappingNodes(pinned.map);
  const freeNodes = clusterNodes.filter((n) => !taken.has(n));

  const [node, setNode] = useState("");
  const [path, setPath] = useState(
    target.kind === "edit-entry" ? target.entry.path : "",
  );
  const [comment, setComment] = useState(target.mapping.description);
  const trimmedComment = comment.trim();

  const pathError =
    target.kind !== "comment" && path !== "" ? dirPathProblem(path) : "";
  const commentError =
    target.kind === "comment" && characterCount(comment) > DESCRIPTION_MAX
      ? `At most ${String(DESCRIPTION_MAX)} characters.`
      : "";

  let nextMap: string[] | null = null;
  let unchanged = false;
  if (target.kind === "add-entry") {
    if (node !== "" && !taken.has(node) && path !== "" && pathError === "") {
      nextMap = [...pinned.map, buildDirMappingEntry({ node, path })];
    }
  } else if (target.kind === "edit-entry") {
    if (!entryGone && path !== "" && pathError === "") {
      unchanged = path === target.entry.path;
      nextMap = pinned.map.map((raw, i) =>
        i === entryIndex
          ? buildDirMappingEntry({ node: target.entry.node, path })
          : raw,
      );
    }
  } else {
    unchanged = trimmedComment === pinned.description.trim();
    nextMap = pinned.map;
  }
  const canSave =
    !busy &&
    reread !== "reading" &&
    reread !== "gone" &&
    nextMap !== null &&
    !unchanged &&
    commentError === "";

  const clearError = () => {
    if (!update.isPending) update.reset();
  };

  function save() {
    if (!canSave || nextMap === null) return;
    const saving = pinned;
    settle(
      update.mutateAsync({
        id: saving.id,
        map: nextMap,
        digest: saving.digest,
        ...(target.kind === "comment" ? { description: trimmedComment } : {}),
      }),
      {
        action: `Saving directory mapping ${saving.id}`,
        onSuccess: () => {
          onSaved(saving.id);
          onClose();
        },
        onError: onSaveError,
      },
    );
  }

  const title =
    target.kind === "add-entry"
      ? `Add an entry to ${pinned.id}`
      : target.kind === "edit-entry"
        ? `Edit ${target.entry.node}'s entry of ${pinned.id}`
        : `Edit the comment of ${pinned.id}`;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="max-w-md" fallbackFocus={fallbackFocus}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <div className="grid gap-3">
          {target.kind === "comment" ? (
            <div className="space-y-1">
              <Label htmlFor="edit-dir-mapping-comment" className="text-xs">
                Comment
              </Label>
              <Input
                id="edit-dir-mapping-comment"
                value={comment}
                disabled={busy}
                onChange={(e) => {
                  setComment(e.target.value);
                  clearError();
                }}
                aria-invalid={commentError !== ""}
              />
              {commentError ? (
                <p className="text-xs text-destructive">{commentError}</p>
              ) : (
                <p className="text-xs text-muted-foreground">
                  Leave it empty to remove the comment.
                </p>
              )}
            </div>
          ) : target.kind === "add-entry" && freeNodes.length === 0 ? (
            <p className="text-xs text-muted-foreground">
              Every node of this cluster has an entry already, or the
              cluster&apos;s nodes are not available.
            </p>
          ) : (
            <NodeAndPath
              idPrefix="edit-dir-mapping"
              nodes={target.kind === "add-entry" ? freeNodes : null}
              node={target.kind === "edit-entry" ? target.entry.node : node}
              onNodeChange={(v) => {
                setNode(v);
                clearError();
              }}
              path={path}
              onPathChange={(v) => {
                setPath(v);
                clearError();
              }}
              pathError={pathError}
              disabled={busy}
            />
          )}
          {entryGone && reread !== "gone" && (
            <p className="text-xs text-destructive">
              This entry changed since it was loaded. Close this and pick it
              again from the list.
            </p>
          )}
          {isConflict(update.error) ? (
            <p className="text-xs text-destructive">
              Nothing was saved. {CONFLICT_NOTE}{" "}
              {reread === "reading"
                ? "Reloading them…"
                : reread === "reloaded"
                  ? "This dialog now shows them as they are: check it and save again."
                  : reread === "gone"
                    ? `The mapping ${pinned.id} no longer exists.`
                    : "Reloading them failed; close this and try again."}
            </p>
          ) : (
            update.isError && (
              <p className="text-xs text-destructive">
                {describeError(update.error) || "The save request failed."}
              </p>
            )
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={save} disabled={!canSave}>
            {update.isPending ? "Saving…" : "Save"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
