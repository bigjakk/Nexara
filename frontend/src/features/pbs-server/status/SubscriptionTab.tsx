import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Panel, DefGrid } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DateTime } from "@/components/DateTime";
import { DetailField } from "@/components/DetailField";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { PBSReportButton } from "./PBSReportButton";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { usePBSSubscription, usePBSSubscriptionChange } from "./status-queries";

/** Subscription: PBS's panel — status, type, last check and due date — with Upload Key, Check and Remove. */
export function SubscriptionTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const can = usePBSServerCan(pbsId);
  const { data, isLoading, error } = usePBSSubscription(pbsId);
  const change = usePBSSubscriptionChange(pbsId);
  const settle = useSaveOutcome(pbsId);
  const [keyOpen, setKeyOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const canManage = can.server("manage", "pbs");

  const check = () => {
    setFailure(null);
    settle(change.mutateAsync({ action: "check" }), {
      action: t("status.subscription.checking"),
      onError: (err) => {
        setFailure(describeError(err));
      },
    });
  };

  return (
    <div className="space-y-4">
      <PBSPrivilegeNotice error={error} />
      <Panel
        title={t("status.subscription.title")}
        actions={
          canManage && (
            <>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setKeyOpen(true);
                }}
              >
                {t("status.subscription.upload")}
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={change.isPending}
                onClick={check}
              >
                {t("status.subscription.check")}
              </Button>
              <PBSReportButton pbsId={pbsId} />
              <Button
                variant="outline"
                size="sm"
                className="text-destructive"
                onClick={() => {
                  setRemoveOpen(true);
                }}
              >
                {t("status.subscription.remove")}
              </Button>
            </>
          )
        }
      >
        {isLoading && <Skeleton className="h-24 w-full" />}
        {data !== undefined && (
          <DefGrid>
            <DetailField label={t("status.subscription.status")}>
              {data.status.charAt(0).toUpperCase() + data.status.slice(1)}
              {data.message !== undefined &&
                data.message !== "" &&
                `: ${data.message}`}
            </DetailField>
            <DetailField label={t("status.subscription.type")}>
              {data.productname ?? "-"}
            </DetailField>
            <DetailField label={t("status.subscription.lastChecked")}>
              {data.checktime ? (
                <DateTime value={data.checktime * 1000} />
              ) : (
                "-"
              )}
            </DetailField>
            <DetailField label={t("status.subscription.nextDue")}>
              {data.nextduedate ?? "-"}
            </DetailField>
            <DetailField label={t("status.subscription.signed")}>
              {data.signed
                ? t("status.subscription.yes")
                : t("status.subscription.no")}
            </DetailField>
          </DefGrid>
        )}
        {failure !== null && (
          <p className="px-[18px] pb-3 text-sm text-destructive">{failure}</p>
        )}
      </Panel>
      {keyOpen && (
        <UploadKeyDialog
          pbsId={pbsId}
          onClose={() => {
            setKeyOpen(false);
          }}
        />
      )}
      <AlertDialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("status.subscription.removeTitle")}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("status.subscription.removeBody")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("status.power.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              onClick={() => {
                setFailure(null);
                settle(change.mutateAsync({ action: "remove" }), {
                  action: t("status.subscription.removing"),
                  onError: (err) => {
                    setFailure(describeError(err));
                  },
                });
              }}
            >
              {t("status.subscription.remove")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

/** The key's field is a password one and is gone with the dialog: the key is write-only. */
function UploadKeyDialog({
  pbsId,
  onClose,
}: {
  pbsId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-server");
  const change = usePBSSubscriptionChange(pbsId);
  const settle = useSaveOutcome(true);
  const [key, setKey] = useState("");
  const [error, setError] = useState<string | null>(null);

  const submit = () => {
    setError(null);
    settle(change.mutateAsync({ action: "set", key: key.trim() }), {
      action: t("status.subscription.uploading"),
      onSuccess: onClose,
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
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("status.subscription.upload")}</DialogTitle>
          <DialogDescription>
            {t("status.subscription.uploadBody")}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Label htmlFor="pbs-subscription-key">
            {t("status.subscription.key")}
          </Label>
          <Input
            id="pbs-subscription-key"
            type="password"
            autoComplete="off"
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
            }}
          />
          {error !== null && (
            <p className="text-sm text-destructive">{error}</p>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("status.power.cancel")}
          </Button>
          <Button
            disabled={key.trim() === "" || change.isPending}
            onClick={submit}
          >
            {t("status.subscription.upload")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
