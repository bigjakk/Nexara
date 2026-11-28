import { useRef, useState } from "react";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  CheckField,
  Field,
  FieldGrid,
  FormSection,
} from "@/components/page/Field";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { usePBSDatastores } from "../api/backup-queries";
import { useDatastoreConfig } from "../api/pbs-datastore-queries";
import {
  useCreateVerifyJob,
  usePBSVerifyJob,
  usePinnedRead,
  useUpdateVerifyJob,
} from "../api/pbs-job-queries";
import { readKeys } from "../lib/datastore-options";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import {
  checkVerifyJob,
  isEmptyJobChange,
  newVerifyJobDraft,
  verifyJobChange,
  verifyJobCreateBody,
  verifyJobDraft,
  type VerifyJobDraft,
} from "../lib/verify-job";
import type { PBSDatastore } from "../types/backup";
import type { PBSVerifyJobConfig } from "../types/pbs-jobs";
import { PBSDatastoreOption } from "./PBSDatastoreOption";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";
import { ScheduleBuilder } from "./ScheduleBuilder";

interface VerifyJobDialogProps {
  pbsId: string;
  /** The job edited; null adds one. */
  jobId: string | null;
  onClose: () => void;
}

/**
 * PBS's Add and Edit Verify Job (www/window/VerifyJobEdit.js). Edit reads the
 * job afresh, and its Save sends what moved with the digest of that read, so
 * PBS refuses it, and the dialog offers Reload, if the job changed since.
 */
export function VerifyJobDialog({
  pbsId,
  jobId,
  onClose,
}: VerifyJobDialogProps) {
  const { t } = useTranslation("backup");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {jobId === null
              ? t("verifyJobs.addTitle")
              : t("verifyJobs.editTitle", { id: jobId })}
          </DialogTitle>
          <DialogDescription>
            {t("verifyJobs.dialogDescription")}
          </DialogDescription>
        </DialogHeader>
        {jobId === null ? (
          <AddVerifyJob pbsId={pbsId} onClose={onClose} />
        ) : (
          <EditVerifyJob pbsId={pbsId} jobId={jobId} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function AddVerifyJob({
  pbsId,
  onClose,
}: {
  pbsId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const storesQuery = usePBSDatastores(pbsId);
  const create = useCreateVerifyJob();
  const settle = useSaveOutcome();
  const [error, setError] = useState("");
  if (storesQuery.isLoading) return <Skeleton className="h-48" />;
  const stores = storesQuery.data ?? [];
  return (
    <VerifyJobForm
      pbsId={pbsId}
      initial={newVerifyJobDraft(
        stores.length === 1 ? (stores[0]?.store ?? "") : "",
      )}
      stores={stores}
      pending={create.isPending}
      error={error}
      onCancel={onClose}
      onSave={(draft) => {
        setError("");
        settle(
          create.mutateAsync({ pbsId, body: verifyJobCreateBody(draft) }),
          {
            action: t("verifyJobs.creating"),
            onSuccess: onClose,
            onError: (err) => {
              setError(describeError(err) || t("verifyJobs.saveFailed"));
            },
          },
        );
      }}
    />
  );
}

function EditVerifyJob({
  pbsId,
  jobId,
  onClose,
}: {
  pbsId: string;
  jobId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const query = usePBSVerifyJob(pbsId, jobId);
  const { opened, generation, reload } = usePinnedRead(query);
  const update = useUpdateVerifyJob();
  const settle = useSaveOutcome();
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  // Set as Save is pressed: a second press would send the same digest.
  const sending = useRef(false);

  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">{t("verifyJobs.readFailed")}</p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={() => {
              void query.refetch();
            }}
          >
            {t("common:refresh")}
          </Button>
        </DialogFooter>
      </>
    ) : (
      <Skeleton className="h-48" />
    );
  }

  const onReload = () => {
    setError("");
    setReloading(true);
    void reload().then((ok) => {
      setReloading(false);
      if (ok) setStale(false);
      else setError(t("verifyJobs.readFailed"));
    });
  };

  const onSave = (draft: VerifyJobDraft) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync({
      pbsId,
      jobId,
      change: {
        ...verifyJobChange(opened.config, draft),
        digest: opened.digest,
      },
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("verifyJobs.saving", { id: jobId }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409) {
          setStale(true);
        } else {
          setError(describeError(err) || t("verifyJobs.saveFailed"));
        }
      },
    });
  };

  return (
    <VerifyJobForm
      key={generation}
      pbsId={pbsId}
      opened={opened.config}
      initial={verifyJobDraft(opened.config)}
      stores={[{ store: opened.config.store }]}
      pending={update.isPending || reloading}
      error={error}
      stale={stale}
      onReload={onReload}
      onCancel={onClose}
      onSave={onSave}
    />
  );
}

