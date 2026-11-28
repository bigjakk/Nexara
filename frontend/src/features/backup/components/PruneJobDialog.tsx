import { useRef, useState } from "react";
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
import { Input } from "@/components/ui/input";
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
import {
  useCreatePruneJob,
  usePBSPruneJob,
  usePinnedRead,
  useUpdatePruneJob,
} from "../api/pbs-job-queries";
import {
  checkPruneJob,
  newPruneJobDraft,
  pruneJobChange,
  pruneJobCreateBody,
  pruneJobDraft,
  type PruneJobDraft,
} from "../lib/prune-job";
import { isEmptyJobChange } from "../lib/verify-job";
import type { PBSDatastore } from "../types/backup";
import type { PBSPruneJobConfig } from "../types/pbs-jobs";
import { PBSDatastoreOption } from "./PBSDatastoreOption";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";
import { RetentionFields } from "./RetentionFields";
import { ScheduleBuilder } from "./ScheduleBuilder";

interface PruneJobDialogProps {
  pbsId: string;
  /** The job edited; null adds one. */
  jobId: string | null;
  onClose: () => void;
}

/**
 * PBS's Add and Edit Prune Job (www/window/PruneJobEdit.js), read and saved
 * as VerifyJobDialog reads and saves a verify job.
 */
export function PruneJobDialog({ pbsId, jobId, onClose }: PruneJobDialogProps) {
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
              ? t("pruneJobs.addTitle")
              : t("pruneJobs.editTitle", { id: jobId })}
          </DialogTitle>
          <DialogDescription>
            {t("pruneJobs.dialogDescription")}
          </DialogDescription>
        </DialogHeader>
        {jobId === null ? (
          <AddPruneJob pbsId={pbsId} onClose={onClose} />
        ) : (
          <EditPruneJob pbsId={pbsId} jobId={jobId} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function AddPruneJob({
  pbsId,
  onClose,
}: {
  pbsId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const storesQuery = usePBSDatastores(pbsId);
  const create = useCreatePruneJob();
  const settle = useSaveOutcome();
  const [error, setError] = useState("");
  if (storesQuery.isLoading) return <Skeleton className="h-48" />;
  const stores = storesQuery.data ?? [];
  return (
    <PruneJobForm
      pbsId={pbsId}
      initial={newPruneJobDraft(
        stores.length === 1 ? (stores[0]?.store ?? "") : "",
      )}
      stores={stores}
      pending={create.isPending}
      error={error}
      onCancel={onClose}
      onSave={(draft) => {
        setError("");
        settle(create.mutateAsync({ pbsId, body: pruneJobCreateBody(draft) }), {
          action: t("pruneJobs.creating"),
          onSuccess: onClose,
          onError: (err) => {
            setError(describeError(err) || t("verifyJobs.saveFailed"));
          },
        });
      }}
    />
  );
}

function EditPruneJob({
  pbsId,
  jobId,
  onClose,
}: {
  pbsId: string;
  jobId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const query = usePBSPruneJob(pbsId, jobId);
  const { opened, generation, reload } = usePinnedRead(query);
  const update = useUpdatePruneJob();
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

  const onSave = (draft: PruneJobDraft) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync({
      pbsId,
      jobId,
      change: {
        ...pruneJobChange(opened.config, draft),
        digest: opened.digest,
      },
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("pruneJobs.saving", { id: jobId }),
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
    <PruneJobForm
      key={generation}
      pbsId={pbsId}
      opened={opened.config}
      initial={pruneJobDraft(opened.config)}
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

interface PruneJobFormProps {
  pbsId: string;
  /** The job as PBS holds it, for an edit; undefined for a new job. */
  opened?: PBSPruneJobConfig | undefined;
  initial: PruneJobDraft;
  /** The datastores a new job may pick from. */
  stores: readonly PBSDatastore[];
  pending: boolean;
  error: string;
  /** The save was refused for a stale digest: Save stays shut until Reload. */
  stale?: boolean;
  onReload?: () => void;
  onCancel: () => void;
  onSave: (draft: PruneJobDraft) => void;
}

/** The fields of PBS's PruneJobEdit: the keep counts without Keep all. */
function PruneJobForm({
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
}: PruneJobFormProps) {
  const { t } = useTranslation("backup");
  const [draft, setDraft] = useState(initial);
  const patch = (next: Partial<PruneJobDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const creating = opened === undefined;
  const errors = checkPruneJob(draft, creating);
  const unchanged =
    opened !== undefined && isEmptyJobChange(pruneJobChange(opened, draft));

  return (
    <div className="space-y-5">
      <FieldGrid>
        <Field
          label={t("verifyJobs.datastore")}
          htmlFor="pj-store"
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
              <SelectTrigger id="pj-store">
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
            <Input id="pj-store" value={draft.store} disabled />
          )}
        </Field>
        <Field label={t("verifyJobs.namespace")} htmlFor="pj-ns">
          <PBSNamespaceSelect
            id="pj-ns"
            pbsId={pbsId}
            store={draft.store}
            value={draft.ns}
            onChange={(ns) => {
              patch({ ns });
            }}
          />
        </Field>
        <Field
          label={t("verifyJobs.maxDepth")}
          htmlFor="pj-depth"
          error={errors?.maxDepth}
        >
          <Input
            id="pj-depth"
            inputMode="numeric"
            placeholder={t("verifyJobs.full")}
            value={draft.maxDepth}
            onChange={(e) => {
              patch({ maxDepth: e.target.value });
            }}
          />
        </Field>
        <Field
          label={t("verifyJobs.comment")}
          htmlFor="pj-comment"
          error={errors?.comment}
        >
          <Input
            id="pj-comment"
            maxLength={128}
            value={draft.comment}
            onChange={(e) => {
              patch({ comment: e.target.value });
            }}
          />
        </Field>
      </FieldGrid>

      <FormSection title={t("pruneJobs.schedule")}>
        <ScheduleBuilder
          value={draft.schedule}
          onChange={(schedule) => {
            patch({ schedule });
          }}
        />
        <CheckField
          id="pj-enabled"
          label={t("common:enabled")}
          hint={t("pruneJobs.enabledHint")}
          checked={draft.enabled}
          onCheckedChange={(enabled) => {
            patch({ enabled });
          }}
        />
      </FormSection>

      <FormSection title={t("pruneJobs.keep")}>
        <RetentionFields
          idPrefix="pj"
          hideKeepAll
          draft={draft.retention}
          errors={errors?.keep}
          onChange={(next) => {
            patch({ retention: { ...draft.retention, ...next } });
          }}
        />
        <p className="text-xs text-muted-foreground">
          {t("pruneJobs.keepHint")}
        </p>
      </FormSection>

      {creating && (
        <FormSection title={t("verifyJobs.advanced")}>
          <FieldGrid>
            <Field
              label={t("verifyJobs.jobId")}
              htmlFor="pj-id"
              error={errors?.jobId}
            >
              <Input
                id="pj-id"
                placeholder={t("verifyJobs.autogenerate")}
                value={draft.jobId}
                onChange={(e) => {
                  patch({ jobId: e.target.value });
                }}
              />
            </Field>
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
