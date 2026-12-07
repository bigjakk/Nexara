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
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Checkbox } from "@/components/ui/checkbox";
import { ApiClientError } from "@/lib/api-client";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useUploadPBSCertificate } from "./api/pbs-certificate-queries";

interface PBSUploadCertificateDialogProps {
  pbsId: string;
  serverName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The upload went through; attested is the fingerprint PBS named for what it serves now. */
  onUploaded: (attested: string) => void;
}

/** A PEM file's text into a field: PBS's From File button. */
export function FromFile({
  label,
  onText,
}: {
  label: string;
  onText: (text: string) => void;
}) {
  const id = useId();
  return (
    <>
      <input
        id={id}
        type="file"
        className="sr-only"
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = "";
          if (file !== undefined) void file.text().then(onText);
        }}
      />
      <Button size="sm" variant="outline" asChild>
        <label htmlFor={id} className="cursor-pointer">
          {label}
        </label>
      </Button>
    </>
  );
}

/**
 * PBS's Upload Custom Certificate (widget-toolkit window/Certificates.js): the
 * private key, which is optional because PBS keeps the one it has, and the
 * certificate chain. The key is never shown again, sent anywhere but PBS, or
 * logged. A key that does not belong to the chain is refused once, and sent
 * only when the operator confirms.
 */
export function PBSUploadCertificateDialog({
  pbsId,
  serverName,
  open,
  onOpenChange,
  onUploaded,
}: PBSUploadCertificateDialogProps) {
  const { t } = useTranslation("pbs-certificates");
  const upload = useUploadPBSCertificate(pbsId);
  const settle = useSaveOutcome(open);
  const [key, setKey] = useState("");
  const [chain, setChain] = useState("");
  const [force, setForce] = useState(false);
  const [mismatch, setMismatch] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const keyId = useId();
  const chainId = useId();

  const handleUpload = () => {
    settle(
      upload.mutateAsync({
        certificates: chain.trim(),
        ...(key.trim() !== "" ? { key: key.trim() } : {}),
        ...(force ? { force: true } : {}),
        ...(confirmed ? { confirm_key_mismatch: true } : {}),
      }),
      {
        action: t("upload.action", { name: serverName }),
        onSuccess: (result) => {
          setKey("");
          onOpenChange(false);
          onUploaded(result.attested_fingerprint);
        },
        onError: (error) => {
          setMismatch(
            error instanceof ApiClientError &&
              error.status === 409 &&
              key.trim() !== "",
          );
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) setKey("");
        onOpenChange(next);
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("upload.title")}</DialogTitle>
          <DialogDescription>{t("upload.warning")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <Label htmlFor={keyId}>{t("upload.privateKey")}</Label>
            <FromFile label={t("upload.fromFile")} onText={setKey} />
          </div>
          <Textarea
            id={keyId}
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
              setMismatch(false);
              setConfirmed(false);
            }}
            className="h-28 font-mono text-xs"
            placeholder="-----BEGIN PRIVATE KEY-----"
            autoComplete="off"
            spellCheck={false}
          />
          <p className="text-xs text-muted-foreground">{t("upload.keyHint")}</p>
        </div>
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <Label htmlFor={chainId}>{t("upload.chain")}</Label>
            <FromFile label={t("upload.fromFile")} onText={setChain} />
          </div>
          <Textarea
            id={chainId}
            value={chain}
            onChange={(e) => {
              setChain(e.target.value);
            }}
            className="h-36 font-mono text-xs"
            placeholder="-----BEGIN CERTIFICATE-----"
            spellCheck={false}
          />
        </div>
        <label className="flex items-center gap-2 text-sm">
          <Checkbox
            checked={force}
            onCheckedChange={(v) => {
              setForce(v === true);
            }}
          />
          {t("upload.force")}
        </label>
        {mismatch && (
          <label className="flex items-start gap-2 text-sm">
            <Checkbox
              className="mt-0.5"
              checked={confirmed}
              onCheckedChange={(v) => {
                setConfirmed(v === true);
              }}
            />
            {t("upload.confirmMismatch")}
          </label>
        )}
        {upload.error !== null && (
          <p className="text-sm text-destructive">{upload.error.message}</p>
        )}
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              onOpenChange(false);
            }}
          >
            {t("common:cancel")}
          </Button>
          <Button
            onClick={handleUpload}
            disabled={
              chain.trim() === "" ||
              upload.isPending ||
              (mismatch && !confirmed)
            }
          >
            {upload.isPending ? t("upload.uploading") : t("upload.upload")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
