import { Fragment, useState } from "react";
import {
  ChevronDown,
  ChevronRight,
  LockOpen,
  Pencil,
  Plus,
  Trash2,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";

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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Panel } from "@/components/page/Panel";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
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

import {
  type AccessCapabilities,
  type AccessUser,
  type CreateAccessUserInput,
  type UpdateAccessUserInput,
  useAccessUser,
  useAccessUsers,
  useClusterTokenId,
  useCreateAccessUser,
  useDeleteAccessUser,
  useUnlockAccessUserTFA,
  useUpdateAccessUser,
} from "../api/access-queries";
import { mayReadPermissionsOf, realmOf } from "../lib/tokens";
import { SelfCredentialConfirm } from "./SelfCredentialConfirm";
import { isOverridable, refusedBeyondOverride } from "./selfCredentialRefusal";
import { errorMessage, useInCluster, useSingleFlight } from "./accessSaves";
import { ErrorBanner } from "./ErrorBanner";
import { holdFocusInDialog } from "./holdFocusInDialog";
import { PermissionsButton } from "./PermissionsButton";
import { PermissionsDialog } from "./PermissionsDialog";
import { ExpiryLabel, UserTokens } from "./TokenList";
import { CreateUserForm, ExpireField, GroupsPicker } from "./UserForms";
import { dateInputToEpoch, epochToDateInput } from "@/lib/format";

interface Props {
  clusterId: string;
  capabilities: AccessCapabilities;
}

/** Whether an account has passed its expiry, as Proxmox judges it: 0 < expire < now. */
function isExpired(user: AccessUser, nowSeconds: number): boolean {
  return (user.expire ?? 0) > 0 && (user.expire ?? 0) < nowSeconds;
}

/**
 * The TFA column of Proxmox's user list (Utils.js render_tfa), from what Nexara
 * may show of it: whether the keys field is set, and the lock state.
 */
function tfaLabel(
  user: AccessUser,
  nowSeconds: number,
  t: (key: string) => string,
): string {
  if (user.has_keys !== true) return t("common:no");
  if ((user["tfa-locked-until"] ?? 0) > nowSeconds) return t("users.tfaLocked");
  if (user["totp-locked"] === true) return t("users.tfaTotpLocked");
  return t("common:yes");
}

/**
 * Whether Proxmox's user list offers Unlock TFA on this row (UserView.js
 * enableFn): any second-factor lock, expired or not, since its list drops one
 * that has run out.
 */
function isTfaLocked(user: AccessUser): boolean {
  return user["totp-locked"] === true || (user["tfa-locked-until"] ?? 0) > 0;
}

