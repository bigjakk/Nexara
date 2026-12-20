import { useEffect, useRef, useState } from "react";
import { AlertTriangle, Check, Copy, Download } from "lucide-react";
import { Trans, useTranslation } from "react-i18next";

import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { copyText } from "@/lib/clipboard";
import { pbsKeyFileFingerprint, pbsKeyFileName } from "../lib/pbs-encryption";

interface PBSKeySaveDialogProps {
  /** The Proxmox storage id the key belongs to. */
  storage: string;
  /**
   * The Nexara cluster the storage is on — a storage id is unique only within
   * one cluster. `name` is null when the cluster's name was not to hand.
   */
  cluster: { id: string; name: string | null };
  /**
   * The key file Proxmox generated, exactly as the response carried it — or
   * "" when the request asked for one and the response did not carry it.
   */
  keyText: string;
  /**
   * Set when another key was generated for the same storage after this one:
   * Proxmox then uses only the last. `fingerprint` is that last key's short
   * fingerprint, or null when its key file did not say.
   */
  replacedBy?: { fingerprint: string | null } | undefined;
  /** Called once the operator has confirmed the key is saved. */
  onDone: () => void;
}

/**
 * Shows a PBS client encryption key that Proxmox has just generated, once.
 *
 * Nexara keeps no copy and Proxmox keeps one only on the cluster, at
 * /etc/pve/priv/storage/<storage>.enc, so this is the operator's one chance to
 * take the copy that restores the storage's backups if the cluster is lost.
 * Like the Proxmox GUI's "Important: Save your Encryption Key" window
 * (PBSKeyShow in pve-manager www/manager6/storage/PBSEdit.js) it cannot be
 * dismissed by accident: it is an AlertDialog, which ignores a click outside
 * it and has no close button, Escape is swallowed, and Done stays disabled
 * until "I have saved this key" is ticked.
 *
 * Each key names the storage and cluster it is for, and the short fingerprint
 * Proxmox shows for it, the one the storage's Edit dialog shows for its
 * current key, so two keys generated for one storage can be told apart — and
 * a key that another replaced says so.
 *
 * This keeps nothing itself: the key lives in usePBSKeyStore until Done. It is
 * never written to storage, put in a URL or sent anywhere.
 */
