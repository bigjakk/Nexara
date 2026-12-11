import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { useCephServiceAction } from "../api/ceph-queries";
import type { CephServiceAction, CephServiceKind } from "../types/ceph";
import { CEPH_SAFETY_REFUSALS, refusalText } from "../lib/ceph-safety";
import { CEPH_SERVICE_TYPE } from "../lib/ceph-service";

interface CephServiceActionDialogProps {
  clusterId: string;
  kind: CephServiceKind;
  /** The daemon's id (its Name in the list). */
  name: string;
  host: string;
  /** Null renders nothing. */
  action: CephServiceAction | null;
  onClose: () => void;
}

/**
 * Confirms one start, stop, restart or destroy of a monitor, manager or
 * metadata server. Stopping or restarting a monitor or metadata server, and
 * destroying a monitor, asks Ceph first
 * (on the server); a "not safe" or an unanswered question is shown here in
 * Ceph's words, and the same action can then be sent again with the override.
 */
export function CephServiceActionDialog(props: CephServiceActionDialogProps) {
  if (props.action === null) return null;
  return (
    <Content
      key={`${props.kind}:${props.name}:${props.action}`}
      {...props}
      action={props.action}
    />
  );
}

function Content({
  clusterId,
  kind,
  name,
  host,
  action,
  onClose,
}: CephServiceActionDialogProps & { action: CephServiceAction }) {
  const { t } = useTranslation("ceph");
  const mutation = useCephServiceAction();
  const settle = useSaveOutcome();
  // Ceph's verdict, kept with its slug: a 503 means it could not be asked.
  const [refusal, setRefusal] = useState<{
    text: string;
    unanswered: boolean;
  } | null>(null);
  const [understood, setUnderstood] = useState(false);

  const service = `${CEPH_SERVICE_TYPE[kind]}.${name}`;
  const verb = t(`services.${action}`);
  const title = t("services.title", { verb, service });
  const noun = CEPH_SERVICE_TYPE[kind].toUpperCase();
  // A monitor's destroy is asked too (Proxmox's GUI does); a manager's and a
  // metadata server's is not.
  const asksCeph =
    action === "stop" ||
    action === "restart" ||
    (action === "destroy" && kind === "monitors");

  function send(overrideCephSafety: boolean) {
    settle(
      mutation.mutateAsync({
        clusterId,
        kind,
        name,
        action,
        overrideCephSafety,
      }),
      {
        action: title,
        lateFailure: (err) =>
          err instanceof ApiClientError &&
          CEPH_SAFETY_REFUSALS.has(err.body.error)
            ? t("services.refused", { title, text: refusalText(err) })
            : undefined,
        onSuccess: onClose,
        onError: (err) => {
          // Kept once seen: the retry clears the mutation's error, and the
          // override must stay on offer while it is in flight.
          if (
            err instanceof ApiClientError &&
            CEPH_SAFETY_REFUSALS.has(err.body.error)
          ) {
            setRefusal({
              text: refusalText(err),
              unanswered: err.body.error === "ceph_safety_unavailable",
            });
          }
        },
      },
    );
  }

  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next && !mutation.isPending) onClose();
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {t(`services.${action}Desc`, { noun, host })}
            {asksCeph ? ` ${t("services.askedFirst")}` : ""}
          </DialogDescription>
        </DialogHeader>

        {refusal !== null && (
          <div className="space-y-3 text-sm">
            <p className="rounded-[8px] bg-destructive/10 px-3.5 py-3">
              <span className="font-medium text-destructive">
                {refusal.unanswered
                  ? t("services.unanswered")
                  : t("services.notSafe")}
              </span>
              <span className="mt-1 block text-muted-foreground">
                {refusal.text}
              </span>
            </p>
            <label className="flex items-start gap-2">
              <Checkbox
                checked={understood}
                onCheckedChange={(next) => {
                  setUnderstood(next === true);
                }}
                disabled={mutation.isPending}
                className="mt-0.5"
              />
              <span>
                {t("services.understood", { verb: verb.toLowerCase() })}
              </span>
            </label>
          </div>
        )}
        {mutation.isError &&
          !(
            mutation.error instanceof ApiClientError &&
            CEPH_SAFETY_REFUSALS.has(mutation.error.body.error)
          ) && (
            <p className="text-sm text-destructive">{mutation.error.message}</p>
          )}

        <DialogFooter>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={mutation.isPending}
          >
            {t("services.cancel")}
          </Button>
          {refusal === null ? (
            <Button
              variant={action === "start" ? "default" : "destructive"}
              onClick={() => {
                send(false);
              }}
              disabled={mutation.isPending}
            >
              {mutation.isPending ? t("services.working") : verb}
            </Button>
          ) : (
            <Button
              variant="destructive"
              onClick={() => {
                send(true);
              }}
              disabled={mutation.isPending || !understood}
            >
              {mutation.isPending
                ? t("services.working")
                : t("services.anyway", { verb })}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
