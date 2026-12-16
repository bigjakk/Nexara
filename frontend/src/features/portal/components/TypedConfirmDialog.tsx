import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

interface TypedConfirmDialogProps {
  /** The name to type, exactly; the dialog is open while it is non-null. */
  name: string | null;
  title: string;
  description: string;
  confirmLabel: string;
  cancelLabel: string;
  onClose: () => void;
  onConfirm: (name: string) => void;
}

/** A confirmation held shut until the name is typed (the portal's own words). */
export function TypedConfirmDialog({
  name,
  title,
  description,
  confirmLabel,
  cancelLabel,
  onClose,
  onConfirm,
}: TypedConfirmDialogProps) {
  const { t } = useTranslation("portal");
  const id = useId();
  const [typed, setTyped] = useState("");
  const shown = useRef("");
  if (name !== null) shown.current = name;
  const expected = shown.current;

  return (
    <AlertDialog
      open={name !== null}
      onOpenChange={(open) => {
        if (!open) {
          setTyped("");
          onClose();
        }
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <div className="space-y-2">
          <Label htmlFor={id} className="block font-normal leading-snug">
            {t("snapshots.typeToConfirm", { name: expected })}
          </Label>
          <Input
            id={id}
            value={typed}
            onChange={(e) => {
              setTyped(e.target.value);
            }}
            autoComplete="off"
            spellCheck={false}
          />
        </div>
        <AlertDialogFooter>
          <AlertDialogCancel>{cancelLabel}</AlertDialogCancel>
          <AlertDialogAction
            className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            disabled={typed !== expected}
            onClick={() => {
              if (name !== null) onConfirm(name);
            }}
          >
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
