import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  useSnapshotNotes,
  useUpdateSnapshotNotes,
} from "../api/backup-queries";
import type { PBSSnapshot } from "../types/backup";

interface SnapshotNotesDialogProps {
  pbsId: string;
  snapshot: PBSSnapshot;
  onClose: () => void;
}

/**
 * Edits a snapshot's whole note. The list's comment is only the note's first
 * line, so the note is read from PBS when the dialog opens, and nothing is
 * editable until it has been: saving a first line over a longer note would
 * erase the rest.
 */
export function SnapshotNotesDialog({
  pbsId,
  snapshot,
  onClose,
}: SnapshotNotesDialogProps) {
  const { t } = useTranslation("backup");
  const group = `${snapshot.backup_type}/${snapshot.backup_id}`;
  const notes = useSnapshotNotes(pbsId, snapshot.datastore, snapshot);
  const saveMutation = useUpdateSnapshotNotes();
  const settle = useSaveOutcome(
    `${snapshot.datastore}/${group}/${String(snapshot.backup_time)}`,
  );
  // Null until the operator types: the field then shows the loaded note.
  const [draft, setDraft] = useState<string | null>(null);
  const fieldId = useId();

  // An answer without a string comment is not a note: saving over it would
  // write "" and erase whatever PBS holds.
  const loaded = typeof notes.data?.comment === "string";
  const value = draft ?? notes.data?.comment ?? "";

  const handleSave = () => {
    if (!loaded) return;
    settle(
      saveMutation.mutateAsync({
        pbsId,
        store: snapshot.datastore,
        body: {
          backup_type: snapshot.backup_type,
          backup_id: snapshot.backup_id,
          backup_time: snapshot.backup_time,
          comment: value,
        },
      }),
      {
        action: t("snapshotNotesDialog.savingAction", { group }),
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
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("snapshotNotesDialog.title", { group })}</DialogTitle>
          <DialogDescription>
            {t("snapshotNotesDialog.description")}
          </DialogDescription>
        </DialogHeader>
        {notes.isError || (notes.data !== undefined && !loaded) ? (
          <p role="alert" className="text-sm text-destructive">
            {notes.isError
              ? describeError(notes.error)
              : t("snapshotNotesDialog.unreadable")}
          </p>
        ) : (
          <div className="space-y-1.5">
            <Label htmlFor={fieldId}>{t("snapshotNotesDialog.note")}</Label>
            <Textarea
              id={fieldId}
              rows={6}
              maxLength={4096}
              value={value}
              disabled={!loaded}
              placeholder={loaded ? undefined : t("common:loading")}
              onChange={(e) => {
                setDraft(e.target.value);
              }}
              autoFocus
            />
          </div>
        )}
        {saveMutation.error !== null && (
          <p className="text-sm text-destructive">
            {saveMutation.error.message}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={handleSave}
            disabled={!loaded || saveMutation.isPending}
          >
            {saveMutation.isPending
              ? t("snapshotNotesDialog.saving")
              : t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
