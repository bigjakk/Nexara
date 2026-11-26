import { CircleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";

/**
 * A failure banner rendered in the section body rather than inside a dialog.
 *
 * These mutations opt out of the global error toast, so wherever their errors
 * are shown has to be visible at the moment they happen. An earlier version
 * wrote delete failures into the create-user dialog's error slot, which meant a
 * failed delete showed nothing at all — and then surfaced, misattributed, the
 * next time the operator opened the create form.
 */
export function ErrorBanner({
  message,
  onDismiss,
}: {
  message: string;
  onDismiss: () => void;
}) {
  const { t } = useTranslation("access");
  return (
    <div className="mb-3 flex items-start justify-between gap-2 rounded-[8px] bg-destructive/[0.08] px-3.5 py-2.5">
      <div className="flex min-w-0 items-start gap-2.5">
        <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
        <p className="min-w-0 text-sm [overflow-wrap:anywhere]">{message}</p>
      </div>
      <Button
        variant="ghost"
        size="sm"
        className="h-7 shrink-0"
        onClick={onDismiss}
      >
        {t("users.dismiss")}
      </Button>
    </div>
  );
}
