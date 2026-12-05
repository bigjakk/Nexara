import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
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
import { usePBSDisks } from "@/features/pbs-server/disks/pbs-disks-queries";
import {
  usePBSS3Buckets,
  usePBSS3Endpoints,
} from "@/features/pbs-server/s3/pbs-s3-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { formatBytes } from "@/lib/format";
import { useCreatePBSDatastore } from "../api/pbs-datastore-admin-queries";
import {
  buildDatastoreCreate,
  datastoreFormReady,
  pathProblem,
  validDatastoreName,
  type DatastoreCreateForm,
  type DatastoreType,
} from "../lib/datastore-create";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { keepAllDraft, type RetentionDraft } from "../lib/retention";
import { RetentionFields } from "./RetentionFields";
import { ScheduleBuilder } from "./ScheduleBuilder";

/** Prune Options start blank: PBS's own panel has no "keep all". */
function blankRetention(): RetentionDraft {
  return { ...keepAllDraft(), keepAll: false };
}

function initialForm(): DatastoreCreateForm {
  return {
    type: "local",
    name: "",
    path: "",
    device: "",
    s3Client: "",
    bucket: "",
    comment: "",
    gcSchedule: "daily",
    pruneSchedule: "daily",
    retention: blankRetention(),
    reuse: false,
    overwriteInUse: false,
  };
}

/**
 * PBS's Add Datastore (www/window/DataStoreEdit.js): General (name, type local,
 * removable or S3, the path or cache, device or endpoint and bucket, schedules,
 * comment, and under Advanced reuse and the in-use marker) and Prune Options.
 * Each type is offered only where the server's version has it. PBS creates the
 * datastore as a task, which the caller follows.
 */