export function PBSKeySaveDialog({
  storage,
  cluster,
  keyText,
  replacedBy,
  onDone,
}: PBSKeySaveDialogProps) {
  const { t } = useTranslation("storage");
  const [saved, setSaved] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const keyField = useRef<HTMLTextAreaElement>(null);
  const copyButton = useRef<HTMLButtonElement>(null);
  const savedBox = useRef<HTMLButtonElement>(null);
  const delivered = keyText !== "";
  const fingerprint = pbsKeyFileFingerprint(keyText);
  const storageOnCluster =
    cluster.name !== null ? (
      <Trans
        t={t}
        i18nKey="pbsKeySaveDialog.storageOnClusterNamed"
        values={{ storage, name: cluster.name }}
        components={{
          mono: <span className="font-mono" />,
          name: <span className="font-medium" />,
        }}
      />
    ) : (
      <Trans
        t={t}
        i18nKey="pbsKeySaveDialog.storageOnClusterById"
        values={{ storage, id: cluster.id }}
        components={{ mono: <span className="font-mono" /> }}
      />
    );

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => {
      setCopied(false);
    }, 2000);
    return () => {
      clearTimeout(timer);
    };
  }, [copied]);

  function handleCopy() {
    setCopyFailed(false);
    // From the key field itself when the clipboard API is out of reach: this
    // dialog traps focus, which a temporary field outside it would lose.
    void copyText(keyText, keyField.current ?? undefined).then((ok) => {
      if (ok) setCopied(true);
      else setCopyFailed(true);
    });
  }

  function handleDownload() {
    const link = document.createElement("a");
    link.href = URL.createObjectURL(
      new Blob([keyText], { type: "application/json" }),
    );
    link.download = pbsKeyFileName(storage);
    link.click();
    URL.revokeObjectURL(link.href);
  }

  return (
    <AlertDialog
      open
      onOpenChange={(open) => {
        // Reached only by Escape once the box is ticked: an AlertDialog never
        // closes on an outside click, and Escape is swallowed until then.
        if (!open) onDone();
      }}
    >
      <AlertDialogContent
        onEscapeKeyDown={(e) => {
          if (!saved) e.preventDefault();
        }}
        onOpenAutoFocus={(e) => {
          // AlertDialogContent would focus its Cancel button, and this dialog
          // has none, so nothing would take focus — while the form closing
          // behind it hands focus back to its own trigger, under the overlay.
          // Focus Copy, or the checkbox when the key did not arrive: not the
          // key itself, which a screen reader would then read out in full.
          // Without scrolling, so the warning above stays in view.
          e.preventDefault();
          (copyButton.current ?? savedBox.current)?.focus({
            preventScroll: true,
          });
        }}
      >
        <AlertDialogHeader>
          <AlertDialogTitle>
            {t("pbsKeySaveDialog.saveTheEncryptionKey")}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {delivered ? (
              <Trans
                t={t}
                i18nKey="pbsKeySaveDialog.proxmoxGeneratedANewClient"
                components={{ where: storageOnCluster }}
              />
            ) : (
              <Trans
                t={t}
                i18nKey="pbsKeySaveDialog.proxmoxGeneratedANewClientNotSent"
                components={{ where: storageOnCluster }}
              />
            )}
          </AlertDialogDescription>
          {fingerprint && (
            <p className="text-sm">
              {t("pbsKeySaveDialog.fingerprint")}{" "}
              <code
                className="font-mono text-xs"
                title={fingerprint.fingerprint}
              >
                {fingerprint.shortFingerprint}
              </code>
            </p>
          )}
        </AlertDialogHeader>

        {replacedBy && (
          <div className="space-y-1 rounded-md bg-destructive/10 p-3 text-sm">
            <p>
              {replacedBy.fingerprint ? (
                <Trans
                  t={t}
                  i18nKey="pbsKeySaveDialog.notTheCurrentKeyAnotherFingerprint"
                  values={{ fingerprint: replacedBy.fingerprint }}
                  components={{
                    strong: <strong />,
                    where: storageOnCluster,
                    code: <code className="font-mono text-xs" />,
                  }}
                />
              ) : (
                <Trans
                  t={t}
                  i18nKey="pbsKeySaveDialog.notTheCurrentKeyAnother"
                  components={{
                    strong: <strong />,
                    where: storageOnCluster,
                  }}
                />
              )}
            </p>
            <p>
              <Trans
                t={t}
                i18nKey="pbsKeySaveDialog.saveThisOneTooIf"
                values={{ storage }}
                components={{
                  code: <code className="font-mono text-xs break-all" />,
                }}
              />
            </p>
          </div>
        )}

        <div className="flex items-start gap-2 rounded-md bg-amber-500/10 p-3">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
          <p className="text-sm text-amber-800 dark:text-amber-200">
            {replacedBy
              ? t("pbsKeySaveDialog.nexaraDoesNotKeepACopy")
              : t("pbsKeySaveDialog.nexaraDoesNotKeepACopyAndProxmox")}{" "}
            {t("pbsKeySaveDialog.backupsEncryptedWithItCannot")}
          </p>
        </div>

        {delivered ? (
          <div className="space-y-2">
            <Textarea
              ref={keyField}
              aria-label={t("pbsKeySaveDialog.encryptionKey")}
              readOnly
              value={keyText}
              rows={6}
              spellCheck={false}
              className="font-mono text-xs break-all"
              onFocus={(e) => {
                e.currentTarget.select();
              }}
            />
            <div className="flex gap-2">
              <Button
                ref={copyButton}
                type="button"
                variant="outline"
                onClick={handleCopy}
              >
                {copied ? (
                  <Check className="mr-1 h-4 w-4 text-emerald-600" />
                ) : (
                  <Copy className="mr-1 h-4 w-4" />
                )}
                {t("pbsKeySaveDialog.copy")}
              </Button>
              <Button type="button" variant="outline" onClick={handleDownload}>
                <Download className="mr-1 h-4 w-4" />
                {t("pbsKeySaveDialog.download")}
              </Button>
            </div>
            {copyFailed && (
              <p className="text-sm text-destructive">
                {t("pbsKeySaveDialog.copyFailedSelectTheKey")}
              </p>
            )}
          </div>
        ) : (
          <p className="text-sm">
            {t("pbsKeySaveDialog.copyItFromAnyNode")}{" "}
            <code className="font-mono text-xs break-all">
              /etc/pve/priv/storage/{storage}.enc
            </code>
          </p>
        )}

        <div className="flex items-center gap-2">
          <Checkbox
            ref={savedBox}
            id="pbs-key-saved"
            checked={saved}
            onCheckedChange={(checked) => {
              setSaved(checked === true);
            }}
          />
          <Label htmlFor="pbs-key-saved" className="text-sm font-normal">
            {t("pbsKeySaveDialog.iHaveSavedThisKey")}
          </Label>
        </div>

        <AlertDialogFooter>
          <Button disabled={!saved} onClick={onDone}>
            {t("pbsKeySaveDialog.done")}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
