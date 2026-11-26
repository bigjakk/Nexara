import { useTranslation } from "react-i18next";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  useSnapshotNotes,
  useUpdateSnapshotNotes,
} from "../api/backup-queries";
import { pbsSnapshotKey } from "../lib/pbs-namespace";
import type { PBSSnapshot } from "../types/backup";
import { NotesDialog } from "./NotesDialog";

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
  // An answer without a string comment is not a note: saving over it would
  // write "" and erase whatever PBS holds.
  const comment =
    typeof notes.data?.comment === "string" ? notes.data.comment : undefined;
  const loadError = notes.isError
    ? describeError(notes.error)
    : notes.data !== undefined && comment === undefined
      ? t("snapshotNotesDialog.unreadable")
      : null;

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
