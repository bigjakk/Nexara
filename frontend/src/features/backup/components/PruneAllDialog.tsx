import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Scissors } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { CheckField, Field } from "@/components/page/Field";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { checkInteger } from "@/lib/field-checks";
import {
  usePruneAll,
  type PruneAllRequest,
} from "../api/pbs-namespace-queries";
import { NO_KEEPS } from "../lib/pbs-content";
import { maxDepthLimit, nsLabel } from "../lib/pbs-namespace";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { RETENTION_KEYS } from "../lib/prune-summary";
import { checkRetention, type RetentionKey } from "../lib/retention";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { RetentionFields } from "./RetentionFields";

/** A keep count's name in the request. */
const KEEP_FIELD: Record<
  RetentionKey,
  | "keep_last"
  | "keep_hourly"
  | "keep_daily"
  | "keep_weekly"
  | "keep_monthly"
  | "keep_yearly"
> = {
  "keep-last": "keep_last",
  "keep-hourly": "keep_hourly",
  "keep-daily": "keep_daily",
  "keep-weekly": "keep_weekly",
  "keep-monthly": "keep_monthly",
  "keep-yearly": "keep_yearly",
};

interface PruneAllButtonProps {
  pbsId: string;
  store: string;
  /** The view's namespace: null (all) is the root. */
  ns: string | null;
  /** manage:backup on the server's scope: a dry run, and stopping the task. */
  canManage: boolean;
  /** delete:backup on the server's scope: a real prune (operator decision 4). */
  canDelete: boolean;
}

/** PBS's Content toolbar Prune All: its dialog, then the task it starts. */
export function PruneAllButton({
  pbsId,
  store,
  ns,
  canManage,
  canDelete,
}: PruneAllButtonProps) {
  const { t } = useTranslation("backup");
  const [open, setOpen] = useState(false);
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="gap-1.5"
        onClick={() => {
          setOpen(true);
        }}
      >
        <Scissors className="h-3.5 w-3.5" />
        {t("pruneAllDialog.pruneAll")}
      </Button>
      {open && (
        <PruneAllDialog
          pbsId={pbsId}
          store={store}
          ns={ns ?? ""}
          canDelete={canDelete}
          onClose={() => {
            setOpen(false);
          }}
          onStarted={(upid, title) => {
            setOpen(false);
            setTask({ upid, title });
          }}
        />
      )}
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={canManage}
        onClose={() => {
          setTask(null);
        }}
      />
    </>
  );
}

/**
 * PBS's Prune All (Content.js pruneAll, panel/PrunePanel.js): the keep counts,
 * Dry Run unticked, and Recursive ticked with Max. Depth; unticked, max-depth
 * 0. A real run is confirmed first, and its result is the task's log.
 */