export function AddDatastoreDialog({
  pbsId,
  onClose,
  onStarted,
}: {
  pbsId: string;
  onClose: () => void;
  /** The create task PBS started. */
  onStarted: (upid: string, name: string) => void;
}) {
  const { t } = useTranslation("backup");
  const base = useId();
  const version = usePBSVersion(pbsId);
  const create = useCreatePBSDatastore(pbsId);
  const settle = useSaveOutcome();
  const [form, setForm] = useState<DatastoreCreateForm>(initialForm);
  const [advanced, setAdvanced] = useState(false);
  const [tab, setTab] = useState<"general" | "prune">("general");
  const set = <K extends keyof DatastoreCreateForm>(
    key: K,
    value: DatastoreCreateForm[K],
  ) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  const offersRemovable = pbsOffers(version, PBS_FEATURES.REMOVABLE_DATASTORE);
  const offersS3 = pbsOffers(version, PBS_FEATURES.S3_BACKEND);
  const offersReuse = pbsOffers(version, PBS_FEATURES.REUSE_DATASTORE);
  const disks = usePBSDisks(
    pbsId,
    { includePartitions: true, skipSmart: true },
    form.type === "removable",
  );
  const endpoints = usePBSS3Endpoints(pbsId);
  const buckets = usePBSS3Buckets(
    pbsId,
    form.type === "s3" ? form.s3Client : "",
  );
  // PBS's partition selector: a filesystem with a UUID.
  const partitions = (disks.data ?? []).flatMap((disk) =>
    (disk.partitions ?? [])
      .filter((p) => p.used === "filesystem" && p.uuid !== null)
      .map((p) => ({ ...p, uuid: p.uuid ?? "" })),
  );

  const nameInvalid = form.name !== "" && !validDatastoreName(form.name);
  const problem = form.path === "" ? "" : pathProblem(form.type, form.path);
  const ready = datastoreFormReady(form);

  const submit = () => {
    if (!ready) return;
    const body = buildDatastoreCreate(form, {
      notificationMode: pbsOffers(version, PBS_FEATURES.NOTIFICATION_MODE),
    });
    settle(create.mutateAsync(body), {
      action: t("datastore.add.action", { name: form.name }),
      onSuccess: (started) => {
        onStarted(started.upid, form.name);
        onClose();
      },
      // Dismissed while the request was out: the task still starts, so show it.
      onLateSuccess: (started) => {
        onStarted(started.upid, form.name);
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  const pathLabel =
    form.type === "removable"
      ? t("datastore.add.pathOnDevice")
      : form.type === "s3"
        ? t("datastore.add.localCache")
        : t("datastore.add.backingPath");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("datastore.add.title")}</DialogTitle>
        </DialogHeader>
        <div className="flex gap-2">
          {(["general", "prune"] as const).map((id) => (
            <Button
              key={id}
              variant={tab === id ? "secondary" : "ghost"}
              size="sm"
              aria-pressed={tab === id}
              onClick={() => {
                setTab(id);
              }}
            >
              {t(`datastore.add.tabs.${id}`)}
            </Button>
          ))}
        </div>
        {tab === "general" ? (
          <div className="space-y-4">
            <FieldGrid>
              <Field
                label={t("datastore.add.name")}
                htmlFor={`${base}-name`}
                error={nameInvalid ? t("datastore.add.nameInvalid") : undefined}
              >
                <Input
                  id={`${base}-name`}
                  value={form.name}
                  maxLength={32}
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(e) => {
                    set("name", e.target.value);
                  }}
                />
              </Field>
              <Field label={t("datastore.add.type")} htmlFor={`${base}-type`}>
                <Select
                  value={form.type}
                  onValueChange={(value) => {
                    setForm((prev) => ({
                      ...prev,
                      type: value as DatastoreType,
                      device: "",
                      s3Client: "",
                      bucket: "",
                      overwriteInUse: false,
                    }));
                  }}
                >
                  <SelectTrigger id={`${base}-type`}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="local">
                      {t("datastore.add.types.local")}
                    </SelectItem>
                    {offersRemovable && (
                      <SelectItem value="removable">
                        {t("datastore.add.types.removable")}
                      </SelectItem>
                    )}
                    {offersS3 && (
                      <SelectItem value="s3">
                        {t("datastore.add.types.s3")}
                      </SelectItem>
                    )}
                  </SelectContent>
                </Select>
              </Field>
              <Field
                label={pathLabel}
                htmlFor={`${base}-path`}
                error={
                  problem === ""
                    ? undefined
                    : t(`datastore.add.pathProblem.${problem}`)
                }
              >
                <Input
                  id={`${base}-path`}
                  value={form.path}
                  placeholder={
                    form.type === "removable"
                      ? t("datastore.add.relativePath")
                      : t("datastore.add.absolutePath")
                  }
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(e) => {
                    set("path", e.target.value);
                  }}
                />
              </Field>
              {form.type === "removable" && (
                <Field
                  label={t("datastore.add.device")}
                  htmlFor={`${base}-device`}
                  hint={
                    disks.isSuccess && partitions.length === 0
                      ? t("datastore.add.noPartitions")
                      : undefined
                  }
                >
                  <Select
                    value={form.device}
                    onValueChange={(value) => {
                      set("device", value);
                    }}
                  >
                    <SelectTrigger id={`${base}-device`}>
                      <SelectValue
                        placeholder={t("datastore.add.devicePlaceholder")}
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {partitions.map((p) => (
                        <SelectItem key={p.uuid} value={p.uuid}>
                          {`${p.devpath ?? p.name} (${p.filesystem ?? ""}${
                            p.size === null ? "" : `, ${formatBytes(p.size)}`
                          })`}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
              )}
              {form.type === "s3" && (
                <>
                  <Field
                    label={t("datastore.add.s3Endpoint")}
                    htmlFor={`${base}-s3`}
                    hint={
                      endpoints.isSuccess && endpoints.data.length === 0
                        ? t("datastore.add.noEndpoints")
                        : undefined
                    }
                  >
                    <Select
                      value={form.s3Client}
                      onValueChange={(value) => {
                        setForm((prev) => ({
                          ...prev,
                          s3Client: value,
                          bucket: "",
                        }));
                      }}
                    >
                      <SelectTrigger id={`${base}-s3`}>
                        <SelectValue
                          placeholder={t("datastore.add.endpointPlaceholder")}
                        />
                      </SelectTrigger>
                      <SelectContent>
                        {(endpoints.data ?? []).map((e) => (
                          <SelectItem key={e.id} value={e.id}>
                            {e.id}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                  <Field
                    label={t("datastore.add.bucket")}
                    htmlFor={`${base}-bucket`}
                    hint={t("datastore.add.bucketHint")}
                  >
                    <Input
                      id={`${base}-bucket`}
                      list={`${base}-buckets`}
                      value={form.bucket}
                      disabled={form.s3Client === ""}
                      autoComplete="off"
                      spellCheck={false}
                      onChange={(e) => {
                        set("bucket", e.target.value);
                      }}
                    />
                    <datalist id={`${base}-buckets`}>
                      {(buckets.data ?? []).map((b) => (
                        <option key={b.name} value={b.name} />
                      ))}
                    </datalist>
                  </Field>
                </>
              )}
            </FieldGrid>
            <FieldGrid>
              <Field
                label={t("datastore.add.gcSchedule")}
                className="sm:col-span-2"
              >
                <ScheduleField
                  value={form.gcSchedule}
                  none={t("datastore.add.noSchedule")}
                  scheduled={t("datastore.add.onSchedule")}
                  onChange={(value) => {
                    set("gcSchedule", value);
                  }}
                />
              </Field>
              <Field
                label={t("datastore.add.pruneSchedule")}
                className="sm:col-span-2"
              >
                <ScheduleField
                  value={form.pruneSchedule}
                  none={t("datastore.add.noSchedule")}
                  scheduled={t("datastore.add.onSchedule")}
                  onChange={(value) => {
                    set("pruneSchedule", value);
                  }}
                />
              </Field>
              <Field
                label={t("datastore.add.comment")}
                htmlFor={`${base}-comment`}
                className="sm:col-span-2"
              >
                <Input
                  id={`${base}-comment`}
                  value={form.comment}
                  maxLength={128}
                  onChange={(e) => {
                    set("comment", e.target.value);
                  }}
                />
              </Field>
            </FieldGrid>
            {offersReuse && (
              <div className="space-y-3">
                <Button
                  variant="ghost"
                  size="sm"
                  aria-expanded={advanced}
                  onClick={() => {
                    setAdvanced(!advanced);
                  }}
                >
                  {t("datastore.add.advanced")}
                </Button>
                {advanced && (
                  <div className="space-y-3">
                    <CheckField
                      id={`${base}-reuse`}
                      label={t("datastore.add.reuse")}
                      hint={t("datastore.add.reuseHint")}
                      checked={form.reuse}
                      onCheckedChange={(on) => {
                        setForm((prev) => ({
                          ...prev,
                          reuse: on,
                          overwriteInUse: false,
                        }));
                      }}
                    />
                    {form.type === "s3" && (
                      <CheckField
                        id={`${base}-overwrite`}
                        label={t("datastore.add.overwriteInUse")}
                        checked={form.overwriteInUse}
                        disabled={!form.reuse}
                        onCheckedChange={(on) => {
                          set("overwriteInUse", on);
                        }}
                      />
                    )}
                  </div>
                )}
              </div>
            )}
          </div>
        ) : (
          <div className="space-y-3">
            <p className="text-sm text-muted-foreground">
              {t("datastore.add.pruneHint")}
            </p>
            <RetentionFields
              draft={form.retention}
              hideKeepAll
              idPrefix={`${base}-keep`}
              onChange={(patch) => {
                set("retention", { ...form.retention, ...patch });
              }}
            />
          </div>
        )}
        {create.error !== null && (
          <p className="text-sm text-destructive">{create.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={submit} disabled={!ready || create.isPending}>
            {create.isPending
              ? t("datastore.add.creating")
              : t("datastore.add.create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** A schedule that is off ("") or on, the builder opening on PBS's own "daily". */
function ScheduleField({
  value,
  none,
  scheduled,
  onChange,
}: {
  value: string;
  none: string;
  scheduled: string;
  onChange: (value: string) => void;
}) {
  const id = useId();
  return (
    <div className="space-y-2">
      <CheckField
        id={id}
        label={scheduled}
        checked={value !== ""}
        onCheckedChange={(on) => {
          onChange(on ? "daily" : "");
        }}
      />
      {value !== "" ? (
        <ScheduleBuilder value={value} onChange={onChange} />
      ) : (
        <p className="text-sm text-muted-foreground">{none}</p>
      )}
    </div>
  );
}
