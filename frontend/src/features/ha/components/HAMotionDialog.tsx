import { useState } from "react";
import { toast } from "sonner";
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useMoveHAResource,
  type HAMotionAnswer,
} from "@/features/ha/api/ha-queries";
import type { NodeResponse } from "@/types/api";

export interface HAMotionTarget {
  mode: "migrate" | "relocate";
  sid: string;
  /** The node the HA status puts the resource on; not offered as a target. */
  currentNode: string | undefined;
  /** The resource is requested stopped, which a migrate does not move. */
  stopped: boolean;
}

interface HAMotionDialogProps {
  clusterId: string;
  /** The dialog is open while this is set. */
  target: HAMotionTarget | null;
  nodes: NodeResponse[];
  onClose: () => void;
}

/**
 * Migrate or Relocate on an HA resource. Proxmox only queues the request, so
 * the result says what was ASKED (what goes along, what may block it), never
 * that the guest moved. Not in Proxmox's own GUI.
 */
export function HAMotionDialog({
  clusterId,
  target,
  nodes,
  onClose,
}: HAMotionDialogProps) {
  return (
    <Dialog
      open={target !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-md">
        {/* Keyed, so a second resource starts with a fresh pick and result. */}
        {target && (
          <MotionBody
            key={`${target.mode}:${target.sid}`}
            clusterId={clusterId}
            target={target}
            nodes={nodes}
            onClose={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function MotionBody({
  clusterId,
  target,
  nodes,
  onClose,
}: {
  clusterId: string;
  target: HAMotionTarget;
  nodes: NodeResponse[];
  onClose: () => void;
}) {
  const { t } = useTranslation("ha");
  const move = useMoveHAResource(clusterId);
  const settle = useSaveOutcome();
  const [node, setNode] = useState("");
  const [answer, setAnswer] = useState<HAMotionAnswer | null>(null);
  const [error, setError] = useState<string | null>(null);
  const { mode, sid } = target;
  const candidates = nodes.filter(
    (n) => n.status === "online" && n.name !== target.currentNode,
  );

  const submit = () => {
    setError(null);
    // A failure or answer after the dialog was closed is toasted, not lost.
    settle(move.mutateAsync({ sid, mode, node }), {
      action: t("haMotionDialog.action", { sid }),
      onSuccess: setAnswer,
      onLateSuccess: (result) => {
        const key =
          result.status === "blocked"
            ? "haMotionDialog.lateBlocked"
            : "haMotionDialog.lateRequested";
        toast.info(t(key, { sid, node: result.requested_node }));
      },
      onError: (err) => {
        setError(describeError(err) || "Operation failed");
      },
    });
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {t(
            mode === "migrate"
              ? "haMotionDialog.migrateTitle"
              : "haMotionDialog.relocateTitle",
            { sid },
          )}
        </DialogTitle>
        <DialogDescription>
          {t(
            mode === "relocate"
              ? "haMotionDialog.relocateIntro"
              : sid.startsWith("ct:")
                ? "haMotionDialog.migrateIntroCT"
                : "haMotionDialog.migrateIntro",
            { sid },
          )}
        </DialogDescription>
      </DialogHeader>

      {answer ? (
        <div className="space-y-3 text-sm">
          <p>
            {answer.status === "blocked"
              ? t("haMotionDialog.blocked", {
                  sid,
                  node: answer.requested_node,
                })
              : t("haMotionDialog.queued", { sid })}
          </p>
          {answer.status !== "blocked" &&
            answer.comigrated_resources.length > 0 && (
              <div>
                <p className="font-medium">{t("haMotionDialog.alongTitle")}</p>
                <p className="font-mono text-xs">
                  {answer.comigrated_resources.join(", ")}
                </p>
              </div>
            )}
          {answer.blocking_resources.length > 0 && (
            <div>
              <p className="font-medium">{t("haMotionDialog.blockingTitle")}</p>
              <ul className="list-disc pl-5 text-xs">
                {answer.blocking_resources.map((b) => (
                  <li key={b.sid}>
                    <span className="font-mono">{b.sid}</span>
                    {": "}
                    {b.cause === "node-affinity"
                      ? t("haMotionDialog.causeNodeAffinity")
                      : b.cause === "resource-affinity"
                        ? t("haMotionDialog.causeResourceAffinity")
                        : b.cause}
                  </li>
                ))}
              </ul>
            </div>
          )}
          <DialogFooter>
            <Button onClick={onClose}>{t("haMotionDialog.close")}</Button>
          </DialogFooter>
        </div>
      ) : (
        <div className="space-y-3">
          {mode === "migrate" && target.stopped && (
            <p className="text-sm text-amber-600">
              {t("haMotionDialog.stoppedNote")}
            </p>
          )}
          {candidates.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {t("haMotionDialog.noTarget")}
            </p>
          ) : (
            <div className="space-y-1.5">
              <label className="text-sm font-medium" htmlFor="ha-motion-node">
                {t("haMotionDialog.target")}
              </label>
              <Select value={node} onValueChange={setNode}>
                <SelectTrigger id="ha-motion-node">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {candidates.map((n) => (
                    <SelectItem key={n.id} value={n.name}>
                      {n.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}
          {error && <p className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button disabled={node === "" || move.isPending} onClick={submit}>
              {t(
                mode === "migrate"
                  ? "haMotionDialog.migrate"
                  : "haMotionDialog.relocate",
              )}
            </Button>
          </DialogFooter>
        </div>
      )}
    </>
  );
}
