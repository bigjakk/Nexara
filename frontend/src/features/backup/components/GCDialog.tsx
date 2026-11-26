import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Trans, useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Trash2 } from "lucide-react";
import { useTriggerGC } from "../api/backup-queries";
import { PBSTaskDialog } from "./PBSTaskDialog";

interface GCDialogProps {
  pbsId: string;
  store: string;
}

/**
 * Run GC, confirmed, and then the task it started, as PBS's own Run now opens
 * its task viewer (www/config/GCView.js).
 */
export function GCDialog({ pbsId, store }: GCDialogProps) {
  const { t } = useTranslation("backup");
  const [open, setOpen] = useState(false);
  const [upid, setUpid] = useState<string | null>(null);
  const gcMutation = useTriggerGC();
  const queryClient = useQueryClient();

  const handleConfirm = () => {
    gcMutation.mutate(
      { pbsId, store },
      {
        onSuccess: (started) => {
          setOpen(false);
          setUpid(started.upid);
          // The GC status names the run now, so "GC log" and "Running now"
          // need not wait for its next poll.
          void queryClient.invalidateQueries({
            queryKey: ["pbs-servers", pbsId, "datastores", store, "gc"],
          });
        },
      },
    );
  };

  return (
    <>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
          <Button variant="outline" size="sm" className="gap-1.5">
            <Trash2 className="h-3.5 w-3.5" />
            {t("runGC")}
          </Button>
        </DialogTrigger>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("gcDialog.title")}</DialogTitle>
            <DialogDescription>
              <Trans
                t={t}
                i18nKey="gcDialog.description"
                values={{ store }}
                components={{ strong: <strong /> }}
              />
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false);
              }}
            >
              {t("common:cancel")}
            </Button>
            <Button onClick={handleConfirm} disabled={gcMutation.isPending}>
              {gcMutation.isPending ? t("starting") : t("runGC")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <PBSTaskDialog
        pbsId={pbsId}
        upid={upid}
        title={t("gcDialog.taskTitle", { store })}
        canStop
        onClose={() => {
          setUpid(null);
        }}
      />
    </>
  );
}