function PruneAllDialog({
  pbsId,
  store,
  ns,
  canDelete,
  onClose,
  onStarted,
}: {
  pbsId: string;
  store: string;
  ns: string;
  canDelete: boolean;
  onClose: () => void;
  onStarted: (upid: string, title: string) => void;
}) {
  const { t } = useTranslation("backup");
  const dryRunId = useId();
  const recursiveId = useId();
  const depthId = useId();
  const [draft, setDraft] = useState(NO_KEEPS);
  const [dryRun, setDryRun] = useState(false);
  const [recursive, setRecursive] = useState(true);
  const [maxDepth, setMaxDepth] = useState("");
  const [confirming, setConfirming] = useState<PruneAllRequest | null>(null);
  const prune = usePruneAll();
  const settle = useSaveOutcome();

  const errors = checkRetention(draft);
  // 0 to 7, as PBS's field takes it: PBS clamps a depth past the deepest level.
  const depth = checkInteger(maxDepth, 0, maxDepthLimit());
  // prune-datastore takes max-depth from PBS 2.2.2 ("prune datastore: support
  // max-depth"); an older one is offered neither control and sent none.
  const depthOffered = pbsOffers(usePBSVersion(pbsId), PBS_FEATURES.PRUNE_JOBS);
  const recursing = depthOffered && recursive;
  const namespace = nsLabel(ns);
  const ready = errors === undefined && (!recursing || depth.ok);

  const body = (): PruneAllRequest | null => {
    if (errors !== undefined || (recursing && !depth.ok)) return null;
    const request: PruneAllRequest = {};
    if (ns !== "") request.ns = ns;
    // Not recursive is PBS's max-depth 0; recursive, the depth given, or all.
    if (depthOffered && !recursive) request.max_depth = 0;
    else if (recursing && depth.ok && depth.value !== null) {
      request.max_depth = depth.value;
    }
    for (const [key] of RETENTION_KEYS) {
      const count = draft.keep[key].trim();
      if (count !== "") request[KEEP_FIELD[key]] = Number(count);
    }
    if (dryRun) request.dry_run = true;
    return request;
  };

  const send = (request: PruneAllRequest) => {
    const title = t(
      request.dry_run ? "pruneAllDialog.dryRunTask" : "pruneAllDialog.task",
      { namespace, store },
    );
    settle(prune.mutateAsync({ pbsId, store, body: request }), {
      action: title,
      onSuccess: (result) => {
        onStarted(result.upid, title);
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  const handlePrune = () => {
    const request = body();
    if (request === null) return;
    // A real prune removes snapshots for good: confirmed first.
    if (request.dry_run) send(request);
    else setConfirming(request);
  };

  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) onClose();
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>
              {t("pruneAllDialog.title", { namespace, store })}
            </DialogTitle>
            <DialogDescription>
              {t("pruneAllDialog.description")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <RetentionFields
              draft={draft}
              onChange={(patch) => {
                setDraft((prev) => ({ ...prev, ...patch }));
              }}
              errors={errors}
              idPrefix="prune-all"
              hideKeepAll
            />
            {depthOffered && (
              <>
                <CheckField
                  id={recursiveId}
                  label={t("pruneAllDialog.recursive")}
                  hint={t("pruneAllDialog.recursiveHint")}
                  checked={recursive}
                  onCheckedChange={setRecursive}
                />
                <Field
                  label={t("pruneAllDialog.maxDepth")}
                  htmlFor={depthId}
                  error={recursive && !depth.ok ? depth.error : undefined}
                >
                  <Input
                    id={depthId}
                    inputMode="numeric"
                    disabled={!recursive}
                    placeholder={t("pruneAllDialog.full")}
                    value={maxDepth}
                    onChange={(e) => {
                      setMaxDepth(e.target.value);
                    }}
                  />
                </Field>
              </>
            )}
            <CheckField
              id={dryRunId}
              label={t("pruneAllDialog.dryRun")}
              hint={t("pruneAllDialog.dryRunHint")}
              checked={dryRun}
              onCheckedChange={setDryRun}
            />
            {!dryRun && !canDelete && (
              <p className="text-sm text-muted-foreground">
                {t("pruneDialog.removeNeedsDelete")}
              </p>
            )}
          </div>
          {prune.error !== null && (
            <p className="text-sm text-destructive">{prune.error.message}</p>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              {t("common:cancel")}
            </Button>
            <Button
              variant={dryRun ? "default" : "destructive"}
              onClick={handlePrune}
              disabled={!ready || (!dryRun && !canDelete) || prune.isPending}
            >
              {t("pruneAllDialog.prune")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <ConfirmDeleteDialog
        target={confirming}
        onClose={() => {
          setConfirming(null);
        }}
        onConfirm={send}
        title={() => t("pruneAllDialog.confirmTitle", { namespace, store })}
        description={(request) =>
          // As the request sent says it, not the form behind the dialog.
          !Object.values(KEEP_FIELD).some((field) => field in request)
            ? t("pruneAllDialog.keepsEverything")
            : request.max_depth === 0
              ? t("pruneAllDialog.confirmOne", { namespace, store })
              : t("pruneAllDialog.confirmRecursive", { namespace, store })
        }
        confirmLabel={t("pruneAllDialog.prune")}
      />
    </>
  );
}
