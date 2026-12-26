import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useImportCAs } from "../api/trusted-ca-queries";
import { certificateFileToPEM } from "../lib/certificate-file";

/** Mounted only while it is open. */
export function ImportCADialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation("admin");
  const importCAs = useImportCAs();
  const settle = useSaveOutcome();
  const [pem, setPem] = useState("");
  const [error, setError] = useState<string | null>(null);
  const textId = useId();
  const fileId = useId();

  const submit = () => {
    setError(null);
    settle(importCAs.mutateAsync(pem), {
      action: t("trustedCAs.importing"),
      onSuccess: ({ items }) => {
        const [first] = items;
        if (first === undefined) toast.info(t("trustedCAs.alreadyTrusted"));
        else if (items.length === 1) {
          toast.success(t("trustedCAs.importedOne", { name: first.name }));
        } else {
          toast.success(t("trustedCAs.importedMany", { count: items.length }));
        }
        onClose();
      },
      onError: (err) => {
        setError(describeError(err));
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("trustedCAs.importTitle")}</DialogTitle>
          <DialogDescription>{t("trustedCAs.importAbout")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <Label htmlFor={textId}>{t("trustedCAs.certificates")}</Label>
            <input
              id={fileId}
              type="file"
              accept=".pem,.crt,.cer,.der,.ca-bundle"
              className="peer sr-only"
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = "";
                if (file === undefined) return;
                setError(null);
                void certificateFileToPEM(file).then(setPem);
              }}
            />
            <Button
              size="sm"
              variant="outline"
              asChild
              className="peer-focus-visible:ring-2 peer-focus-visible:ring-ring"
            >
              <label htmlFor={fileId} className="cursor-pointer">
                {t("trustedCAs.fromFile")}
              </label>
            </Button>
          </div>
          <Textarea
            id={textId}
            value={pem}
            onChange={(e) => {
              setPem(e.target.value);
            }}
            className="h-56 font-mono text-xs"
            placeholder="-----BEGIN CERTIFICATE-----"
            spellCheck={false}
          />
        </div>
        {error !== null && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={submit}
            disabled={pem.trim() === "" || importCAs.isPending}
          >
            {t("trustedCAs.import")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
