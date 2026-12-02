import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";

/**
 * Edits one object's Markdown notes, as Proxmox's Notes editor does: a
 * monospace box and a length limit. Host-agnostic: the caller says what is
 * being edited, how long it may be and how to save it. Mounted for one open and
 * seeded once from `initial`; a save settles through useSaveOutcome, so a
 * failure shows here while the dialog is open and as a toast after it is gone.
 */
export function NotesEditDialog({
  title,
  initial,
  maxLength,
  help,
  action,
  onSave,
  onClose,
}: {
  title: string;
  initial: string;
  /** Characters the host accepts. */
  maxLength: number;
  help?: string;
  /** Names the object in the toast for a failure that lands after the dialog closed. */
  action: string;
  onSave: (text: string) => Promise<unknown>;
  onClose: () => void;
}) {
  const { t } = useTranslation("common");
  const settle = useSaveOutcome();
  const [text, setText] = useState(initial);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const fieldId = useId();
  const errorId = useId();
  const used = Array.from(text).length;
  const tooLong = used > maxLength;

  const save = () => {
    if (tooLong || pending) return;
    setPending(true);
    setError("");
    settle(onSave(text), {
      action,
      onSuccess: onClose,
      onError: (e) => {
        setPending(false);
        setError(describeError(e) || t("notesEdit.saveFailed"));
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {help !== undefined && <DialogDescription>{help}</DialogDescription>}
        </DialogHeader>
        <Textarea
          id={fieldId}
          aria-label={title}
          rows={16}
          className="font-mono"
          value={text}
          placeholder={t("notesEdit.placeholder")}
          spellCheck={false}
          disabled={pending}
          aria-invalid={tooLong ? true : undefined}
          aria-describedby={tooLong ? errorId : undefined}
          onChange={(e) => {
            setText(e.target.value);
          }}
        />
        {tooLong && (
          <p id={errorId} className="text-xs text-destructive">
            {t("notesEdit.tooLong", { max: maxLength, used })}
          </p>
        )}
        {error !== "" && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={pending}>
            {t("cancel")}
          </Button>
          <Button onClick={save} disabled={tooLong || pending}>
            {pending ? t("saving") : t("save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