export function AccessUsersSection({ clusterId, capabilities }: Props) {
  const { t } = useTranslation("access");
  const { canManage } = useAuth();
  const usersQuery = useAccessUsers(clusterId);
  const createUser = useCreateAccessUser(clusterId);
  const deleteUser = useDeleteAccessUser(clusterId);
  const createUserOnce = useSingleFlight(createUser.mutateAsync);
  const deleteUserOnce = useSingleFlight(deleteUser.mutateAsync);
  const unlockTFA = useUnlockAccessUserTFA(clusterId);
  const unlockTFAOnce = useSingleFlight(unlockTFA.mutateAsync);
  const inCluster = useInCluster(clusterId);

  const [expanded, setExpanded] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [createError, setCreateError] = useState("");

  // Rendered in the card body — see ErrorBanner.
  const [sectionError, setSectionError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<AccessUser | null>(null);
  const [unlockTarget, setUnlockTarget] = useState<string | null>(null);
  const [editTarget, setEditTarget] = useState<string | null>(null);
  // Set when the server refuses a DELETE because the target is Nexara's own
  // credential, and its override force-deletes. An edit's refusal must never
  // land here: EditUserDialog keeps its own override, which forces the edit.
  const [deleteConflict, setDeleteConflict] = useState<{
    message: string;
    userid: string;
  } | null>(null);

  const manageable = canManage("access") && capabilities.canModifyUsers;
  const columns = 10;
  const ownTokenId = useClusterTokenId(clusterId);
  // The account whose Permissions are open.
  const [permissionsOf, setPermissionsOf] = useState<string | null>(null);

  // Both hooks opt out of the global error toast, because what sent a save
  // shows its failure itself; these settle each save through its promise, so
  // that one that settles after that has gone is toasted instead of lost (see
  // useSaveOutcome). The create dialog is one of several this section opens, so
  // it is told apart by its open flag; the delete's confirmations are held
  // while the request is out (below), and only the page being left takes them
  // away.
  const settleCreate = useSaveOutcome(createOpen);
  const settleDelete = useSaveOutcome();
  const settleUnlock = useSaveOutcome();

  const handleUnlock = (target: string) => {
    setSectionError("");
    const sent = unlockTFAOnce(target);
    if (sent === null) return;
    settleUnlock(sent, {
      action: inCluster(t("users.unlockingAction", { name: target })),
      onSuccess: () => {
        setUnlockTarget(null);
      },
      onError: (err) => {
        setUnlockTarget(null);
        setSectionError(errorMessage(err, t("users.unlockFailed")));
      },
    });
  };

  // The form's fields live in CreateUserForm, which the dialog mounts only
  // while it is open, so a dismissal clears them.
  const handleCreate = (input: CreateAccessUserInput) => {
    setCreateError("");
    const id = input.userid;
    const sent = createUserOnce(input);
    if (sent === null) return;
    settleCreate(sent, {
      action: inCluster(t("users.creatingAction", { name: id })),
      // Not once the dialog has been dismissed: this would close, and clear,
      // whichever one has been opened in its place.
      onSuccess: () => {
        setCreateOpen(false);
        setCreateError("");
      },
      onError: (err) => {
        setCreateError(errorMessage(err, t("users.createFailed")));
      },
    });
  };

  const handleDelete = (target: string, force: boolean) => {
    setSectionError("");
    const action = inCluster(t("users.deletingAction", { name: target }));
    const sent = deleteUserOnce({ userid: target, force });
    if (sent === null) return;
    settleDelete(sent, {
      action,
      lateFailure: (err) =>
        isOverridable(err) ? refusedBeyondOverride(action) : undefined,
      onSuccess: () => {
        setDeleteConflict(null);
        setDeleteTarget(null);
      },
      onError: (err) => {
        setDeleteTarget(null);
        // 409 means the target is the credential Nexara authenticates with.
        // Hand it to the type-to-confirm override rather than reporting a
        // plain failure — it is a refusal, not an error.
        if (isOverridable(err)) {
          setDeleteConflict({ message: err.message, userid: target });
          return;
        }
        setDeleteConflict(null);
        setSectionError(errorMessage(err, t("users.deleteFailed")));
      },
    });
  };

  const users = usersQuery.data ?? [];
  const disabledUsers = users.filter((u) => u.enable === false).length;
  const nowSeconds = Math.floor(Date.now() / 1000);

  return (
    <Panel
      flush
      title={t("users.title")}
      aside={
        users.length === 0
          ? undefined
          : disabledUsers > 0
            ? t("users.asideDisabled", {
                count: users.length,
                disabled: disabledUsers,
              })
            : t("users.aside", { count: users.length })
      }
      actions={
        manageable ? (
          <Dialog
            open={createOpen}
            onOpenChange={(open) => {
              setCreateOpen(open);
              if (!open) setCreateError("");
            }}
          >
            <DialogTrigger asChild>
              <Button size="sm">
                <Plus className="h-4 w-4" />
                {t("users.createUser")}
              </Button>
            </DialogTrigger>
            <DialogContent className="max-h-[90vh] max-w-lg overflow-y-auto">
              <DialogHeader>
                <DialogTitle>{t("users.createTitle")}</DialogTitle>
                <DialogDescription>
                  {t("users.createDescription")}
                </DialogDescription>
              </DialogHeader>
              <CreateUserForm
                clusterId={clusterId}
                pending={createUser.isPending}
                error={createError}
                onSubmit={handleCreate}
              />
            </DialogContent>
          </Dialog>
        ) : undefined
      }
    >
      <>
        {sectionError && (
          <div className="px-[18px]">
            <ErrorBanner
              message={sectionError}
              onDismiss={() => {
                setSectionError("");
              }}
            />
          </div>
        )}

        {usersQuery.isLoading ? (
          <div className="px-[18px] pb-1">
            <Skeleton className="h-24 w-full" />
          </div>
        ) : !usersQuery.data || usersQuery.data.length === 0 ? (
          <p className="px-[18px] pb-1 text-sm text-muted-foreground">
            {t("users.none")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-8" />
                <TableHead>{t("users.userId")}</TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("users.realm")}
                </TableHead>
                <TableHead>{t("users.state")}</TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("users.expire")}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("users.name")}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("users.tfa")}
                </TableHead>
                <TableHead>{t("users.groups")}</TableHead>
                <TableHead>{t("users.comment")}</TableHead>
                <TableHead className="w-0">
                  <span className="sr-only">{t("common:actions")}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {usersQuery.data.map((user: AccessUser) => {
                const isOpen = expanded === user.userid;
                return (
                  <Fragment key={user.userid}>
                    <TableRow
                      className="cursor-pointer"
                      onClick={() => {
                        setExpanded(isOpen ? null : user.userid);
                      }}
                    >
                      <TableCell className="text-muted-foreground">
                        {isOpen ? (
                          <ChevronDown className="h-4 w-4" />
                        ) : (
                          <ChevronRight className="h-4 w-4" />
                        )}
                      </TableCell>
                      <TableCell className="font-mono text-[12.5px] font-medium">
                        {user.userid}
                        <ClusterHistoryButton
                          history={clusterHistories.accessUser(
                            clusterId,
                            user.userid,
                          )}
                          title={user.userid}
                        />
                      </TableCell>
                      <TableCell className="hidden font-mono text-[12.5px] text-muted-foreground md:table-cell">
                        {realmOf(user.userid)}
                      </TableCell>
                      <TableCell>
                        {user.enable === false ? (
                          <Badge variant="secondary">
                            {t("common:disabled")}
                          </Badge>
                        ) : isExpired(user, nowSeconds) ? (
                          <Badge variant="warning">{t("users.expired")}</Badge>
                        ) : (
                          <Badge variant="healthy">{t("common:enabled")}</Badge>
                        )}
                      </TableCell>
                      <TableCell className="hidden text-muted-foreground md:table-cell">
                        <ExpiryLabel expire={user.expire} />
                      </TableCell>
                      <TableCell className="hidden text-muted-foreground md:table-cell">
                        {`${user.firstname ?? ""} ${user.lastname ?? ""}`.trim() ||
                          "—"}
                      </TableCell>
                      <TableCell className="hidden text-muted-foreground md:table-cell">
                        {tfaLabel(user, nowSeconds, t)}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {user.groups || "—"}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {user.comment || "—"}
                      </TableCell>
                      <TableCell className="whitespace-nowrap py-1 text-right">
                        <PermissionsButton
                          name={user.userid}
                          allowed={mayReadPermissionsOf(
                            capabilities.privileges,
                            user.userid,
                            ownTokenId,
                          )}
                          onOpen={() => {
                            setPermissionsOf(user.userid);
                          }}
                        />
                        {manageable && isTfaLocked(user) && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="h-8 w-8 text-muted-foreground"
                            aria-label={t("users.unlockLabel", {
                              name: user.userid,
                            })}
                            onClick={(e) => {
                              e.stopPropagation();
                              setUnlockTarget(user.userid);
                            }}
                          >
                            <LockOpen className="h-4 w-4" />
                          </Button>
                        )}
                        {manageable && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="h-8 w-8 text-muted-foreground"
                            aria-label={t("editLabel", { name: user.userid })}
                            onClick={(e) => {
                              e.stopPropagation();
                              setEditTarget(user.userid);
                            }}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                        )}
                        {/* Proxmox's own console offers no Remove for root@pam; the API refuses it too. */}
                        {manageable && user.userid !== "root@pam" && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="h-8 w-8 text-muted-foreground hover:text-destructive"
                            aria-label={t("deleteLabel", {
                              name: user.userid,
                            })}
                            onClick={(e) => {
                              e.stopPropagation();
                              setDeleteTarget(user);
                            }}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        )}
                      </TableCell>
                    </TableRow>
                    {isOpen && (
                      <TableRow className="hover:bg-transparent">
                        <TableCell
                          colSpan={columns}
                          className="bg-foreground/[0.03] py-3 pl-[3.25rem]"
                        >
                          <UserTokens
                            clusterId={clusterId}
                            userid={user.userid}
                            manageable={manageable}
                            privileges={capabilities.privileges}
                            ownTokenId={ownTokenId}
                          />
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                );
              })}
            </TableBody>
          </Table>
        )}

        {/* Deleting a PVE user takes every API token it owns with it, and
            Proxmox cannot recreate those secrets — so this confirms, like the
            less destructive group and role deletes already do.

            It is held open while the DELETE is in flight. Closing it would not
            recall the request, and the refusal, arriving after the operator
            had moved on, would open the delete's override over whatever they
            were doing — a prompt to force-delete a user has been seen over
            that user's edit form. Held, the refusal lands on the dialog it
            answers. */}
        <AlertDialog
          open={deleteTarget !== null}
          onOpenChange={(open) => {
            if (!open && !deleteUser.isPending) setDeleteTarget(null);
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {t("users.deleteTitle", { name: deleteTarget?.userid ?? "" })}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t("users.deleteDescription")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={deleteUser.isPending}>
                {t("common:cancel")}
              </AlertDialogCancel>
              <AlertDialogAction
                className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
                disabled={deleteUser.isPending}
                onClick={(e: React.MouseEvent) => {
                  e.preventDefault();
                  if (deleteTarget) {
                    handleDelete(deleteTarget.userid, false);
                    holdFocusInDialog(e);
                  }
                }}
              >
                {deleteUser.isPending
                  ? t("common:deleting")
                  : t("users.deleteUser")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>

        {/* Proxmox's own confirmation, held while the request is out. */}
        <AlertDialog
          open={unlockTarget !== null}
          onOpenChange={(open) => {
            if (!open && !unlockTFA.isPending) setUnlockTarget(null);
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {t("users.unlockTitle", { name: unlockTarget ?? "" })}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t("users.unlockDescription")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={unlockTFA.isPending}>
                {t("common:cancel")}
              </AlertDialogCancel>
              <AlertDialogAction
                disabled={unlockTFA.isPending}
                onClick={(e: React.MouseEvent) => {
                  e.preventDefault();
                  if (unlockTarget) {
                    handleUnlock(unlockTarget);
                    holdFocusInDialog(e);
                  }
                }}
              >
                {unlockTFA.isPending
                  ? t("users.unlocking")
                  : t("users.unlockAction")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>

        {/* Keyed on the account, so the form state is always that account's:
            what was typed, the error, and the refused edit its override would
            force can never carry over to another. */}
        {editTarget !== null && (
          <EditUserDialog
            key={editTarget}
            clusterId={clusterId}
            userid={editTarget}
            onClose={() => {
              setEditTarget(null);
            }}
          />
        )}

        {permissionsOf !== null && (
          <PermissionsDialog
            clusterId={clusterId}
            id={permissionsOf}
            onClose={() => {
              setPermissionsOf(null);
            }}
          />
        )}

        {deleteConflict && (
          <SelfCredentialConfirm
            // A refusal for another user is a new dialog: nothing typed for the
            // last one carries over.
            key={deleteConflict.userid}
            title={t("users.deleteConflictTitle")}
            message={deleteConflict.message}
            confirmValue={deleteConflict.userid}
            actionLabel={t("users.deleteUser")}
            pending={deleteUser.isPending}
            onCancel={() => {
              setDeleteConflict(null);
            }}
            onConfirm={() => {
              handleDelete(deleteConflict.userid, true);
            }}
          />
        )}
      </>
    </Panel>
  );
}

/**
 * Edits one Proxmox user, seeded from the per-user detail endpoint.
 *
 * Mounted only while a target is set, and keyed on it by the section, so the
 * form state resets for free on close, and on a change of account, rather than
 * needing an effect to clear it.
 *
 * The form is drawn only from an account that was actually read, and a save
 * carries only the fields the operator touched. Both follow from the update
 * being tristate per field — omitted leaves the stored value alone, empty
 * clears it — so sending what the form merely displays writes it back, and what
 * it displays can be wrong. Values cached before the Proxmox UI changed them
 * were written back over the change, re-enabling an account disabled there; and
 * the form of an account that failed to load showed every field empty with
 * "Account enabled" ticked, so saving it cleared the stored comment and e-mail
 * and enabled the account.
 *
 * Disabling an account is the interesting case: PVE checks the owning user when
 * it verifies an API token, so disabling the user Nexara authenticates as
 * breaks the cluster connection just as a delete would. The server refuses that
 * with a 409, and the type-to-confirm override is this dialog's own: it re-sends
 * the refused edit with force, and Cancel goes back to the form. It is not
 * handed up to the section, whose override is the DELETE's — an earlier version
 * did that, so confirming an edit force-deleted the user and all its tokens.
 */
function EditUserDialog({
  clusterId,
  userid,
  onClose,
}: {
  clusterId: string;
  userid: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const userQuery = useAccessUser(clusterId, userid);
  const updateUser = useUpdateAccessUser(clusterId);
  const updateUserOnce = useSingleFlight(updateUser.mutateAsync);
  const inCluster = useInCluster(clusterId);

  // null means "untouched": the fetched value shows through until edited, and
  // the field stays out of the save.
  const [comment, setComment] = useState<string | null>(null);
  const [email, setEmail] = useState<string | null>(null);
  const [enable, setEnable] = useState<boolean | null>(null);
  const [firstname, setFirstname] = useState<string | null>(null);
  const [lastname, setLastname] = useState<string | null>(null);
  const [groups, setGroups] = useState<string[] | null>(null);
  const [expire, setExpire] = useState<string | null>(null);
  const [error, setError] = useState("");
  // The edit as it was refused, so the override confirms exactly that one.
  const [conflict, setConflict] = useState<{
    message: string;
    edit: UpdateAccessUserInput;
  } | null>(null);

  const currentComment = comment ?? userQuery.data?.comment ?? "";
  const currentEmail = email ?? userQuery.data?.email ?? "";
  const storedEnable = userQuery.data?.enable ?? true;
  const currentEnable = enable ?? storedEnable;
  const currentFirstname = firstname ?? userQuery.data?.firstname ?? "";
  const currentLastname = lastname ?? userQuery.data?.lastname ?? "";
  const currentGroups = groups ?? userQuery.data?.groups ?? [];
  // The field holds a day, so a day left as it was is not sent: that would
  // move a stored expiry to the start of its day (as TokenEdit.js does).
  const storedExpire = epochToDateInput(userQuery.data?.expire);
  const currentExpire = expire ?? storedExpire;

  // What the PUT carries: the touched fields and nothing else. Save is held
  // until there is at least one, so an edit is never empty. Groups go as the
  // whole membership, as Proxmox's dialog sends them, never with append.
  const changes = {
    ...(comment !== null ? { comment } : {}),
    ...(email !== null ? { email } : {}),
    // Ticked back to what was read is no change.
    ...(enable !== null && enable !== storedEnable ? { enable } : {}),
    ...(firstname !== null ? { firstname } : {}),
    ...(lastname !== null ? { lastname } : {}),
    ...(groups !== null ? { groups: groups.join(",") } : {}),
    ...(expire !== null && expire !== storedExpire
      ? { expire: dateInputToEpoch(expire) }
      : {}),
  };
  const touched = Object.keys(changes).length > 0;

  // The hook opts out of the global toast because the open dialog reports its
  // own errors, but mutate()'s per-call callbacks do not run once the component
  // is gone, so save settles through the promise instead, and a failure nobody
  // is looking at is toasted (see useSaveOutcome, which also keeps the toast
  // out of a session that has ended). This component IS the dialog, mounted
  // only while it is open.
  const settle = useSaveOutcome();

  const save = (edit: UpdateAccessUserInput, force: boolean) => {
    setError("");
    // Named: it can land on another page, or over another account's open Edit
    // dialog.
    const action = inCluster(t("users.savingAction", { name: edit.userid }));
    const sent = updateUserOnce({ ...edit, force });
    if (sent === null) return;
    settle(sent, {
      action,
      // A forced save is past the self-credential refusal, so a 409 to it is
      // an error like any other, in the words the server gave it: only an
      // unforced one has an override to be sent to.
      lateFailure: (err) =>
        !force && isOverridable(err)
          ? refusedBeyondOverride(action)
          : undefined,
      // Not once dismissed: onClose would close whichever dialog has been
      // opened in this one's place.
      onSuccess: onClose,
      onError: (err) => {
        // A forced save is past the self-credential refusal, so whatever it
        // fails with is an error for the form, never a second override.
        if (!force && isOverridable(err)) {
          setConflict({ message: err.message, edit });
          return;
        }
        setConflict(null);
        setError(errorMessage(err, t("users.updateFailed")));
      },
    });
  };

  const handleSave = (e: React.SyntheticEvent) => {
    e.preventDefault();
    // Save is disabled until a field is touched, but a submit that does not go
    // through the button (form.requestSubmit) would still send an empty edit.
    if (!touched) return;
    save({ userid, ...changes }, false);
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90vh] max-w-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("editTitle", { name: userid })}</DialogTitle>
        </DialogHeader>
        {/* Keyed on the account having been read rather than on isLoading: a
            read that is paused (offline, or retrying while the tab is in the
            background) is neither loading nor failed and has no data, and the
            form drawn for it would be the empty one. And on data rather than
            on isError, because TanStack keeps the last good data through a
            failed refresh, which the form reports in a notice instead of
            disappearing under the operator. */}
        {userQuery.data !== undefined ? (
          <form onSubmit={handleSave} className="space-y-4">
            {userQuery.isError && (
              <p role="status" className="text-xs text-destructive">
                {t("users.loadFailedStale", {
                  error: errorMessage(userQuery.error, t("users.loadFailed")),
                })}
              </p>
            )}
            <GroupsPicker
              clusterId={clusterId}
              value={currentGroups}
              onChange={setGroups}
            />
            <ExpireField
              id="edit-expire"
              label={t("users.expire")}
              value={currentExpire}
              onChange={setExpire}
            />
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={currentEnable}
                onChange={(e) => {
                  setEnable(e.target.checked);
                }}
              />
              {t("users.accountEnabled")}
            </label>
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2">
                <Label htmlFor="edit-firstname">{t("users.firstName")}</Label>
                <Input
                  id="edit-firstname"
                  value={currentFirstname}
                  onChange={(e) => {
                    setFirstname(e.target.value);
                  }}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="edit-lastname">{t("users.lastName")}</Label>
                <Input
                  id="edit-lastname"
                  value={currentLastname}
                  onChange={(e) => {
                    setLastname(e.target.value);
                  }}
                />
              </div>
            </div>
            <div className="space-y-2">
              <Label htmlFor="edit-email">{t("users.email")}</Label>
              <Input
                id="edit-email"
                type="email"
                value={currentEmail}
                onChange={(e) => {
                  setEmail(e.target.value);
                }}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="edit-comment">{t("users.comment")}</Label>
              <Input
                id="edit-comment"
                value={currentComment}
                onChange={(e) => {
                  setComment(e.target.value);
                }}
              />
            </div>
            {error && <p className="text-sm text-destructive">{error}</p>}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={onClose}>
                {t("common:cancel")}
              </Button>
              <Button type="submit" disabled={!touched || updateUser.isPending}>
                {updateUser.isPending ? t("common:saving") : t("common:save")}
              </Button>
            </DialogFooter>
          </form>
        ) : userQuery.isError ? (
          <div className="space-y-4">
            <p role="alert" className="text-sm text-destructive">
              {errorMessage(userQuery.error, t("users.loadFailed"))}
            </p>
            <div className="flex justify-end">
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  void userQuery.refetch();
                }}
              >
                {t("users.retry")}
              </Button>
            </div>
          </div>
        ) : (
          <Skeleton className="h-32 w-full" />
        )}
        {/* Stacked over this dialog, which stays open beneath it, so
            dismissing it returns to the form with the edit intact. */}
        {conflict && (
          <SelfCredentialConfirm
            title={t("users.saveConflictTitle")}
            message={conflict.message}
            confirmValue={conflict.edit.userid}
            actionLabel={t("users.saveAnyway")}
            pending={updateUser.isPending}
            onCancel={() => {
              setConflict(null);
            }}
            onConfirm={() => {
              save(conflict.edit, true);
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
