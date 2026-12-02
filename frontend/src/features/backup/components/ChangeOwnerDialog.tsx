import { useId, useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useChangeBackupOwner } from "../api/backup-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { pbsGroupKey } from "../lib/pbs-namespace";
import { usePBSUsers } from "@/features/pbs-server/access/api/pbs-access-queries";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";

/** A backup group and its owner: its row, or any snapshot of it. */
interface OwnedGroup {
  pbs_server_id: string;
  datastore: string;
  /** "" is the root. */
  ns: string;
  backup_type: string;
  backup_id: string;
  owner: string;
}

interface ChangeOwnerDialogProps {
  pbsId: string;
  /** The group: the owner is the group's, not one snapshot's. */
  group: OwnedGroup;
  /** How many snapshots the group holds, as the list shows them. */
  groupSize: number;
  /**
   * The server's own token: what a storage made with it signs in as, and the
   * only owner filled in, unless it already owns the group. Filling in any
   * other would make one unread click move a group off that token.
   */
  serverToken: string | undefined;
  /** Other owners to offer, as the list shows them. */
  suggestions: readonly string[];
  onClose: () => void;
}

// What the server side asks of an owner: some @ some, no white space.
const OWNER = /^\S+@\S+$/;

/**
 * Gives a backup group to another user or API token. PBS adds a snapshot to a
 * group only for its owner, or the owner's user when the owner is a token, so a
 * storage signing in as anyone else fails with "backup owner check failed".
 */
export function ChangeOwnerDialog({
  pbsId,
  group: target,
  groupSize,
  serverToken,
  suggestions,
  onClose,
}: ChangeOwnerDialogProps) {
  const { t } = useTranslation("backup");
  const changeMutation = useChangeBackupOwner();
  const settle = useSaveOutcome(pbsGroupKey(target));
  const [owner, setOwner] = useState(() =>
    serverToken !== undefined && serverToken !== target.owner
      ? serverToken
      : "",
  );
  // PBS's own choices (AuthidSelector): its users, then their tokens. A read
  // that fails or is not allowed leaves the text field as it was.
  const can = usePBSServerCan(pbsId);
  const pbsUsers = usePBSUsers(pbsId, {
    includeTokens: true,
    enabled: can.server("view", "pbs"),
  }).data;
  const fromPBS = [
    ...(pbsUsers ?? []).map((u) => u.userid),
    ...(pbsUsers ?? []).flatMap((u) => (u.tokens ?? []).map((tok) => tok.tokenid)),
  ];
  const offered = [
    ...new Set([
      ...fromPBS,
      ...(serverToken === undefined ? [] : [serverToken]),
      ...suggestions,
    ]),
  ];
  const inputId = useId();
  const listId = useId();
  const group = `${target.backup_type}/${target.backup_id}`;
  const trimmed = owner.trim();
  const ready = OWNER.test(trimmed) && trimmed !== target.owner;

  const handleSubmit = () => {
    if (!ready) return;
    settle(
      changeMutation.mutateAsync({
        pbsId,
        store: target.datastore,
        body: {
          ns: target.ns,
          backup_type: target.backup_type,
          backup_id: target.backup_id,
          owner: trimmed,
        },
      }),
      {
        action: t("changeOwnerDialog.changingAction", { group }),
        onSuccess: onClose,
        onError: () => undefined, // shown below from the mutation's state
      },
    );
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
          <DialogTitle>{t("changeOwnerDialog.title", { group })}</DialogTitle>
          <DialogDescription>
            <Trans
              t={t}
              i18nKey={
                target.ns === ""
                  ? "changeOwnerDialog.description"
                  : "changeOwnerDialog.descriptionInNamespace"
              }
              count={groupSize}
              values={{
                group,
                datastore: target.datastore,
                namespace: target.ns,
                owner: target.owner || t("changeOwnerDialog.noOne"),
              }}
              components={{
                owner: <span className="font-medium text-foreground" />,
              }}
            />
          </DialogDescription>
        </DialogHeader>
        <p className="text-sm text-muted-foreground">
          {t("changeOwnerDialog.explanation")}
        </p>
        <div className="space-y-1.5">
          <Label htmlFor={inputId}>{t("changeOwnerDialog.newOwner")}</Label>
          <Input
            id={inputId}
            list={listId}
            value={owner}
            onChange={(e) => {
              setOwner(e.target.value);
            }}
            placeholder="user@realm!token"
            autoComplete="off"
          />
          <datalist id={listId}>
            {offered.map((s) => (
              <option key={s} value={s} />
            ))}
          </datalist>
        </div>
        {changeMutation.error !== null && (
          <p className="text-sm text-destructive">
            {changeMutation.error.message}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={handleSubmit}
            disabled={!ready || changeMutation.isPending}
          >
            {changeMutation.isPending
              ? t("changeOwnerDialog.changing")
              : t("changeOwnerDialog.changeOwner")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
