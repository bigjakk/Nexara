import { useTranslation } from "react-i18next";
import type { UseQueryResult } from "@tanstack/react-query";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  useSnapshotNotes,
  useUpdateSnapshotNotes,
} from "../api/backup-queries";
import {
  useGroupNotes,
  useUpdateGroupNotes,
  type PBSGroupTarget,
} from "../api/pbs-namespace-queries";
import { pbsGroupKey, pbsSnapshotKey } from "../lib/pbs-namespace";
import type { PBSSnapshot } from "../types/backup";
import { NotesDialog } from "./NotesDialog";

/**
 * The note a read answered, or why there is none to edit. An answer without a
 * string comment is not a note: saving over it would write "" and erase
 * whatever PBS holds.
 */
function noteToEdit(
  notes: UseQueryResult<{ comment: string }>,
  unreadable: string,
): { comment: string | undefined; loadError: string | null } {
  const comment =
    typeof notes.data?.comment === "string" ? notes.data.comment : undefined;
  const loadError = notes.isError
    ? describeError(notes.error)
    : notes.data !== undefined && comment === undefined
      ? unreadable
      : null;
  return { comment, loadError };
}

interface SnapshotNotesDialogProps {
  pbsId: string;
  snapshot: PBSSnapshot;
  onClose: () => void;
}

/** Edits a PBS snapshot's whole note, read from PBS when it opens. */
export function SnapshotNotesDialog({
  pbsId,
  snapshot,
  onClose,
}: SnapshotNotesDialogProps) {
  const { t } = useTranslation("backup");
  const group = `${snapshot.backup_type}/${snapshot.backup_id}`;
  const notes = useSnapshotNotes(pbsId, snapshot.datastore, snapshot);
  const saveMutation = useUpdateSnapshotNotes();
  const settle = useSaveOutcome(pbsSnapshotKey(snapshot));
  const { comment, loadError } = noteToEdit(
    notes,
    t("snapshotNotesDialog.unreadable"),
  );

  return (
    <NotesDialog
      title={t("snapshotNotesDialog.title", { group })}
      description={t("snapshotNotesDialog.description")}
      notes={comment}
      loadError={loadError}
      saving={saveMutation.isPending}
      saveError={saveMutation.error?.message ?? null}
      onSave={(value) => {
        settle(
          saveMutation.mutateAsync({
            pbsId,
            store: snapshot.datastore,
            body: {
              ns: snapshot.ns,
              backup_type: snapshot.backup_type,
              backup_id: snapshot.backup_id,
              backup_time: snapshot.backup_time,
              comment: value,
            },
          }),
          {
            action: t("snapshotNotesDialog.savingAction", { group }),
            onSuccess: onClose,
            onError: () => undefined, // shown in the dialog from the mutation's state
          },
        );
      }}
      onClose={onClose}
    />
  );
}

interface GroupNotesDialogProps {
  pbsId: string;
  group: PBSGroupTarget & { pbs_server_id: string };
  onClose: () => void;
}

/** Edits a backup group's whole note, as PBS's Content view does from a group's row. */
export function GroupNotesDialog({
  pbsId,
  group,
  onClose,
}: GroupNotesDialogProps) {
  const { t } = useTranslation("backup");
  const label = `${group.backup_type}/${group.backup_id}`;
  const notes = useGroupNotes(pbsId, group);
  const saveMutation = useUpdateGroupNotes();
  const settle = useSaveOutcome(pbsGroupKey(group));
  const { comment, loadError } = noteToEdit(
    notes,
    t("snapshotNotesDialog.groupUnreadable"),
  );

  return (
    <NotesDialog
      title={t("snapshotNotesDialog.groupTitle", { group: label })}
      description={t("snapshotNotesDialog.groupDescription")}
      notes={comment}
      loadError={loadError}
      saving={saveMutation.isPending}
      saveError={saveMutation.error?.message ?? null}
      onSave={(value) => {
        settle(saveMutation.mutateAsync({ pbsId, group, comment: value }), {
          action: t("snapshotNotesDialog.savingAction", { group: label }),
          onSuccess: onClose,
          onError: () => undefined, // shown in the dialog from the mutation's state
        });
      }}
      onClose={onClose}
    />
  );
}
