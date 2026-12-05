import { useRef, useState } from "react";
import { AlertTriangle, Check, Copy, Download } from "lucide-react";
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
import { copyText } from "@/lib/clipboard";

/** A key as it is shown: PBS's key file as text, held by the caller's state alone. */
export interface ShownKey {
  id: string;
  key: string;
}

/**
 * PBS's "Save your Encryption Key" window (www/window/EncryptionKeysEdit.js):
 * the key once, with Copy and Download. Escape and a click outside do nothing,
 * so it is dismissed on purpose; there is no Print (the paper key is PBS's).
 */
export function ShowEncryptionKeyDialog({
  shown,
  onClose,
}: {
  shown: ShownKey;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-encryption-keys");
  const field = useRef<HTMLTextAreaElement>(null);
  const copyButton = useRef<HTMLButtonElement>(null);
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);

  const download = () => {
    const url = URL.createObjectURL(
      new Blob([shown.key], { type: "application/octet-stream" }),
    );
    const link = document.createElement("a");
    link.href = url;
    link.download = `${shown.id}.enc`;
    link.click();
    URL.revokeObjectURL(url);
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        className="max-w-xl"
        hideClose
        // Not on the key: a screen reader would read it aloud.
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          copyButton.current?.focus();
        }}
        onEscapeKeyDown={(e) => {
          e.preventDefault();
        }}
        onPointerDownOutside={(e) => {
          e.preventDefault();
        }}
        onInteractOutside={(e) => {
          e.preventDefault();
        }}
      >
        <DialogHeader>
          <DialogTitle>{t("show.title")}</DialogTitle>
          <DialogDescription>
            {t("show.description", { id: shown.id })}
          </DialogDescription>
        </DialogHeader>
        <div className="flex items-start gap-2.5 rounded-[8px] bg-amber-500/10 px-3.5 py-3">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-700 dark:text-amber-400" />
          <p className="min-w-0 text-sm">{t("show.warning")}</p>
        </div>
        <textarea
          ref={field}
          readOnly
          rows={4}
          value={shown.key}
          data-testid="encryption-key"
          aria-label={t("show.title")}
          className="panel w-full rounded-[8px] px-3 py-2 font-mono text-[12.5px] break-all"
          onFocus={(e) => {
            e.currentTarget.select();
          }}
        />
        {copyFailed && (
          <p className="text-sm text-destructive">{t("show.copyFailed")}</p>
        )}
        <DialogFooter className="gap-2 sm:justify-between">
          <div className="flex gap-2">
            <Button
              ref={copyButton}
              variant="outline"
              className="gap-1.5"
              onClick={() => {
                setCopyFailed(false);
                void copyText(shown.key, field.current ?? undefined).then(
                  (ok) => {
                    setCopied(ok);
                    setCopyFailed(!ok);
                  },
                );
              }}
            >
              {copied ? (
                <Check className="h-4 w-4 text-emerald-600" />
              ) : (
                <Copy className="h-4 w-4" />
              )}
              {t("show.copy")}
            </Button>
            <Button variant="outline" className="gap-1.5" onClick={download}>
              <Download className="h-4 w-4" />
              {t("show.download")}
            </Button>
          </div>
          <Button onClick={onClose}>{t("common:close")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
