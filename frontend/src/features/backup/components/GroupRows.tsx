import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown, ChevronRight, MoreHorizontal } from "lucide-react";
import { TableCell, TableRow } from "@/components/ui/table";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { CheckField, Field } from "@/components/page/Field";
import { DateTime } from "@/components/DateTime";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useDeleteBackupGroup,
  useMoveBackupGroup,
} from "../api/pbs-namespace-queries";
import type { ContentGroup } from "../lib/pbs-content";
import { nsLabel } from "../lib/pbs-namespace";
import { ChangeOwnerDialog } from "./ChangeOwnerDialog";
import { GroupNotesDialog } from "./SnapshotNotesDialog";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { PruneDialog } from "./PruneDialog";

/**
 * What a group's row asks for, as PBS's group menu offers it (Content.js
 * GroupCmdMenu). A verify starts at once; the others open a dialog.
 */
export interface GroupAction {
  kind: "notes" | "verify" | "owner" | "prune" | "move" | "remove";
  group: ContentGroup;
}

/** A group as PBS names it: "vm/101". */
function groupLabel(group: ContentGroup): string {
  return `${group.backup_type}/${group.backup_id}`;
}

interface GroupRowProps {
  group: ContentGroup;
  expanded: boolean;
  onToggle: () => void;
  /** Whether the table shows its Namespace column (it folds below md). */
  showNamespace: boolean;
  /** manage:backup on the server's scope: notes, verify, owner, prune and move. */
  canManage: boolean;
  /** delete:backup on the server's scope: remove. */
  canDelete: boolean;
  /** Whether the server's PBS moves groups (4.1.9). */
  canMove: boolean;
  /** Whether the table has its actions column. */
  showActions: boolean;
  onAction: (action: GroupAction) => void;
}

/**
 * A backup group's row, above its snapshots: its count, last backup and owner,
 * the first line of its note when PBS listed it, and the group's actions.
 */
