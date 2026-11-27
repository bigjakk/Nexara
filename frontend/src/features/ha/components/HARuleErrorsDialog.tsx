import { useRef } from "react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { HARuleEntry } from "@/features/ha/api/ha-queries";
import { useTranslation } from "react-i18next";

/**
 * Why Proxmox's HA stack drops a rule, as Proxmox's ha/RuleErrorsModal.js lists
 * it: one "option: message" line per error. Open while `rule` is set.
 */
export function HARuleErrorsDialog({
  rule,
  onClose,
}: {
  rule: HARuleEntry | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("ha");
  // The last rule shown, so the text holds while the dialog closes.
  const shown = useRef<HARuleEntry | null>(null);
  if (rule !== null) shown.current = rule;
  const lines = Object.entries(shown.current?.errors ?? {}).flatMap(
    ([opt, messages]) => messages.map((message) => `${opt}: ${message}`),
  );
  return (
    <Dialog
      open={rule !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("haRuleErrorsDialog.title")}</DialogTitle>
          <DialogDescription>
            {lines.length > 0
              ? t("haRuleErrorsDialog.intro")
              : t("haRuleErrorsDialog.none")}
          </DialogDescription>
        </DialogHeader>
        {lines.length > 0 && (
          <ul className="list-disc space-y-1 pl-5 text-sm">
            {lines.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  );
}
