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

interface NotesDialogProps {
  title: string;
  description: string;
  /** The whole note as read when the dialog opened; undefined until it has been. */
  notes: string | undefined;
  /** Why the note could not be read, when it could not; null otherwise. */
  loadError: string | null;
  saving: boolean;
  /** Why the save failed, while the dialog is open; null otherwise. */
  saveError: string | null;
  onSave: (notes: string) => void;
  onClose: () => void;
}

/**
 * Edits a backup's whole note, a PBS snapshot's or an archive's. The lists
 * carry only a note's first line, so the caller reads the note when the
 * dialog opens, and nothing is editable until it has: saving a first line
 * over a longer note would erase the rest.
 */
export function NotesDialog({
  title,
  description,
  notes,
  loadError,
  saving,
  saveError,
  onSave,
  onClose,
}: NotesDialogProps) {
  const { t } = useTranslation("backup");
  // Null until the operator types: the field then shows the loaded note.
  const [draft, setDraft] = useState<string | null>(null);
  const fieldId = useId();
  const loaded = notes !== undefined;
  const value = draft ?? notes ?? "";

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        {loadError !== null ? (
          <p role="alert" className="text-sm text-destructive">
            {loadError}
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
        {saveError !== null && (
          <p className="text-sm text-destructive">{saveError}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={() => {
              if (loaded) onSave(value);
            }}
            disabled={!loaded || saving}
          >
            {saving ? t("snapshotNotesDialog.saving") : t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
