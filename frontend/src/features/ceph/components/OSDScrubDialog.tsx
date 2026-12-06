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
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCephOSDScrub } from "../api/ceph-queries";

interface OSDScrubDialogProps {
  clusterId: string;
  osdId: number;
  name: string;
  deep: boolean;
  onClose: () => void;
}

/** Proxmox's confirmation: a deep scrub carries its performance caution. */
export function OSDScrubDialog({
  clusterId,
  osdId,
  name,
  deep,
  onClose,
}: OSDScrubDialogProps) {
  const { t } = useTranslation("ceph");
  const scrub = useCephOSDScrub();
  const settle = useSaveOutcome();
  const title = t(deep ? "scrub.deepTitle" : "scrub.title", { name });

  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next && !scrub.isPending) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {deep && (
            <DialogDescription>{t("scrub.deepWarning")}</DialogDescription>
          )}
        </DialogHeader>
        {scrub.isError && (
          <p className="text-sm text-destructive">{scrub.error.message}</p>
        )}
        <DialogFooter>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={scrub.isPending}
          >
            {t("scrub.cancel")}
          </Button>
          <Button
            disabled={scrub.isPending}
            onClick={() => {
              settle(scrub.mutateAsync({ clusterId, osdId, deep }), {
                action: title,
                onSuccess: onClose,
                onError: () => undefined,
              });
            }}
          >
            {scrub.isPending
              ? t("scrub.working")
              : t(deep ? "scrub.deepConfirm" : "scrub.confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
