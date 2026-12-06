import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Panel, DefGrid } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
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
import { UploadKeyDialog } from "@/components/subscription/UploadKeyDialog";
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
        <PBSUploadKeyDialog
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

/** The PBS server's key upload: the shared dialog, with this tab's words and its own mutation. */
function PBSUploadKeyDialog({
  pbsId,
  onClose,
}: {
  pbsId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-server");
  const change = usePBSSubscriptionChange(pbsId);
  return (
    <UploadKeyDialog
      id="pbs-subscription-key"
      texts={{
        title: t("status.subscription.upload"),
        description: t("status.subscription.uploadBody"),
        fieldLabel: t("status.subscription.key"),
        submit: t("status.subscription.upload"),
        cancel: t("status.power.cancel"),
        action: t("status.subscription.uploading"),
      }}
      save={(key) => change.mutateAsync({ action: "set", key })}
      pending={change.isPending}
      onClose={onClose}
    />
  );
}