export function GroupRow({
  group,
  expanded,
  onToggle,
  showNamespace,
  canManage,
  canDelete,
  canMove,
  showActions,
  onAction,
}: GroupRowProps) {
  const { t } = useTranslation("backup");
  const label = groupLabel(group);
  const expandable = group.snapshots.length > 0;
  const act = (kind: GroupAction["kind"]) => () => {
    onAction({ kind, group });
  };

  return (
    <TableRow
      className={expandable ? "cursor-pointer" : undefined}
      onClick={expandable ? onToggle : undefined}
    >
      <TableCell className="pr-0 text-muted-foreground">
        {expandable &&
          (expanded ? (
            <ChevronDown className="h-4 w-4" />
          ) : (
            <ChevronRight className="h-4 w-4" />
          ))}
      </TableCell>
      <TableCell>
        <span className="whitespace-nowrap">
          <span className="font-mono font-semibold">{label}</span>{" "}
          <span className="text-xs text-muted-foreground">
            {t("groupRows.count", { count: group.count })}
          </span>
        </span>
        {group.comment !== "" && (
          <span className="block max-w-xs truncate text-xs text-muted-foreground">
            {group.comment}
          </span>
        )}
      </TableCell>
      <TableCell>{group.datastore}</TableCell>
      {showNamespace && (
        <TableCell className="text-muted-foreground">
          {nsLabel(group.ns)}
        </TableCell>
      )}
      <TableCell className="whitespace-nowrap">
        {group.lastBackup > 0 ? (
          <DateTime value={group.lastBackup * 1000} />
        ) : (
          "-"
        )}
      </TableCell>
      <TableCell colSpan={4} />
      <TableCell className="text-muted-foreground">
        {group.owner || "-"}
      </TableCell>
      {showActions && (
        <TableCell>
          {(canManage || canDelete) && (
            <div
              className="flex justify-end"
              onClick={(e) => {
                e.stopPropagation();
              }}
            >
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-7 w-7 p-0 text-muted-foreground"
                    aria-label={t("groupRows.actions", { group: label })}
                    title={t("groupRows.actions", { group: label })}
                  >
                    <MoreHorizontal className="h-4 w-4" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  {canManage && (
                    <DropdownMenuItem onSelect={act("notes")}>
                      {t("groupRows.notes")}
                    </DropdownMenuItem>
                  )}
                  {canManage && group.count > 0 && (
                    <DropdownMenuItem onSelect={act("verify")}>
                      {t("groupRows.verify")}
                    </DropdownMenuItem>
                  )}
                  {canManage && (
                    <DropdownMenuItem onSelect={act("owner")}>
                      {t("groupRows.changeOwner")}
                    </DropdownMenuItem>
                  )}
                  {canManage && group.count > 0 && (
                    <DropdownMenuItem onSelect={act("prune")}>
                      {t("groupRows.prune")}
                    </DropdownMenuItem>
                  )}
                  {canManage && canMove && (
                    <DropdownMenuItem onSelect={act("move")}>
                      {t("groupRows.move")}
                    </DropdownMenuItem>
                  )}
                  {canDelete && (
                    <>
                      {canManage && <DropdownMenuSeparator />}
                      <DropdownMenuItem
                        className="text-destructive"
                        onSelect={act("remove")}
                      >
                        {t("groupRows.remove")}
                      </DropdownMenuItem>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          )}
        </TableCell>
      )}
    </TableRow>
  );
}

interface GroupDialogsProps {
  pbsId: string;
  /** What a group's row asked for; null shows nothing. */
  action: GroupAction | null;
  onClose: () => void;
  /** The server's own token, which Change owner fills in. */
  serverToken: string | undefined;
  /** Other owners to offer. */
  ownerSuggestions: readonly string[];
  /** manage:backup on the server's scope, which stopping a move takes. */
  canManage: boolean;
}

/** The dialogs a group's row opens: notes, owner, prune, move and remove. */
export function GroupDialogs({
  pbsId,
  action,
  onClose,
  serverToken,
  ownerSuggestions,
  canManage,
}: GroupDialogsProps) {
  const { t } = useTranslation("backup");
  const removeMutation = useDeleteBackupGroup();
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const group = action?.group;

  return (
    <>
      {action?.kind === "notes" && group !== undefined && (
        <GroupNotesDialog
          key={group.key}
          pbsId={pbsId}
          group={group}
          onClose={onClose}
        />
      )}
      {action?.kind === "owner" && group !== undefined && (
        <ChangeOwnerDialog
          key={group.key}
          pbsId={pbsId}
          group={group}
          groupSize={group.count}
          serverToken={serverToken}
          suggestions={ownerSuggestions}
          onClose={onClose}
        />
      )}
      {action?.kind === "prune" && group !== undefined && (
        <PruneDialog
          key={group.key}
          pbsId={pbsId}
          store={group.datastore}
          group={group}
          onClose={onClose}
        />
      )}
      {action?.kind === "move" && group !== undefined && (
        <MoveGroupDialog
          key={group.key}
          pbsId={pbsId}
          group={group}
          onClose={onClose}
          onStarted={(upid, target) => {
            onClose();
            setTask({
              upid,
              title: t("groupRows.moveTask", {
                group: groupLabel(group),
                target: nsLabel(target),
              }),
            });
          }}
        />
      )}
      <TypeToConfirmDialog
        target={action?.kind === "remove" ? action.group : null}
        onClose={onClose}
        onConfirm={(removed) => {
          // The dialog closes now; PBS's refusal (the protected snapshots it
          // kept) is the app's error toast, in its own words.
          removeMutation.mutate({ pbsId, group: removed });
        }}
        title={(removed) =>
          t("groupRows.removeTitle", { group: groupLabel(removed) })
        }
        description={(removed) =>
          t(
            removed.ns === ""
              ? "groupRows.removeDescription"
              : "groupRows.removeDescriptionInNamespace",
            {
              group: groupLabel(removed),
              namespace: removed.ns,
              datastore: removed.datastore,
            },
          )
        }
        name={groupLabel}
        confirmLabel={t("groupRows.remove")}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={canManage}
        onClose={() => {
          setTask(null);
        }}
      />
    </>
  );
}

/**
 * PBS's Move Backup Group (window/GroupMove.js, 4.1.9): a target namespace of
 * the same datastore, and Merge Group, ticked, sent only when unticked.
 */
function MoveGroupDialog({
  pbsId,
  group,
  onClose,
  onStarted,
}: {
  pbsId: string;
  group: ContentGroup;
  onClose: () => void;
  onStarted: (upid: string, target: string) => void;
}) {
  const { t } = useTranslation("backup");
  const targetId = useId();
  const mergeId = useId();
  const [target, setTarget] = useState("");
  const [mergeGroup, setMergeGroup] = useState(true);
  const move = useMoveBackupGroup();
  const settle = useSaveOutcome();
  const label = groupLabel(group);

  const handleMove = () => {
    settle(move.mutateAsync({ pbsId, group, targetNS: target, mergeGroup }), {
      action: t("groupRows.movingAction", { group: label }),
      onSuccess: (result) => {
        onStarted(result.upid, target);
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {t("groupRows.moveTitle", { group: label })}
          </DialogTitle>
          <DialogDescription>
            {t("groupRows.moveDescription", {
              namespace: nsLabel(group.ns),
              datastore: group.datastore,
            })}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Field label={t("groupRows.targetNamespace")} htmlFor={targetId}>
            <PBSNamespaceSelect
              id={targetId}
              pbsId={pbsId}
              store={group.datastore}
              value={target}
              onChange={setTarget}
            />
          </Field>
          <CheckField
            id={mergeId}
            label={t("groupRows.mergeGroup")}
            hint={t("groupRows.mergeGroupHint")}
            checked={mergeGroup}
            onCheckedChange={setMergeGroup}
          />
        </div>
        {move.error !== null && (
          <p className="text-sm text-destructive">{move.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={handleMove}
            // PBS refuses a move into the group's own namespace.
            disabled={target === group.ns || move.isPending}
          >
            {t("groupRows.moveConfirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