interface VerifyJobFormProps {
  pbsId: string;
  /** The job as PBS holds it, for an edit; undefined for a new job. */
  opened?: PBSVerifyJobConfig | undefined;
  initial: VerifyJobDraft;
  /** The datastores a new job may pick from. */
  stores: readonly PBSDatastore[];
  pending: boolean;
  error: string;
  /** The save was refused for a stale digest: Save stays shut until Reload. */
  stale?: boolean;
  onReload?: () => void;
  onCancel: () => void;
  onSave: (draft: VerifyJobDraft) => void;
}

/**
 * The fields of PBS's VerifyJobEdit, each offered where the server's version
 * has it or the job already sets it.
 */
function VerifyJobForm({
  pbsId,
  opened,
  initial,
  stores,
  pending,
  error,
  stale = false,
  onReload,
  onCancel,
  onSave,
}: VerifyJobFormProps) {
  const { t } = useTranslation("backup");
  const [draft, setDraft] = useState(initial);
  const patch = (next: Partial<VerifyJobDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const creating = opened === undefined;
  const version = usePBSVersion(pbsId);
  // The thread fields' empty text: the datastore's own defaults, as PBS's
  // editor reads them (loadThreadDefaults), else PBS's 1 and 4.
  const tuning = useDatastoreConfig(pbsId, draft.store).data?.tuning;
  const defaults = readKeys(tuning, [
    "default-verification-readers",
    "default-verification-workers",
  ]);
  const offersNS =
    pbsOffers(version, PBS_FEATURES.NAMESPACES) ||
    opened?.ns !== undefined ||
    opened?.["max-depth"] !== undefined;
  const offersThreads =
    pbsOffers(version, PBS_FEATURES.VERIFY_JOB_THREADS) ||
    opened?.["read-threads"] !== undefined ||
    opened?.["verify-threads"] !== undefined;

  const errors = checkVerifyJob(draft, creating);
  const unchanged =
    opened !== undefined && isEmptyJobChange(verifyJobChange(opened, draft));

  return (
    <div className="space-y-5">
      <FieldGrid>
        <Field
          label={t("verifyJobs.datastore")}
          htmlFor="vj-store"
          error={errors?.store}
        >
          {creating ? (
            <Select
              value={draft.store}
              onValueChange={(store) => {
                // A namespace is its datastore's.
                patch({ store, ns: "" });
              }}
            >
              <SelectTrigger id="vj-store">
                <SelectValue placeholder={t("verifyJobs.chooseDatastore")} />
              </SelectTrigger>
              <SelectContent>
                {stores.map((datastore) => (
                  <SelectItem key={datastore.store} value={datastore.store}>
                    <PBSDatastoreOption datastore={datastore} />
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            <Input id="vj-store" value={draft.store} disabled />
          )}
        </Field>
        {offersNS && (
          <Field label={t("verifyJobs.namespace")} htmlFor="vj-ns">
            <PBSNamespaceSelect
              id="vj-ns"
              pbsId={pbsId}
              store={draft.store}
              value={draft.ns}
              onChange={(ns) => {
                patch({ ns });
              }}
            />
          </Field>
        )}
        {offersNS && (
          <Field
            label={t("verifyJobs.maxDepth")}
            htmlFor="vj-depth"
            error={errors?.maxDepth}
          >
            <Input
              id="vj-depth"
              inputMode="numeric"
              placeholder={t("verifyJobs.full")}
              value={draft.maxDepth}
              onChange={(e) => {
                patch({ maxDepth: e.target.value });
              }}
            />
          </Field>
        )}
        <Field
          label={t("verifyJobs.comment")}
          htmlFor="vj-comment"
          error={errors?.comment}
        >
          <Input
            id="vj-comment"
            maxLength={128}
            value={draft.comment}
            onChange={(e) => {
              patch({ comment: e.target.value });
            }}
          />
        </Field>
      </FieldGrid>

      <FormSection title={t("verifyJobs.schedule")}>
        <div className="flex items-center gap-2">
          <Checkbox
            id="vj-scheduled"
            checked={draft.scheduled}
            onCheckedChange={(checked) => {
              patch({ scheduled: checked === true });
            }}
          />
          <Label htmlFor="vj-scheduled" className="font-normal">
            {t("verifyJobs.scheduled")}
          </Label>
        </div>
        {draft.scheduled ? (
          <ScheduleBuilder
            value={draft.schedule}
            onChange={(schedule) => {
              patch({ schedule });
            }}
          />
        ) : (
          <p className="text-sm text-muted-foreground">
            {t("verifyJobs.noSchedule")}
          </p>
        )}
      </FormSection>

      <div className="space-y-3.5">
        <CheckField
          id="vj-skip-verified"
          label={t("verifyJobs.skipVerified")}
          hint={t("verifyJobs.skipVerifiedHint")}
          checked={draft.ignoreVerified}
          onCheckedChange={(ignoreVerified) => {
            patch({ ignoreVerified });
          }}
        />
        <FieldGrid>
          <Field
            label={t("verifyJobs.reverifyAfterDays")}
            htmlFor="vj-outdated"
            error={errors?.outdatedAfter}
          >
            <Input
              id="vj-outdated"
              inputMode="numeric"
              placeholder={t("verifyJobs.never")}
              disabled={!draft.ignoreVerified}
              value={draft.outdatedAfter}
              onChange={(e) => {
                patch({ outdatedAfter: e.target.value });
              }}
            />
          </Field>
        </FieldGrid>
      </div>

      {(offersThreads || creating) && (
        <FormSection title={t("verifyJobs.advanced")}>
          <FieldGrid>
            {offersThreads && (
              <Field
                label={t("verifyJobs.readThreads")}
                htmlFor="vj-read-threads"
                error={errors?.readThreads}
              >
                <Input
                  id="vj-read-threads"
                  inputMode="numeric"
                  placeholder={defaults["default-verification-readers"] || "1"}
                  value={draft.readThreads}
                  onChange={(e) => {
                    patch({ readThreads: e.target.value });
                  }}
                />
              </Field>
            )}
            {offersThreads && (
              <Field
                label={t("verifyJobs.verifyThreads")}
                htmlFor="vj-verify-threads"
                error={errors?.verifyThreads}
              >
                <Input
                  id="vj-verify-threads"
                  inputMode="numeric"
                  placeholder={defaults["default-verification-workers"] || "4"}
                  value={draft.verifyThreads}
                  onChange={(e) => {
                    patch({ verifyThreads: e.target.value });
                  }}
                />
              </Field>
            )}
            {creating && (
              <Field
                label={t("verifyJobs.jobId")}
                htmlFor="vj-id"
                error={errors?.jobId}
              >
                <Input
                  id="vj-id"
                  placeholder={t("verifyJobs.autogenerate")}
                  value={draft.jobId}
                  onChange={(e) => {
                    patch({ jobId: e.target.value });
                  }}
                />
              </Field>
            )}
          </FieldGrid>
        </FormSection>
      )}

      {stale && (
        <p className="text-sm text-destructive">
          {t("verifyJobs.stale")}{" "}
          <Button
            variant="link"
            size="sm"
            className="h-auto p-0"
            disabled={pending}
            onClick={onReload}
          >
            {t("verifyJobs.reload")}
          </Button>
        </p>
      )}
      {error && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onCancel}>
          {t("common:cancel")}
        </Button>
        <Button
          disabled={errors !== undefined || unchanged || pending || stale}
          onClick={() => {
            onSave(draft);
          }}
        >
          {pending
            ? t("common:saving")
            : creating
              ? t("common:add")
              : t("common:save")}
        </Button>
      </DialogFooter>
    </div>
  );
}
