import { useState } from "react";
import { AlertTriangle } from "lucide-react";
import { Trans, useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { CopyableName } from "@/components/CopyableName";

import { holdFocusInDialog } from "./holdFocusInDialog";

interface SelfCredentialConfirmProps {
  /**
   * The action being confirmed, and what it can do — "Revoking this token can
   * cut off Nexara's access". This dialog is raised for several different
   * actions, and the title is how the operator tells them apart before reading
   * on.
   */
  title: string;
  /** The server's explanation of what is about to break. */
  message: string;
  /** The identifier the operator must type to confirm. */
  confirmValue: string;
  /** Verb for the confirm button, e.g. "Revoke Token". */
  actionLabel: string;
  /** The confirmed request is in flight; see the note on dismissing below. */
  pending: boolean;
  /**
   * What can follow, where the default's wording (a cluster, Proxmox) does not
   * fit: a PBS server's override says its own.
   */
  warning?: string;
  onCancel: () => void;
  onConfirm: () => void;
}

/**
 * Confirms an action that can destroy the credential Nexara uses to reach the
 * cluster, or take away permissions it relies on.
 *
 * The server refuses these by default and returns 409 with an explanation;
 * this is the deliberate override. It is type-the-name rather than a plain
 * confirm because the consequence is not recoverable from inside Nexara — once
 * the token is gone, the cluster goes unreachable until someone reconfigures
 * it with fresh credentials, which cannot be done through the very screen that
 * just broke.
 *
 * It stays an override rather than a hard block: rotating credentials by hand
 * is legitimate, and refusing outright would push the operator to do it in the
 * Proxmox UI where Nexara cannot warn them at all.
 *
 * The hold starts when the pending state reaches the render, a macrotask after
 * the click. From then until the request settles the dialog cannot be
 * dismissed: Cancel is disabled, and Escape, an outside click and the close
 * button are ignored. Closing would not recall the request, so "Cancel" would
 * leave the credential to go anyway, with the operator believing they had
 * stopped it. Focus is moved to the dialog as the request goes out, because the
 * button that had it is disabled by then (see holdFocusInDialog).
 */
export function SelfCredentialConfirm({
  title,
  message,
  confirmValue,
  actionLabel,
  pending,
  warning,
  onCancel,
  onConfirm,
}: SelfCredentialConfirmProps) {
  const { t } = useTranslation("access");
  const [typed, setTyped] = useState("");

  return (
    <Dialog
      open
      // Escape, an outside click and the close button all end here, so this
      // one check holds them. The footer's Cancel calls onCancel itself, and is
      // held by being disabled.
      onOpenChange={(open) => {
        if (!open && !pending) onCancel();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{message}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4 py-2">
          <div className="flex items-start gap-2.5 rounded-[8px] bg-amber-500/10 px-3.5 py-3">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-700 dark:text-amber-400" />
            <p className="min-w-0 text-sm">
              {warning ?? t("selfCredential.warning")}
            </p>
          </div>

          <div>
            <p className="mb-2 text-sm">
              <Trans
                t={t}
                i18nKey="selfCredential.typeToConfirm"
                components={{ name: <CopyableName name={confirmValue} /> }}
              />
            </p>
            <Input
              value={typed}
              onChange={(e) => {
                setTyped(e.target.value);
              }}
              placeholder={confirmValue}
              aria-label={t("selfCredential.confirmationText")}
            />
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onCancel}>
            {t("common:cancel")}
          </Button>
          <Button
            variant="destructive"
            disabled={typed !== confirmValue || pending}
            onClick={(e) => {
              onConfirm();
              holdFocusInDialog(e);
            }}
          >
            {pending ? t("selfCredential.working") : actionLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
