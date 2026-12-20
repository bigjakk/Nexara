import { Fragment, useState } from "react";
import { ChevronDown, ChevronRight, Pencil, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";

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
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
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
  useAccessGroup,
  useAccessGroups,
  useCreateAccessGroup,
  useDeleteAccessGroup,
  useUpdateAccessGroup,
} from "../api/access-queries";
import { SelfCredentialConfirm } from "./SelfCredentialConfirm";
import { isOverridable, refusedBeyondOverride } from "./selfCredentialRefusal";
import { useInCluster, useSingleFlight } from "./accessSaves";

interface Props {
  clusterId: string;
  capabilities: AccessCapabilities;
}

export function AccessGroupsSection({ clusterId, capabilities }: Props) {
  const { t } = useTranslation("access");
  const { canManage } = useAuth();
  const groupsQuery = useAccessGroups(clusterId);
  const createGroup = useCreateAccessGroup(clusterId);
  const deleteGroup = useDeleteAccessGroup(clusterId);
  const createGroupOnce = useSingleFlight(createGroup.mutateAsync);
  const deleteGroupOnce = useSingleFlight(deleteGroup.mutateAsync);
  const inCluster = useInCluster(clusterId);

  const [expanded, setExpanded] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [groupid, setGroupid] = useState("");
  const [comment, setComment] = useState("");
  const [error, setError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);
  // Set when the server refuses a delete because the user of Nexara's own
  // token is in the group; its override force-deletes.
  const [deleteConflict, setDeleteConflict] = useState<{
    message: string;
    groupid: string;
  } | null>(null);
  const [editTarget, setEditTarget] = useState<{
    groupid: string;
    comment: string;
  } | null>(null);

  const manageable = canManage("access") && capabilities.canModifyUsers;
  const columns = manageable ? 4 : 3;

  // The hook opts out of the global error toast, because the open dialog shows
  // its failure itself; the save settles through its promise, so that one that
  // settles after the dialog has gone is toasted instead of lost (see
  // useSaveOutcome). This section opens the create dialog again and again, so
  // it is told apart by its open flag.
  const settleCreate = useSaveOutcome(createOpen);
  // A delete is heard by the confirmation that sent it: the plain one, or the
  // override over it. Neither is held while its request is out, and Enter on
  // another group's Delete opens that one's in its place.
  const settleDelete = useSaveOutcome(
    deleteTarget !== null
      ? `ask:${deleteTarget}`
      : deleteConflict
        ? `force:${deleteConflict.groupid}`
        : null,
  );

  const handleDelete = (target: string, force: boolean) => {
    const action = inCluster(t("groups.deletingAction", { name: target }));
    const sent = deleteGroupOnce({ groupid: target, force });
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
          setDeleteConflict({ message: err.message, groupid: target });
          return;
        }
        // The section has nowhere to show it, so it is toasted.
        toast.error(
          t("actionFailed", {
            action,
            reason:
              err instanceof ApiClientError
                ? err.message
                : t("groups.deleteFailed"),
          }),
        );
      },
    });
  };

  const handleCreate = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError("");
    const id = groupid.trim();
    const sent = createGroupOnce({
      groupid: id,
      ...(comment ? { comment } : {}),
    });
    if (sent === null) return;
    settleCreate(sent, {
      action: inCluster(t("groups.creatingAction", { name: id })),
      // Not once the dialog has been dismissed: this would close, and clear,
      // whichever one has been opened in its place.
      onSuccess: () => {
        setCreateOpen(false);
        setGroupid("");
        setComment("");
      },
      // A dismissal keeps what was typed, which is this section's and not the
      // dialog's, so a group that was created after one would leave its own
      // id for the next Create to repeat. Put it away as a success does,
      // unless a dialog is open: that one is showing the same text as its own.
      onLateSuccess: (_, { open }) => {
        if (!open) {
          setGroupid("");
          setComment("");
        }
      },
      onError: (err) => {
        setError(
          err instanceof ApiClientError
            ? err.message
            : t("groups.createFailed"),
        );
      },
    });
  };

  const groupCount = groupsQuery.data?.length ?? 0;

  return (
    <Panel
      flush
      title={t("groups.title")}
      aside={
        groupCount === 0 ? undefined : t("groups.aside", { count: groupCount })
      }
      actions={
        manageable ? (
          <Dialog
            open={createOpen}
            onOpenChange={(open) => {
              setCreateOpen(open);
              if (!open) setError("");
            }}
          >
            <DialogTrigger asChild>
              <Button size="sm">
                <Plus className="h-4 w-4" />
                {t("groups.createGroup")}
              </Button>
            </DialogTrigger>
            <DialogContent className="max-w-sm">
              <DialogHeader>
                <DialogTitle>{t("groups.createGroup")}</DialogTitle>
              </DialogHeader>
              <form onSubmit={handleCreate} className="space-y-4">
                <div className="space-y-2">
                  <Label htmlFor="group-id">{t("groups.groupId")}</Label>
                  <Input
                    id="group-id"
                    value={groupid}
                    onChange={(e) => {
                      setGroupid(e.target.value);
                    }}
                    required
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="group-comment">{t("groups.comment")}</Label>
                  <Input
                    id="group-comment"
                    value={comment}
                    onChange={(e) => {
                      setComment(e.target.value);
                    }}
                  />
                </div>
                {error && <p className="text-sm text-destructive">{error}</p>}
                <DialogFooter>
                  <Button
                    type="submit"
                    disabled={!groupid.trim() || createGroup.isPending}
                  >
                    {createGroup.isPending
                      ? t("common:creating")
                      : t("common:create")}
                  </Button>
                </DialogFooter>
              </form>
            </DialogContent>
          </Dialog>
        ) : undefined
      }
    >
      <>
        {!groupsQuery.data || groupsQuery.data.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={groupsQuery}
              subject={t("groups.listSubject")}
              empty={t("groups.none")}
              skeletonClassName="h-20 w-full"
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-8" />
                <TableHead>{t("groups.group")}</TableHead>
                <TableHead>{t("groups.comment")}</TableHead>
                {manageable && (
                  <TableHead className="w-0">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {groupsQuery.data.map((group) => {
                const isOpen = expanded === group.groupid;
                return (
                  <Fragment key={group.groupid}>
                    <TableRow
                      className="cursor-pointer"
                      onClick={() => {
                        setExpanded(isOpen ? null : group.groupid);
                      }}
                    >
                      <TableCell className="text-muted-foreground">
                        {isOpen ? (
                          <ChevronDown className="h-4 w-4" />
                        ) : (
                          <ChevronRight className="h-4 w-4" />
                        )}
                      </TableCell>
                      <TableCell className="font-medium">
                        {group.groupid}
                        <ClusterHistoryButton
                          history={clusterHistories.accessGroup(
                            clusterId,
                            group.groupid,
                          )}
                          title={group.groupid}
                        />
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {group.comment || "—"}
                      </TableCell>
                      {manageable && (
                        <TableCell className="whitespace-nowrap py-1 text-right">
                          {/* Proxmox admits a group named "." or "..";
                              Nexara cannot address one (lib/api-path.ts), so
                              the row shows why in place of its actions — as
                              text, since a disabled button's title never
                              shows. */}
                          {unaddressableHint(group.groupid) !== null ? (
                            <span className="text-xs text-muted-foreground">
                              {unaddressableHint(group.groupid)}
                            </span>
                          ) : (
                            <>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground"
                                aria-label={t("editLabel", {
                                  name: group.groupid,
                                })}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setEditTarget({
                                    groupid: group.groupid,
                                    comment: group.comment ?? "",
                                  });
                                }}
                              >
                                <Pencil className="h-4 w-4" />
                              </Button>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground hover:text-destructive"
                                aria-label={t("deleteLabel", {
                                  name: group.groupid,
                                })}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setDeleteTarget(group.groupid);
                                }}
                              >
                                <Trash2 className="h-4 w-4" />
                              </Button>
                            </>
                          )}
                        </TableCell>
                      )}
                    </TableRow>
                    {isOpen && (
                      <TableRow className="hover:bg-transparent">
                        <TableCell
                          colSpan={columns}
                          className="bg-foreground/[0.03] py-3 pl-[3.25rem]"
                        >
                          <GroupMembers
                            clusterId={clusterId}
                            groupid={group.groupid}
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

        {/* Keyed on the group, so that the dialog of another is a new one: this
            one is not held while its request is out, and Tab walks out of it to
            the Edit buttons behind the modal, which a pointer cannot reach.
            Without the key, Enter on another group's would give it the form
            state, the error and the pending save of the first. */}
        {editTarget && (
          <EditGroupDialog
            key={editTarget.groupid}
            clusterId={clusterId}
            groupid={editTarget.groupid}
            initialComment={editTarget.comment}
            onClose={() => {
              setEditTarget(null);
            }}
          />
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
                {t("groups.deleteTitle", { name: deleteTarget ?? "" })}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t("groups.deleteDescription")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("common:cancel")}</AlertDialogCancel>
              <AlertDialogAction
                className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
                disabled={deleteGroup.isPending}
                onClick={(e: React.MouseEvent) => {
                  e.preventDefault();
                  if (deleteTarget) handleDelete(deleteTarget, false);
                }}
              >
                {deleteGroup.isPending
                  ? t("common:deleting")
                  : t("groups.deleteGroup")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>

        {deleteConflict && (
          <SelfCredentialConfirm
            key={deleteConflict.groupid}
            title={t("groups.deleteConflictTitle")}
            message={deleteConflict.message}
            confirmValue={deleteConflict.groupid}
            actionLabel={t("groups.deleteGroup")}
            pending={deleteGroup.isPending}
            onCancel={() => {
              setDeleteConflict(null);
            }}
            onConfirm={() => {
              handleDelete(deleteConflict.groupid, true);
            }}
          />
        )}
      </>
    </Panel>
  );
}

/**
 * Group members, fetched lazily when the row is expanded — or, for a group
 * Nexara cannot address, why not: reading them needs the same path, which
 * apiPath refuses to build.
 */
function GroupMembers(props: { clusterId: string; groupid: string }) {
  const hint = unaddressableHint(props.groupid);
  if (hint !== null) {
    return <p className="text-sm text-muted-foreground">{hint}</p>;
  }
  return <AddressableGroupMembers {...props} />;
}

function AddressableGroupMembers({
  clusterId,
  groupid,
}: {
  clusterId: string;
  groupid: string;
}) {
  const { t } = useTranslation("access");
  const groupQuery = useAccessGroup(clusterId, groupid);

  const members = groupQuery.data?.members ?? [];
  if (members.length === 0) {
    return (
      <QueryStateNotice
        query={groupQuery}
        subject={t("groups.membersSubject")}
        empty={t("groups.noMembers")}
        skeletonClassName="h-10 w-full"
      />
    );
  }

  return (
    <div>
      <p className="mb-2 text-sm font-semibold">{t("groups.members")}</p>
      <div className="flex flex-wrap gap-1.5">
        {members.map((m) => (
          <code
            key={m}
            className="rounded-[5px] bg-foreground/[0.07] px-1.5 py-0.5 font-mono text-[12.5px]"
          >
            {m}
          </code>
        ))}
      </div>
    </div>
  );
}

/**
 * Edits a group's comment.
 *
 * The comment is always sent, even when unchanged: the API treats an omitted
 * comment as "leave alone" and an empty one as "clear", so a form that only
 * sent non-empty values could never clear a comment.
 */
function EditGroupDialog({
  clusterId,
  groupid,
  initialComment,
  onClose,
}: {
  clusterId: string;
  groupid: string;
  initialComment: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const updateGroup = useUpdateAccessGroup(clusterId);
  const updateGroupOnce = useSingleFlight(updateGroup.mutateAsync);
  const inCluster = useInCluster(clusterId);
  const [comment, setComment] = useState(initialComment);
  const [error, setError] = useState("");

  // The hook opts out of the global error toast because this dialog shows its
  // own failure, and mutate()'s per-call callbacks do not run once the dialog
  // is gone, so the save settles through its promise (see useSaveOutcome). This
  // component IS the dialog, mounted only while it is open and, being keyed on
  // its group, once for each.
  const settle = useSaveOutcome();

  const handleSave = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError("");
    const sent = updateGroupOnce({ groupid, comment });
    if (sent === null) return;
    settle(sent, {
      // Named: it can land on another page, or over another group's open Edit
      // dialog.
      action: inCluster(t("groups.savingAction", { name: groupid })),
      // Not once dismissed: onClose would close whichever dialog has been
      // opened in this one's place.
      onSuccess: onClose,
      onError: (err) => {
        setError(
          err instanceof ApiClientError
            ? err.message
            : t("groups.updateFailed"),
        );
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle>{t("editTitle", { name: groupid })}</DialogTitle>
        </DialogHeader>
        <form onSubmit={handleSave} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="edit-group-comment">{t("groups.comment")}</Label>
            <Input
              id="edit-group-comment"
              value={comment}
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
            <Button type="submit" disabled={updateGroup.isPending}>
              {updateGroup.isPending ? t("common:saving") : t("common:save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
