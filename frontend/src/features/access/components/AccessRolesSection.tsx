import { useMemo, useRef, useState } from "react";
import { Lock, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Trans, useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Panel } from "@/components/page/Panel";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { unaddressableHint } from "@/lib/api-path";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";

import {
  type AccessCapabilities,
  type AccessRole,
  useAccessRoles,
  useCreateAccessRole,
  useDeleteAccessRole,
  useUpdateAccessRole,
} from "../api/access-queries";
import { SelfCredentialConfirm } from "./SelfCredentialConfirm";
import { isOverridable, refusedBeyondOverride } from "./selfCredentialRefusal";
import { useInCluster, useSingleFlight } from "./accessSaves";

interface Props {
  clusterId: string;
  capabilities: AccessCapabilities;
}

/** The role editor: a draft of a new role, or of an existing one. */
interface RoleEditor {
  roleid: string;
  privs: string[];
  isNew: boolean;
  /** Which opening this editor is: see `openEditor`. The edits made in it keep it. */
  openingId: number;
}

/**
 * Whether `open` is the editor that opening `next` is for: the Create Role
 * editor for Create Role, the editor of the same role for an Edit. A Create Role
 * editor is never a role's, whatever id has been typed into it.
 */
function isEditorFor(
  open: RoleEditor | null,
  next: Pick<RoleEditor, "roleid" | "isNew">,
): boolean {
  if (open === null || open.isNew !== next.isNew) return false;
  return next.isNew || open.roleid === next.roleid;
}

/**
 * Every privilege the cluster knows about, grouped by category.
 *
 * Derived at runtime from the built-in Administrator role rather than a
 * hardcoded list: Proxmox defines Administrator as the complete set of valid
 * privileges, so this stays correct as Proxmox adds new ones across releases.
 * Falls back to the union of all roles if Administrator is somehow absent.
 */
function usePrivilegeCatalogue(
  roles: AccessRole[] | undefined,
): Record<string, string[]> {
  const { t } = useTranslation("access");
  return useMemo(() => {
    if (!roles || roles.length === 0) return {};
    const admin = roles.find((r) => r.roleid === "Administrator");
    const all = admin?.privs
      ? admin.privs.split(",")
      : [...new Set(roles.flatMap((r) => (r.privs ? r.privs.split(",") : [])))];

    const grouped: Record<string, string[]> = {};
    for (const priv of all.filter(Boolean).sort()) {
      // Privileges are "Category.Action" (e.g. "VM.Audit"); anything without a
      // dot is grouped under Other rather than dropped, so a privilege from a
      // future Proxmox release still reaches the picker.
      const [category] = priv.split(".");
      (grouped[category || t("roles.otherCategory")] ??= []).push(priv);
    }
    return grouped;
  }, [roles, t]);
}

