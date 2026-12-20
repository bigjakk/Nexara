import { Fragment, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Button } from "@/components/ui/button";
import {
  ChevronRight,
  ChevronDown,
  Trash2,
  ShieldCheck,
  ShieldOff,
  Pencil,
  Loader2,
  BadgeCheck,
} from "lucide-react";
import { DetailField } from "@/components/DetailField";
import { ExpandedDetailRow } from "@/components/ExpandedDetailRow";
import { DefGrid, Panel } from "@/components/page/Panel";
import { useIsMobile } from "@/hooks/useIsMobile";
import { StateText } from "./StateText";
import type { PBSSnapshot } from "../types/backup";
import { RestoreDialog } from "./RestoreDialog";
import { DeleteSnapshotDialog } from "./DeleteSnapshotDialog";
import { SnapshotNotesDialog } from "./SnapshotNotesDialog";
import { SnapshotFilters } from "./SnapshotFilters";
import { NamespaceTools } from "./NamespaceDialogs";
import { VerifyAllButton } from "./VerifyDialog";
import { PruneAllButton } from "./PruneAllDialog";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { GroupDialogs, GroupRow, type GroupAction } from "./GroupRows";
import {
  usePBSDatastoreStatus,
  usePBSServers,
  useProtectSnapshot,
} from "../api/backup-queries";
import {
  usePBSGroups,
  usePBSNamespaces,
  useStartVerify,
  type VerifyRequest,
} from "../api/pbs-namespace-queries";
import { usePBSGroupSnapshots } from "../api/pbs-group-snapshot-queries";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { useNamespaceGone } from "../hooks/useNamespaceGone";
import { nsLabel, pbsSnapshotKey } from "../lib/pbs-namespace";
import {
  ALL_CONTENT,
  contentGroups,
  cryptLabel,
  inView,
  namespaceOptions,
  verifyLabel,
  type ContentView,
} from "../lib/pbs-content";
import { formatBytes } from "@/lib/format";
import { DateTime } from "@/components/DateTime";

function formatUnixTime(ts: number) {
  return <DateTime value={ts * 1000} />;
}

/**
 * A snapshot's files with their sizes and crypt modes, and the key that
 * encrypted or signed it, as PBS's Content view lists them under it, read
 * from PBS as the row opens. A key is named by its fingerprint's first 23
 * characters, eight bytes (Utils.js renderKeyID).
 */
