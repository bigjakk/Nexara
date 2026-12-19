import { useId, useRef, useState, type ReactNode } from "react";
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
  /** More of the dialog's own body, under the description. */
  children?: ReactNode;
  /** False: only the body and Cancel show, for a step before the confirmation. */
  confirmable?: boolean;
  /** The confirmation is out: it cannot be sent again. */
  busy?: boolean;
  /** Confirming leaves the dialog open: the caller closes it (a refusal stays in it). */
  keepOpen?: boolean;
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
  children,
  confirmable = true,
  busy = false,
  keepOpen = false,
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
        {children}
        {confirmable && (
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
        )}
        <AlertDialogFooter>
          <AlertDialogCancel>{cancelLabel}</AlertDialogCancel>
          {confirmable && (
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              disabled={typed !== expected || busy}
              onClick={(e) => {
                if (keepOpen) e.preventDefault();
                if (name !== null) onConfirm(name);
              }}
            >
              {confirmLabel}
            </AlertDialogAction>
          )}
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