export function AccessRolesSection({ clusterId, capabilities }: Props) {
  const { t } = useTranslation("access");
  const { canManage } = useAuth();
  const rolesQuery = useAccessRoles(clusterId);
  const createRole = useCreateAccessRole(clusterId);
  const updateRole = useUpdateAccessRole(clusterId);
  const deleteRole = useDeleteAccessRole(clusterId);
  const createRoleOnce = useSingleFlight(createRole.mutateAsync);
  const updateRoleOnce = useSingleFlight(updateRole.mutateAsync);
  const deleteRoleOnce = useSingleFlight(deleteRole.mutateAsync);
  const inCluster = useInCluster(clusterId);

  const catalogue = usePrivilegeCatalogue(rolesQuery.data);
  const [editing, setEditing] = useState<RoleEditor | null>(null);
  // The openings so far. Every editor that is opened takes the next one, and the
  // save of an editor is held to its number (see `settle`).
  const openings = useRef(0);
  const [error, setError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);
  // The server's refusal of an edit or a delete that touches a role Nexara's
  // own token holds, and what its override re-sends with force. The edit's is
  // stacked over the editor, so Cancel goes back to the edit as it was, and
  // belongs to the opening it answered: another editor never shows it.
  const [saveConflict, setSaveConflict] = useState<{
    openingId: number;
    message: string;
    roleid: string;
    privs: string;
  } | null>(null);
  const [deleteConflict, setDeleteConflict] = useState<{
    message: string;
    roleid: string;
  } | null>(null);

  const manageable = canManage("access") && capabilities.canModifyRoles;

  // Both hooks opt out of the global error toast, because the open editor shows
  // its failure itself; the save settles through its promise, so that one that
  // settles after the editor has gone is toasted instead of lost (see
  // useSaveOutcome). This section opens one editor after another, and `error`
  // lives here, not in the editor, so a failure let through after its editor
  // was closed would show in the next editor opened — a role that never failed.
  // An editor is therefore told apart by its OPENING: each editor that is opened
  // takes the next number, which the edits made in it keep, and a save is held to
  // the number it went out under. One editor can take the place of another with
  // nothing closed between them: the editor is not held while the request is
  // out, so Tab walks out of it to the Edit buttons and Create Role behind the
  // modal, which a pointer cannot reach, and Enter on one of them sets another
  // editor straight over this one.
  //
  // Opening the editor that is already open is not an opening, though (see
  // `openEditor`): Enter on the Edit button of the role being edited, or on
  // Create Role over a Create Role editor, leaves that editor as it is, draft and
  // all. A save that is out is then the live editor's own, so a failure shows
  // there and a success closes it. A second editor in its place, seeded from the
  // list as it was while that save was out, would still hold the old privileges
  // once the save had gone through, and saving it would write them back. (While
  // that holds, the role the editor is for, or "new", tells editors apart just as
  // well as the number does; the number does not depend on it holding.)
  const settle = useSaveOutcome(editing === null ? null : editing.openingId);

  /**
   * Opens the editor `next` describes, as a new opening — unless that is the
   * editor already open, which stays as it is.
   */
  const openEditor = (next: Omit<RoleEditor, "openingId">) => {
    // Taken here and not in the updater, which React may run twice. A number
    // that goes unused, when the editor stays, costs nothing.
    const openingId = ++openings.current;
    setEditing((open) =>
      isEditorFor(open, next) ? open : { ...next, openingId },
    );
  };

  const handleSave = () => {
    if (!editing) return;
    const privs = editing.privs.join(",");
    const roleid = editing.isNew ? editing.roleid.trim() : editing.roleid;
    if (editing.isNew) {
      const sent = createRoleOnce({ roleid, privs });
      if (sent !== null)
        save(sent, inCluster(t("roles.creatingAction", { name: roleid })));
      return;
    }
    saveEdit(editing.openingId, roleid, privs, false);
  };

  const saveEdit = (
    openingId: number,
    roleid: string,
    privs: string,
    force: boolean,
  ) => {
    const action = inCluster(t("roles.savingAction", { name: roleid }));
    const sent = updateRoleOnce({ roleid, privs, force });
    if (sent === null) return;
    save(sent, action, (err) => {
      // A forced save is past the refusal, so its 409 is an error like any
      // other; only an unforced one has an override to be sent to.
      if (force || !isOverridable(err)) return false;
      setSaveConflict({ openingId, message: err.message, roleid, privs });
      return true;
    });
  };

  const save = (
    request: Promise<unknown>,
    action: string,
    overridden?: (err: unknown) => boolean,
  ) => {
    setError("");
    settle(request, {
      action,
      lateFailure: (err) =>
        overridden && isOverridable(err)
          ? refusedBeyondOverride(action)
          : undefined,
      // Not once the editor has been dismissed: this would close whichever
      // one has been opened in its place.
      onSuccess: () => {
        setSaveConflict(null);
        setEditing(null);
      },
      onError: (err) => {
        setSaveConflict(null);
        if (overridden?.(err)) return;
        setError(
          err instanceof ApiClientError ? err.message : t("roles.saveFailed"),
        );
      },
    });
  };

  // A delete is heard by the confirmation that sent it, the plain one or the
  // override over it; neither is held while its request is out.
  const settleDelete = useSaveOutcome(
    deleteTarget !== null
      ? `ask:${deleteTarget}`
      : deleteConflict
        ? `force:${deleteConflict.roleid}`
        : null,
  );

  const handleDelete = (target: string, force: boolean) => {
    const action = inCluster(t("roles.deletingAction", { name: target }));
    const sent = deleteRoleOnce({ roleid: target, force });
    if (sent === null) return;
    settleDelete(sent, {
      action,
      lateFailure: (err) =>
        !force && isOverridable(err)
          ? refusedBeyondOverride(action)
          : undefined,
      onSuccess: () => {
        setDeleteTarget(null);
        setDeleteConflict(null);
      },
      onError: (err) => {
        setDeleteTarget(null);
        setDeleteConflict(null);
        if (!force && isOverridable(err)) {
          setDeleteConflict({ message: err.message, roleid: target });
          return;
        }
        // The section has nowhere to show it, so it is toasted.
        toast.error(
          t("actionFailed", {
            action,
            reason:
              err instanceof ApiClientError
                ? err.message
                : t("roles.deleteFailed"),
          }),
        );
      },
    });
  };

  const roleCount = rolesQuery.data?.length ?? 0;
  const builtInCount = (rolesQuery.data ?? []).filter((r) => r.special).length;

  return (
    <Panel
      flush
      title={t("roles.title")}
      aside={
        roleCount === 0
          ? undefined
          : t("roles.aside", { count: roleCount, builtIn: builtInCount })
      }
      actions={
        manageable ? (
          <Button
            size="sm"
            onClick={() => {
              openEditor({ roleid: "", privs: [], isNew: true });
            }}
          >
            <Plus className="h-4 w-4" />
            {t("roles.createRole")}
          </Button>
        ) : undefined
      }
    >
      <>
        {!capabilities.loading && !capabilities.canModifyRoles && (
          <p className="max-w-[75ch] px-[18px] pb-3 text-[12.5px] text-muted-foreground">
            <Trans
              t={t}
              i18nKey="roles.readOnly"
              components={{ code: <code className="font-mono" /> }}
            />
          </p>
        )}
        {!rolesQuery.data || rolesQuery.data.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={rolesQuery}
              subject={t("roles.listSubject")}
              empty={t("roles.none")}
              skeletonClassName="h-24 w-full"
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("roles.role")}</TableHead>
                <TableHead>{t("roles.privileges")}</TableHead>
                {manageable && (
                  <TableHead className="w-0">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rolesQuery.data.map((role) => {
                const privs = role.privs
                  ? role.privs.split(",").filter(Boolean)
                  : [];
                return (
                  <TableRow key={role.roleid}>
                    <TableCell className="font-medium">
                      <span className="flex items-center gap-2">
                        {role.roleid}
                        <ClusterHistoryButton
                          history={clusterHistories.accessRole(
                            clusterId,
                            role.roleid,
                          )}
                          title={role.roleid}
                        />
                        {role.special && (
                          <span className="flex items-center gap-1 whitespace-nowrap text-[12.5px] font-normal text-muted-foreground">
                            <Lock className="h-3 w-3" />
                            {t("roles.builtIn")}
                          </span>
                        )}
                      </span>
                    </TableCell>
                    {/* Every role's privileges, built-in ones too, wrapping,
                        as Proxmox's Roles view lists them (dc/RoleView.js). */}
                    <TableCell
                      className="text-muted-foreground"
                      title={t("roles.privilegeCount", {
                        count: privs.length,
                      })}
                    >
                      {privs.length === 0 ? "—" : privs.join(" ")}
                    </TableCell>
                    {manageable && (
                      <TableCell className="whitespace-nowrap py-1 text-right">
                        {/* Built-in roles are immutable in Proxmox — offering
                            the controls would only produce a confusing 403.
                            Proxmox also admits a role named "." or "..",
                            which Nexara cannot address (lib/api-path.ts); that
                            row shows why in the same place, as text. */}
                        {role.special ? (
                          <span className="text-xs text-muted-foreground">
                            {t("roles.immutable")}
                          </span>
                        ) : unaddressableHint(role.roleid) !== null ? (
                          <span className="text-xs text-muted-foreground">
                            {unaddressableHint(role.roleid)}
                          </span>
                        ) : (
                          <>
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                openEditor({
                                  roleid: role.roleid,
                                  privs: role.privs
                                    ? role.privs.split(",").filter(Boolean)
                                    : [],
                                  isNew: false,
                                });
                              }}
                            >
                              {t("common:edit")}
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-8 w-8 text-muted-foreground hover:text-destructive"
                              aria-label={t("deleteLabel", {
                                name: role.roleid,
                              })}
                              onClick={() => {
                                setDeleteTarget(role.roleid);
                              }}
                            >
                              <Trash2 className="h-4 w-4" />
                            </Button>
                          </>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}

        {editing && (
          <Dialog
            open
            onOpenChange={(open) => {
              if (!open) {
                setEditing(null);
                setError("");
              }
            }}
          >
            <DialogContent className="max-w-2xl">
              <DialogHeader>
                <DialogTitle>
                  {editing.isNew
                    ? t("roles.createRole")
                    : t("editTitle", { name: editing.roleid })}
                </DialogTitle>
                <DialogDescription>
                  {t("roles.editorDescription")}
                </DialogDescription>
              </DialogHeader>

              <div className="space-y-4">
                {editing.isNew && (
                  <div className="space-y-2">
                    <Label htmlFor="role-id">{t("roles.roleId")}</Label>
                    <Input
                      id="role-id"
                      value={editing.roleid}
                      onChange={(e) => {
                        setEditing({ ...editing, roleid: e.target.value });
                      }}
                      required
                    />
                  </div>
                )}

                <div className="max-h-80 space-y-3.5 overflow-y-auto pr-1">
                  {Object.entries(catalogue).map(([category, privs]) => (
                    <div key={category}>
                      <p className="mb-1.5 text-[12.5px] font-semibold">
                        {category}
                      </p>
                      <div className="grid grid-cols-[repeat(auto-fill,minmax(11.5rem,1fr))] gap-x-3 gap-y-1.5">
                        {privs.map((priv) => (
                          <label
                            key={priv}
                            className="flex items-center gap-2 text-xs"
                          >
                            <input
                              type="checkbox"
                              checked={editing.privs.includes(priv)}
                              onChange={(e) => {
                                setEditing({
                                  ...editing,
                                  privs: e.target.checked
                                    ? [...editing.privs, priv]
                                    : editing.privs.filter((p) => p !== priv),
                                });
                              }}
                            />
                            <span className="font-mono">{priv}</span>
                          </label>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>

                <p className="text-xs text-muted-foreground">
                  {editing.privs.length === 0 && !editing.isNew ? (
                    <Trans
                      t={t}
                      i18nKey="roles.selectedNoneWarning"
                      values={{ n: editing.privs.length }}
                      components={{
                        warn: <span className="text-destructive" />,
                      }}
                    />
                  ) : (
                    t("roles.selected", { n: editing.privs.length })
                  )}
                </p>

                {error && <p className="text-sm text-destructive">{error}</p>}
              </div>
              {saveConflict?.openingId === editing.openingId && (
                <SelfCredentialConfirm
                  title={t("roles.saveConflictTitle")}
                  message={saveConflict.message}
                  confirmValue={saveConflict.roleid}
                  actionLabel={t("roles.saveAnyway")}
                  pending={updateRole.isPending}
                  onCancel={() => {
                    setSaveConflict(null);
                  }}
                  onConfirm={() => {
                    saveEdit(
                      saveConflict.openingId,
                      saveConflict.roleid,
                      saveConflict.privs,
                      true,
                    );
                  }}
                />
              )}
              <DialogFooter>
                <Button
                  variant="outline"
                  onClick={() => {
                    setEditing(null);
                    setError("");
                  }}
                >
                  {t("common:cancel")}
                </Button>
                <Button
                  onClick={handleSave}
                  disabled={
                    (editing.isNew && !editing.roleid.trim()) ||
                    createRole.isPending ||
                    updateRole.isPending
                  }
                >
                  {createRole.isPending || updateRole.isPending
                    ? t("common:saving")
                    : t("common:save")}
                </Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        )}

        <AlertDialog
          open={deleteTarget !== null}
          onOpenChange={(open) => {
            if (!open) setDeleteTarget(null);
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {t("roles.deleteTitle", { name: deleteTarget ?? "" })}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t("roles.deleteDescription")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("common:cancel")}</AlertDialogCancel>
              <AlertDialogAction
                className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
                disabled={deleteRole.isPending}
                onClick={(e: React.MouseEvent) => {
                  e.preventDefault();
                  if (deleteTarget) handleDelete(deleteTarget, false);
                }}
              >
                {deleteRole.isPending
                  ? t("common:deleting")
                  : t("roles.deleteRole")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>

        {deleteConflict && (
          <SelfCredentialConfirm
            key={deleteConflict.roleid}
            title={t("roles.deleteConflictTitle")}
            message={deleteConflict.message}
            confirmValue={deleteConflict.roleid}
            actionLabel={t("roles.deleteRole")}
            pending={deleteRole.isPending}
            onCancel={() => {
              setDeleteConflict(null);
            }}
            onConfirm={() => {
              handleDelete(deleteConflict.roleid, true);
            }}
          />
        )}
      </>
    </Panel>
  );
}