function SnapshotFiles({ pbsId, snap }: { pbsId: string; snap: PBSSnapshot }) {
  const { t } = useTranslation("backup");
  const { data, isLoading, isError } = usePBSGroupSnapshots(pbsId, snap);
  const note = (text: string) => (
    <p className="text-xs text-muted-foreground">{text}</p>
  );
  if (isLoading) return note(t("pbsContent.filesLoading"));
  if (isError) return note(t("pbsContent.filesFailed"));
  const live = data?.find((s) => s["backup-time"] === snap.backup_time);
  if (live === undefined) return note(t("pbsContent.filesGone"));
  return (
    <div className="space-y-1.5">
      <Table aria-label={t("pbsContent.files")}>
        <TableHeader>
          <TableRow>
            <TableHead>{t("pbsContent.fileName")}</TableHead>
            <TableHead className="text-right">
              {t("pbsContent.fileSize")}
            </TableHead>
            <TableHead>{t("pbsContent.encrypted")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {(live.files ?? []).map((file) => (
            <TableRow key={file.filename}>
              <TableCell className="break-all font-mono text-[12.5px]">
                {file.filename}
              </TableCell>
              <TableCell className="whitespace-nowrap text-right tabular-nums">
                {file.size === undefined ? "-" : formatBytes(file.size)}
              </TableCell>
              <TableCell className="whitespace-nowrap">
                {cryptLabel(file["crypt-mode"] ?? "")}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {/* PBS records a key's fingerprint only for a backup made with one. */}
      {live.fingerprint !== undefined &&
        note(
          t("pbsContent.encryptionKey", { key: live.fingerprint.slice(0, 23) }),
        )}
    </div>
  );
}

/** A snapshot as a control's label names it, its namespace first unless root. */
function snapLabel(snap: PBSSnapshot): string {
  const name = `${snap.backup_type}-${snap.backup_id}-${String(snap.backup_time)}`;
  return snap.ns === "" ? name : `${snap.ns}/${name}`;
}

interface SnapshotTableProps {
  snapshots: PBSSnapshot[];
  pbsId: string;
  /** manage:backup on the server's scope: protect, notes and owner. */
  canManage: boolean;
  /** delete:backup on the server's scope. */
  canDelete: boolean;
  /** manage:backup on a cluster, which a restore takes on its target. */
  canRestore: boolean;
}

export function SnapshotTable({
  snapshots,
  pbsId,
  canManage,
  canDelete,
  canRestore,
}: SnapshotTableProps) {
  const { t } = useTranslation("backup");
  const isMobile = useIsMobile();
  const [view, setView] = useState<ContentView>(ALL_CONTENT);
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  // Groups start open, as the flat list did: a click folds one away.
  const [folded, setFolded] = useState<Set<string>>(new Set());
  const [deleteTarget, setDeleteTarget] = useState<PBSSnapshot | null>(null);
  const [groupAction, setGroupAction] = useState<GroupAction | null>(null);
  // What a storage made from this server with its token signs in as.
  const serverToken = usePBSServers().data?.find(
    (s) => s.id === pbsId,
  )?.token_id;
  const ownerSuggestions = [
    ...new Set(snapshots.map((s) => s.owner).filter((o) => o !== "")),
  ];
  const [notesTarget, setNotesTarget] = useState<PBSSnapshot | null>(null);
  // Optimistic overrides: snapKey -> protected value
  const [protectOverrides, setProtectOverrides] = useState<
    Record<string, boolean>
  >({});
  const [protectingKey, setProtectingKey] = useState<string | null>(null);
  const [protectError, setProtectError] = useState<string | null>(null);

  const protectMutation = useProtectSnapshot();
  // A row's Verify starts at once, as PBS's does, and shows its task; a
  // refusal is the app's error toast.
  const verifyMutation = useStartVerify();
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const startVerify = (store: string, body: VerifyRequest, title: string) => {
    verifyMutation.mutate(
      { pbsId, store, body },
      {
        onSuccess: (result) => {
          setTask({ upid: result.upid, title });
        },
      },
    );
  };
  // PBS re-verifies a snapshot whatever its last verification, and a group's
  // snapshots verified more than 29 days ago (Content.js onVerify).
  const verifySnapshot = (snap: PBSSnapshot) => {
    startVerify(
      snap.datastore,
      {
        ...(snap.ns === "" ? {} : { ns: snap.ns }),
        backup_type: snap.backup_type,
        backup_id: snap.backup_id,
        backup_time: snap.backup_time,
        ignore_verified: false,
      },
      t("verifyDialog.snapshotTask", { snapshot: snapLabel(snap) }),
    );
  };
  const onGroupAction = (action: GroupAction) => {
    if (action.kind !== "verify") {
      setGroupAction(action);
      return;
    }
    const { group } = action;
    startVerify(
      group.datastore,
      {
        ...(group.ns === "" ? {} : { ns: group.ns }),
        backup_type: group.backup_type,
        backup_id: group.backup_id,
        outdated_after: 29,
      },
      t("verifyDialog.groupTask", {
        group: `${group.backup_type}/${group.backup_id}`,
      }),
    );
  };
  // The page has read the datastores already; a datastore with no snapshot
  // is still one to pick.
  const datastoreStatus = usePBSDatastoreStatus(pbsId).data;
  const datastores = [
    ...new Set([
      ...(datastoreStatus ?? []).map((ds) => ds.store),
      ...snapshots.map((s) => s.datastore),
    ]),
  ].sort((a, b) => a.localeCompare(b));
  // With one datastore picked, PBS's own list adds the empty namespaces.
  const listedNamespaces = usePBSNamespaces(pbsId, view.store ?? "").data;
  const namespaces = namespaceOptions(
    snapshots,
    view.store,
    view.store === null ? [] : (listedNamespaces ?? []).map((n) => n.ns),
  );
  // A namespace removed outside the browser stays picked, and its groups read
  // fail every poll: fall back to all namespaces once it was listed and is not.
  const picked = view.ns !== null && view.ns !== "" ? view.ns : null;
  const stale = useNamespaceGone(
    picked === null ? null : `${view.store ?? ""}\u0000${picked}`,
    picked !== null && namespaces.includes(picked),
  );
  useEffect(() => {
    if (stale) setView((v) => ({ store: v.store, ns: null }));
  }, [stale]);
  const shown = snapshots.filter((snap) => inView(snap, view));
  // With one datastore and one namespace shown, PBS's own list of its groups
  // adds their comments and the groups no snapshot Nexara has read is in.
  const liveNS = view.store === null || stale ? null : view.ns;
  const liveGroups = usePBSGroups(pbsId, view.store ?? "", liveNS).data;
  const groups = contentGroups(
    shown,
    view.store === null || liveNS === null || liveGroups === undefined
      ? undefined
      : { pbsId, store: view.store, ns: liveNS, groups: liveGroups },
  );
  const canMove = pbsOffers(usePBSVersion(pbsId), PBS_FEATURES.MOVE);
  // A caller who may take none of the rows' actions gets no column for them.
  const anyRowAction = canManage || canDelete || canRestore;
  // The live column count: Namespace folds below md.
  const columns = 9 + (isMobile ? 0 : 1) + (anyRowAction ? 1 : 0);

  const toggle =
    (setter: typeof setExpanded) =>
    (key: string): void => {
      setter((prev) => {
        const next = new Set(prev);
        if (next.has(key)) {
          next.delete(key);
        } else {
          next.add(key);
        }
        return next;
      });
    };
  const toggleExpand = toggle(setExpanded);
  const toggleFolded = toggle(setFolded);

  const isProtected = (snap: PBSSnapshot): boolean => {
    const key = pbsSnapshotKey(snap);
    if (key in protectOverrides) return protectOverrides[key] ?? false;
    return snap.protected;
  };

  const handleProtect = (snap: PBSSnapshot) => {
    const key = pbsSnapshotKey(snap);
    const newProtected = !isProtected(snap);
    setProtectingKey(key);
    setProtectError(null);
    // Optimistic update
    setProtectOverrides((prev) => ({ ...prev, [key]: newProtected }));
    // The app's error toast reports a failure (the hook has no onError); the
    // promise only reverts the row, and settles even when another toggle has
    // replaced this one, where mutate()'s callbacks would be dropped.
    void protectMutation
      .mutateAsync({
        pbsId,
        store: snap.datastore,
        body: {
          ns: snap.ns,
          backup_type: snap.backup_type,
          backup_id: snap.backup_id,
          backup_time: snap.backup_time,
          protected: newProtected,
        },
      })
      .then(
        () => {
          setProtectingKey((k) => (k === key ? null : k));
        },
        () => {
          // Revert optimistic update
          setProtectOverrides((prev) =>
            Object.fromEntries(Object.entries(prev).filter(([k]) => k !== key)),
          );
          setProtectingKey((k) => (k === key ? null : k));
          setProtectError(key);
          setTimeout(() => {
            setProtectError(null);
          }, 3000);
        },
      );
  };

  return (
    <>
      <Panel flush>
        <SnapshotFilters
          datastores={datastores}
          namespaces={namespaces}
          view={view}
          onChange={setView}
          actions={
            view.store === null ? undefined : (
              <>
                {canManage && (
                  <>
                    <VerifyAllButton
                      pbsId={pbsId}
                      store={view.store}
                      ns={view.ns}
                      canManage={canManage}
                    />
                    <PruneAllButton
                      pbsId={pbsId}
                      store={view.store}
                      ns={view.ns}
                      canManage={canManage}
                      canDelete={canDelete}
                    />
                  </>
                )}
                <NamespaceTools
                  pbsId={pbsId}
                  store={view.store}
                  ns={view.ns}
                  canManage={canManage}
                  canDelete={canDelete}
                  onShowNamespace={(ns) => {
                    setView({ store: view.store, ns });
                  }}
                />
              </>
            )
          }
        />
        {groups.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted-foreground">
            No snapshots found.
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-8" />
                <TableHead>Backup</TableHead>
                <TableHead>Datastore</TableHead>
                {!isMobile && (
                  <TableHead>{t("pbsContent.namespace")}</TableHead>
                )}
                <TableHead>Taken</TableHead>
                <TableHead className="text-right">Size</TableHead>
                <TableHead>{t("pbsContent.verification")}</TableHead>
                <TableHead>{t("pbsContent.encrypted")}</TableHead>
                <TableHead>Protected</TableHead>
                <TableHead>Owner</TableHead>
                {anyRowAction && (
                  <TableHead className="w-32">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {groups.map((group) => (
                <Fragment key={group.key}>
                  <GroupRow
                    group={group}
                    expanded={!folded.has(group.key)}
                    onToggle={() => {
                      toggleFolded(group.key);
                    }}
                    showNamespace={!isMobile}
                    canManage={canManage}
                    canDelete={canDelete}
                    canMove={canMove}
                    showActions={anyRowAction}
                    onAction={onGroupAction}
                  />
                  {!folded.has(group.key) &&
                    group.snapshots.map((snap) => {
                      const key = pbsSnapshotKey(snap);
                      const isExpanded = expanded.has(key);
                      const verify = verifyLabel(snap.verify_state);

                      return (
                        <Fragment key={key}>
                          <TableRow
                            className="cursor-pointer"
                            onClick={() => {
                              toggleExpand(key);
                            }}
                          >
                            <TableCell className="pr-0 text-muted-foreground">
                              {isExpanded ? (
                                <ChevronDown className="h-4 w-4" />
                              ) : (
                                <ChevronRight className="h-4 w-4" />
                              )}
                            </TableCell>
                            <TableCell className="whitespace-nowrap pl-6">
                              <span className="text-muted-foreground">
                                {snap.backup_type.toUpperCase()}
                              </span>{" "}
                              <span className="font-mono font-medium">
                                {snap.backup_id}
                              </span>
                            </TableCell>
                            <TableCell>{snap.datastore}</TableCell>
                            {!isMobile && (
                              <TableCell className="text-muted-foreground">
                                {nsLabel(snap.ns)}
                              </TableCell>
                            )}
                            <TableCell className="whitespace-nowrap">
                              {formatUnixTime(snap.backup_time)}
                            </TableCell>
                            <TableCell className="whitespace-nowrap text-right tabular-nums">
                              {formatBytes(snap.size)}
                            </TableCell>
                            <TableCell>
                              <StateText tone={verify.tone}>
                                {verify.text}
                              </StateText>
                            </TableCell>
                            <TableCell className="whitespace-nowrap">
                              {cryptLabel(snap.crypt_mode)}
                            </TableCell>
                            <TableCell>
                              {isProtected(snap) ? (
                                <span className="inline-flex items-center gap-1.5">
                                  <ShieldCheck className="h-3.5 w-3.5 text-muted-foreground" />
                                  Protected
                                </span>
                              ) : (
                                <span className="text-muted-foreground">
                                  No
                                </span>
                              )}
                            </TableCell>
                            <TableCell className="text-muted-foreground">
                              {snap.owner || "-"}
                            </TableCell>
                            {anyRowAction && (
                              <TableCell>
                                <div
                                  className="flex items-center justify-end gap-0.5"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                  }}
                                >
                                  {canManage && (
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      title={
                                        isProtected(snap)
                                          ? "Unprotect"
                                          : "Protect"
                                      }
                                      onClick={() => {
                                        handleProtect(snap);
                                      }}
                                      disabled={protectingKey === key}
                                      className={
                                        protectError === key
                                          ? "text-destructive"
                                          : ""
                                      }
                                    >
                                      {protectingKey === key ? (
                                        <Loader2 className="h-4 w-4 animate-spin" />
                                      ) : isProtected(snap) ? (
                                        <ShieldOff className="h-4 w-4" />
                                      ) : (
                                        <ShieldCheck className="h-4 w-4" />
                                      )}
                                    </Button>
                                  )}
                                  {canManage && (
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      title={t("verifyDialog.verify")}
                                      onClick={() => {
                                        verifySnapshot(snap);
                                      }}
                                    >
                                      <BadgeCheck className="h-4 w-4" />
                                    </Button>
                                  )}
                                  {canRestore && (
                                    <RestoreDialog
                                      snapshot={snap}
                                      pbsId={pbsId}
                                    />
                                  )}
                                  {canDelete && (
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      title="Delete"
                                      onClick={() => {
                                        setDeleteTarget(snap);
                                      }}
                                      disabled={isProtected(snap)}
                                    >
                                      <Trash2 className="h-4 w-4 text-destructive" />
                                    </Button>
                                  )}
                                </div>
                              </TableCell>
                            )}
                          </TableRow>
                          {isExpanded && (
                            <ExpandedDetailRow colSpan={columns}>
                              <DefGrid>
                                <DetailField label="Namespace">
                                  {nsLabel(snap.ns)}
                                </DetailField>
                                <DetailField label="Backup time">
                                  {formatUnixTime(snap.backup_time)}
                                </DetailField>
                                <DetailField label="Last seen">
                                  <DateTime
                                    value={snap.last_seen_at}
                                    fallback="-"
                                  />
                                </DetailField>
                                <DetailField label="Size">
                                  {formatBytes(snap.size)}
                                </DetailField>
                                <DetailField label="Owner">
                                  <span className="inline-flex flex-wrap items-baseline gap-x-2">
                                    {snap.owner || "-"}
                                    {canManage && (
                                      <Button
                                        variant="link"
                                        size="sm"
                                        className="h-auto p-0"
                                        aria-label={`Change owner of ${snap.backup_type}/${snap.backup_id}`}
                                        onClick={() => {
                                          setGroupAction({
                                            kind: "owner",
                                            group,
                                          });
                                        }}
                                      >
                                        Change
                                      </Button>
                                    )}
                                  </span>
                                </DetailField>
                                <DetailField
                                  label={t("pbsContent.verification")}
                                >
                                  {verify.text}
                                </DetailField>
                                <DetailField label="Protected">
                                  {isProtected(snap) ? "Yes" : "No"}
                                </DetailField>
                              </DefGrid>
                              <SnapshotFiles pbsId={pbsId} snap={snap} />
                              <div className="flex flex-wrap items-center gap-2 text-sm">
                                <span className="text-muted-foreground">
                                  Comment
                                </span>
                                <div
                                  className="flex items-center gap-1"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                  }}
                                >
                                  <span>{snap.comment || "-"}</span>
                                  {canManage && (
                                    <Button
                                      aria-label={`Edit comment for ${snapLabel(snap)}`}
                                      variant="ghost"
                                      size="sm"
                                      onClick={() => {
                                        setNotesTarget(snap);
                                      }}
                                    >
                                      <Pencil className="h-3.5 w-3.5" />
                                    </Button>
                                  )}
                                </div>
                              </div>
                            </ExpandedDetailRow>
                          )}
                        </Fragment>
                      );
                    })}
                </Fragment>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>
      {notesTarget && (
        <SnapshotNotesDialog
          key={pbsSnapshotKey(notesTarget)}
          pbsId={pbsId}
          snapshot={notesTarget}
          onClose={() => {
            setNotesTarget(null);
          }}
        />
      )}
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={canManage}
        onClose={() => {
          setTask(null);
        }}
      />
      <GroupDialogs
        pbsId={pbsId}
        action={groupAction}
        onClose={() => {
          setGroupAction(null);
        }}
        serverToken={serverToken}
        ownerSuggestions={ownerSuggestions}
        canManage={canManage}
      />
      {deleteTarget && (
        <DeleteSnapshotDialog
          snapshot={deleteTarget}
          pbsId={pbsId}
          open={!!deleteTarget}
          onOpenChange={(open) => {
            if (!open) setDeleteTarget(null);
          }}
        />
      )}
    </>
  );
}
