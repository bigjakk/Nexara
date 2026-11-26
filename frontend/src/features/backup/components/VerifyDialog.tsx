import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { BadgeCheck } from "lucide-react";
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
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { checkInteger } from "@/lib/field-checks";
import { splitSegments } from "@/lib/property-string";
import { useDatastoreConfig } from "../api/pbs-datastore-queries";
import {
  useStartVerify,
  type VerifyRequest,
} from "../api/pbs-namespace-queries";
import { maxDepthLimit, nsLabel } from "../lib/pbs-namespace";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";
import { PBSTaskDialog } from "./PBSTaskDialog";

interface VerifyAllButtonProps {
  pbsId: string;
  store: string;
  /** The view's namespace, which the dialog starts at: null (all) is the root. */
  ns: string | null;
  /** manage:backup on the server's scope, which stopping the task takes too. */
  canManage: boolean;
}

/** PBS's Content toolbar Verify All: its dialog, then the task it starts. */
export function VerifyAllButton({
  pbsId,
  store,
  ns,
  canManage,
}: VerifyAllButtonProps) {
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
        <BadgeCheck className="h-3.5 w-3.5" />
        {t("verifyDialog.verifyAll")}
      </Button>
      {open && (
        <VerifyAllDialog
          pbsId={pbsId}
          store={store}
          initialNS={ns ?? ""}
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
 * PBS's Verify All (window/VerifyAll.js): Namespace, Max. Depth (empty: every
 * level), Skip Verified ticked with Re-Verify After 30 days, and from the PBS
 * that has them the thread counts, whose empty text is the datastore's tuning.
 */
function VerifyAllDialog({
  pbsId,
  store,
  initialNS,
  onClose,
  onStarted,
}: {
  pbsId: string;
  store: string;
  initialNS: string;
  onClose: () => void;
  onStarted: (upid: string, title: string) => void;
}) {
  const { t } = useTranslation("backup");
  const nsId = useId();
  const depthId = useId();
  const skipId = useId();
  const daysId = useId();
  const readsId = useId();
  const verifiesId = useId();
  const [ns, setNS] = useState(initialNS);
  const [maxDepth, setMaxDepth] = useState("");
  const [skipVerified, setSkipVerified] = useState(true);
  const [outdatedAfter, setOutdatedAfter] = useState("30");
  const [readThreads, setReadThreads] = useState("");
  const [verifyThreads, setVerifyThreads] = useState("");
  const version = usePBSVersion(pbsId);
  const threadsOffered = pbsOffers(version, PBS_FEATURES.VERIFY_THREADS);
  // ns and max-depth came with namespaces (PBS 2.2): none for an older one.
  const nsOffered = pbsOffers(version, PBS_FEATURES.NAMESPACES);
  // The empty text of the thread counts, as PBS's own dialog reads it.
  const tuning = splitSegments(
    useDatastoreConfig(pbsId, store).data?.tuning ?? "",
  );
  const tuned = (key: string, fallback: string) =>
    tuning.find((s) => s.key === key)?.value ?? fallback;
  const verify = useStartVerify(true);
  const settle = useSaveOutcome();

  // 0 to 7, as PBS's field takes it: PBS clamps a depth past the deepest level.
  const depth = checkInteger(maxDepth, 0, maxDepthLimit());
  // PBS's Re-Verify After takes a whole number of days, 1 or more, and is
  // left empty only while Skip Verified is off.
  const days = checkInteger(outdatedAfter, 1, Infinity);
  const daysError = !skipVerified
    ? undefined
    : !days.ok
      ? days.error
      : days.value === null
        ? t("verifyDialog.daysRequired")
        : undefined;
  const reads = checkInteger(readThreads, 1, 32);
  const verifies = checkInteger(verifyThreads, 1, 32);
  const ready = depth.ok && reads.ok && verifies.ok && daysError === undefined;
  const title = t("verifyDialog.task", { namespace: nsLabel(ns), store });

  const handleVerify = () => {
    if (!depth.ok || !reads.ok || !verifies.ok || daysError !== undefined) {
      return;
    }
    const body: VerifyRequest = {
      ...(nsOffered && ns !== "" ? { ns } : {}),
      ...(nsOffered && depth.value !== null ? { max_depth: depth.value } : {}),
      ignore_verified: skipVerified,
      ...(skipVerified && days.ok && days.value !== null
        ? { outdated_after: days.value }
        : {}),
      ...(threadsOffered && reads.value !== null
        ? { read_threads: reads.value }
        : {}),
      ...(threadsOffered && verifies.value !== null
        ? { verify_threads: verifies.value }
        : {}),
    };
    settle(verify.mutateAsync({ pbsId, store, body }), {
      action: title,
      onSuccess: (result) => {
        onStarted(result.upid, title);
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("verifyDialog.title", { store })}</DialogTitle>
          <DialogDescription>{t("verifyDialog.description")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {nsOffered && (
            <>
              <Field label={t("verifyDialog.namespace")} htmlFor={nsId}>
                <PBSNamespaceSelect
                  id={nsId}
                  pbsId={pbsId}
                  store={store}
                  value={ns}
                  onChange={setNS}
                />
              </Field>
              <Field
                label={t("verifyDialog.maxDepth")}
                htmlFor={depthId}
                error={depth.ok ? undefined : depth.error}
              >
                <Input
                  id={depthId}
                  inputMode="numeric"
                  placeholder={t("verifyDialog.full")}
                  value={maxDepth}
                  onChange={(e) => {
                    setMaxDepth(e.target.value);
                  }}
                />
              </Field>
            </>
          )}
          <CheckField
            id={skipId}
            label={t("verifyDialog.skipVerified")}
            checked={skipVerified}
            onCheckedChange={setSkipVerified}
          />
          <Field
            label={t("verifyDialog.reverifyAfter")}
            htmlFor={daysId}
            error={daysError}
          >
            <Input
              id={daysId}
              inputMode="numeric"
              disabled={!skipVerified}
              value={outdatedAfter}
              onChange={(e) => {
                setOutdatedAfter(e.target.value);
              }}
            />
          </Field>
          {threadsOffered && (
            <FieldGrid>
              <Field
                label={t("verifyDialog.readThreads")}
                htmlFor={readsId}
                error={reads.ok ? undefined : reads.error}
              >
                <Input
                  id={readsId}
                  inputMode="numeric"
                  placeholder={tuned("default-verification-readers", "1")}
                  value={readThreads}
                  onChange={(e) => {
                    setReadThreads(e.target.value);
                  }}
                />
              </Field>
              <Field
                label={t("verifyDialog.verifyThreads")}
                htmlFor={verifiesId}
                error={verifies.ok ? undefined : verifies.error}
              >
                <Input
                  id={verifiesId}
                  inputMode="numeric"
                  placeholder={tuned("default-verification-workers", "4")}
                  value={verifyThreads}
                  onChange={(e) => {
                    setVerifyThreads(e.target.value);
                  }}
                />
              </Field>
            </FieldGrid>
          )}
        </div>
        {verify.error !== null && (
          <p className="text-sm text-destructive">{verify.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={handleVerify} disabled={!ready || verify.isPending}>
            {t("verifyDialog.verify")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
