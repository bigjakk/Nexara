import { useEffect, useId, useRef, useState, type ReactNode } from "react";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { usePBSEncryptionKeys } from "@/features/pbs-server/encryption-keys/pbs-key-queries";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  usePBSDatastores,
  usePBSServers,
  usePBSSnapshots,
} from "../api/backup-queries";
import {
  useCreateSyncJob,
  usePBSRemotes,
  useRemoteDatastores,
  useRemoteGroups,
  useRemoteNamespaces,
  useSyncJob,
  useUpdateSyncJob,
} from "../api/pbs-sync-queries";
import { maxDepthLimit, nsLabel } from "../lib/pbs-namespace";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import {
  isEmptySyncJobChange,
  newSyncJobForm,
  syncJobChange,
  syncJobCreateBody,
  syncJobForm,
  syncJobFormProblem,
  syncJobValueProblems,
  snapshotGroups,
  type SyncJobForm,
} from "../lib/sync-job";
import type { PBSSyncJobRead, SyncDirection } from "../types/pbs-sync";
import { GroupFilterEditor } from "./GroupFilterEditor";
import { PBSDatastoreOption } from "./PBSDatastoreOption";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";
import { ScheduleBuilder } from "./ScheduleBuilder";
import { SyncJobEncryptionTab } from "./SyncJobEncryptionTab";

/** What the dialog edits: a job, by its id, or a new one of a direction. */
export interface SyncJobTarget {
  jobId?: string | undefined;
  direction: SyncDirection;
}

interface SyncJobDialogProps {
  pbsId: string;
  target: SyncJobTarget;
  /** delete:backup on the server's scope, which Remove vanished takes. */
  canDelete: boolean;
  onClose: () => void;
}

/**
 * A sync job's editor, as PBS's own (www/window/SyncJobEdit.js). An edit reads
 * the job afresh and sends what changed with the digest of that read, so PBS
 * refuses it if the job changed since; Reload starts over from a new read.
 */
export function SyncJobDialog({
  pbsId,
  target,
  canDelete,
  onClose,
}: SyncJobDialogProps) {
  const { t } = useTranslation("backup");
  // A job the table has not read a configuration of is edited under its own
  // direction, which the dialog's read knows.
  const read = useSyncJob(pbsId, target.jobId ?? "").data;
  const push = (read?.config["sync-direction"] ?? target.direction) === "push";
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {target.jobId !== undefined
              ? t("syncJobs.dialog.edit", { id: target.jobId })
              : t(push ? "syncJobs.dialog.addPush" : "syncJobs.dialog.addPull")}
          </DialogTitle>
          <DialogDescription>
            {t(
              push
                ? "syncJobs.dialog.pushDescription"
                : "syncJobs.dialog.pullDescription",
            )}
          </DialogDescription>
        </DialogHeader>
        {target.jobId !== undefined ? (
          <EditSyncJob
            pbsId={pbsId}
            jobId={target.jobId}
            canDelete={canDelete}
            onClose={onClose}
          />
        ) : (
          <NewSyncJob
            pbsId={pbsId}
            direction={target.direction}
            canDelete={canDelete}
            onClose={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function NewSyncJob({
  pbsId,
  direction,
  canDelete,
  onClose,
}: {
  pbsId: string;
  direction: SyncDirection;
  canDelete: boolean;
  onClose: () => void;
}) {
  const servers = usePBSServers();
  if (servers.isPending) return <Skeleton className="h-48" />;
  const server = servers.data?.find((s) => s.id === pbsId);
  return (
    <SyncJobEditor
      pbsId={pbsId}
      serverName={server?.name ?? ""}
      opened={null}
      // Nexara's own token owns what the job syncs, where PBS's GUI fills in
      // the signed-in user (operator decision 3).
      initial={newSyncJobForm(direction, server?.token_id ?? "")}
      canDelete={canDelete}
      onClose={onClose}
    />
  );
}

function EditSyncJob({
  pbsId,
  jobId,
  canDelete,
  onClose,
}: {
  pbsId: string;
  jobId: string;
  canDelete: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const query = useSyncJob(pbsId, jobId);
  // The read the form is drawn from, and whose digest a save sends: the first
  // that lands after the dialog opened. A refetch never moves it; Reload does,
  // and the form starts over from the new read (generation keys it).
  const [opened, setOpened] = useState<PBSSyncJobRead | null>(null);
  const [generation, setGeneration] = useState(0);
  const [reloading, setReloading] = useState(false);
  const [reloadFailed, setReloadFailed] = useState(false);

  useEffect(() => {
    if (
      opened === null &&
      query.isSuccess &&
      query.isFetchedAfterMount &&
      !query.isFetching
    ) {
      setOpened(query.data);
    }
  }, [
    opened,
    query.isSuccess,
    query.isFetchedAfterMount,
    query.isFetching,
    query.data,
  ]);

  const reload = () => {
    setReloading(true);
    setReloadFailed(false);
    void query.refetch().then((res) => {
      setReloading(false);
      if (res.isSuccess) {
        setOpened(res.data);
        setGeneration((g) => g + 1);
      } else {
        setReloadFailed(true);
      }
    });
  };

  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">
          {t("syncJobs.dialog.readFailed")}
        </p>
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
  return (
    <SyncJobEditor
      key={generation}
      pbsId={pbsId}
      serverName=""
      opened={opened}
      initial={syncJobForm(opened.config)}
      canDelete={canDelete}
      onClose={onClose}
      reload={{ run: reload, pending: reloading, failed: reloadFailed }}
    />
  );
}

interface SyncJobEditorProps {
  pbsId: string;
  serverName: string;
  /** The read an edit started from; null for a new job. */
  opened: PBSSyncJobRead | null;
  initial: SyncJobForm;
  canDelete: boolean;
  onClose: () => void;
  reload?: { run: () => void; pending: boolean; failed: boolean };
}

/** The fields whose value can be wrong, and the message each shows. */
const FIELD_PROBLEMS = {
  id: "syncJobs.dialog.jobIdInvalid",
  transferLast: "syncJobs.dialog.transferLastInvalid",
  workerThreads: "syncJobs.dialog.workerThreadsInvalid",
} as const;

/** The value a select holds for "", which Radix cannot: no namespace is "/". */
const ROOT = "/";
/** The max depth select's every level. */
const FULL = "full";

function SyncJobEditor({
  pbsId,
  serverName,
  opened,
  initial,
  canDelete,
  onClose,
  reload,
}: SyncJobEditorProps) {
  const { t } = useTranslation("backup");
  const id = useId();
  const version = usePBSVersion(pbsId);
  const create = useCreateSyncJob();
  const update = useUpdateSyncJob();
  const settle = useSaveOutcome();
  const [form, setForm] = useState(initial);
  // A value set before the version was read is dropped when PBS turns out to
  // be too old for it, unless the job already used it.
  useEffect(() => {
    const noTransferLast =
      !pbsOffers(version, PBS_FEATURES.SYNC_TRANSFER_LAST) &&
      initial.transferLast === "";
    const noLocal =
      !pbsOffers(version, PBS_FEATURES.SYNC_LOCAL) && !initial.local;
    if (!noTransferLast && !noLocal) return;
    setForm((f) => ({
      ...f,
      ...(noTransferLast ? { transferLast: "" } : {}),
      ...(noLocal ? { local: false } : {}),
    }));
  }, [version, initial.transferLast, initial.local]);
  const [scheduled, setScheduled] = useState(initial.schedule !== "");
  const [schedule, setSchedule] = useState(initial.schedule || "hourly");
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const [tab, setTab] = useState("options");
  const [advanced, setAdvanced] = useState(false);
  // Set as Save is pressed, ahead of the render that shows it pending: a
  // second press would send the same digest, refused once the first is in.
  const sending = useRef(false);

  // The Encryption tab: on a server that has the keys (PBS 4.1.9), or for a job that names one.
  const offersKeys =
    pbsOffers(version, PBS_FEATURES.ENCRYPTION_KEYS) ||
    form.activeKey !== "" ||
    form.associatedKeys.length > 0;
  const keys = usePBSEncryptionKeys(pbsId, offersKeys);
  const can = usePBSServerCan(pbsId);
  const datastores = usePBSDatastores(pbsId);
  const remotes = usePBSRemotes(pbsId);
  const remote = form.local ? "" : form.remote.trim();
  const remoteStores = useRemoteDatastores(pbsId, remote);
  const remoteNamespaces = useRemoteNamespaces(
    pbsId,
    remote,
    form.remoteStore.trim(),
  );
  // What a group filter picks from: a pull's remote datastore, as the server
  // scans it, or this server's own (a local pull's source, a push's), from its
  // collected snapshots.
  const ownSource = form.local || form.direction === "push";
  const sourceStore =
    form.direction === "push" ? form.store : form.remoteStore.trim();
  const sourceNs = form.direction === "push" ? form.ns : form.remoteNs;
  const snapshots = usePBSSnapshots(
    pbsId,
    sourceStore,
    ownSource && sourceStore !== "",
  );
  const remoteGroups = useRemoteGroups(
    pbsId,
    ownSource ? "" : remote,
    form.remoteStore.trim(),
    form.remoteNs,
  );
  const groups = ownSource
    ? snapshots.data && snapshotGroups(snapshots.data, sourceStore, sourceNs)
    : remoteGroups.data?.map((g) => `${g["backup-type"]}/${g["backup-id"]}`);

  const patch = (next: Partial<SyncJobForm>) => {
    setForm((current) => ({ ...current, ...next }));
  };
  const fields: SyncJobForm = { ...form, schedule: scheduled ? schedule : "" };
  const push = form.direction === "push";
  const isEdit = opened !== null;
  // Namespaces came with PBS 2.2; a job that already names one shows them.
  const offersNamespaces =
    pbsOffers(version, PBS_FEATURES.NAMESPACES) ||
    form.ns !== "" ||
    form.remoteNs !== "" ||
    form.maxDepth !== "";
  // A field from the PBS version that has it, or one the job already sets.
  const offers = (floor: string, set: boolean) =>
    set || pbsOffers(version, floor);
  const change = isEdit ? syncJobChange(opened.config, fields) : null;
  const pending = create.isPending || update.isPending;
  const problem = syncJobFormProblem(fields);
  const wrong = syncJobValueProblems(fields);
  const fieldProblem = (field: keyof typeof FIELD_PROBLEMS) =>
    wrong[field] ? t(FIELD_PROBLEMS[field]) : undefined;
  // Its runs delete what the source no longer has: a job left with it takes
  // delete:backup, which the server asks for too.
  const vanishingWithout = fields.removeVanished && !canDelete;
  const ready =
    problem === null &&
    !vanishingWithout &&
    !(scheduled && schedule.trim() === "") &&
    (change === null || !isEmptySyncJobChange(change));

  const save = () => {
    if (!ready || stale || sending.current) return;
    sending.current = true;
    setError("");
    const release = () => {
      sending.current = false;
    };
    const failed = (err: unknown) => {
      setError(describeError(err) || t("syncJobs.dialog.saveFailed"));
    };
    if (opened === null) {
      const sent = create.mutateAsync({
        pbsId,
        body: syncJobCreateBody(fields),
      });
      sent.then(release, release);
      settle(sent, {
        action: t("syncJobs.dialog.adding", { server: serverName }),
        onSuccess: onClose,
        onError: failed,
      });
      return;
    }
    const jobId = opened.config.id;
    const moved = syncJobChange(opened.config, fields);
    const sent = update.mutateAsync({
      pbsId,
      jobId,
      change: opened.digest ? { ...moved, digest: opened.digest } : moved,
    });
    sent.then(release, release);
    settle(sent, {
      action: t("syncJobs.dialog.saving", { id: jobId }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409) {
          setStale(true);
          return;
        }
        failed(err);
      },
    });
  };

  const localStores = (datastores.data ?? []).map((d) => d.store);
  const localStoreLabel = (name: string): ReactNode => {
    const datastore = datastores.data?.find((d) => d.store === name);
    return datastore === undefined ? (
      name
    ) : (
      <PBSDatastoreOption datastore={datastore} />
    );
  };
  const limit = maxDepthLimit(form.ns, form.remoteNs);
  const depths = Array.from({ length: limit + 1 }, (_, i) => String(i));
  if (form.maxDepth !== "" && !depths.includes(form.maxDepth)) {
    depths.push(form.maxDepth);
  }

  return (
    <>
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="options">
            {t("syncJobs.dialog.optionsTab")}
          </TabsTrigger>
          <TabsTrigger value="groups">
            {t("syncJobs.groupFilter.tab")}
          </TabsTrigger>
          {offersKeys && (
            <TabsTrigger value="encryption">
              {t("syncJobs.encryption.tab")}
            </TabsTrigger>
          )}
        </TabsList>
        <TabsContent value="options" className="space-y-4 py-2">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-4">
              <Field id={`${id}-store`} label={t("syncJobs.dialog.localStore")}>
                {isEdit ? (
                  <Input id={`${id}-store`} value={form.store} disabled />
                ) : (
                  <ScanSelect
                    id={`${id}-store`}
                    options={localStores}
                    label={localStoreLabel}
                    failed={datastores.isError}
                    value={form.store}
                    onChange={(store) => {
                      patch({
                        store,
                        ns: "",
                        ...(form.local && form.remoteStore === store
                          ? { remoteStore: "", remoteNs: "" }
                          : {}),
                      });
                    }}
                  />
                )}
              </Field>
              {offersNamespaces && (
                <Field id={`${id}-ns`} label={t("syncJobs.dialog.localNs")}>
                  <PBSNamespaceSelect
                    id={`${id}-ns`}
                    pbsId={pbsId}
                    store={form.store}
                    value={form.ns}
                    onChange={(ns) => {
                      patch({ ns });
                    }}
                  />
                </Field>
              )}
              <Field
                id={`${id}-owner`}
                label={t(
                  push
                    ? "syncJobs.dialog.localUser"
                    : "syncJobs.dialog.localOwner",
                )}
                hint={t("syncJobs.dialog.ownerHint")}
              >
                <Input
                  id={`${id}-owner`}
                  value={form.owner}
                  placeholder="root@pam"
                  onChange={(e) => {
                    patch({ owner: e.target.value });
                  }}
                />
              </Field>
              <div className="space-y-2">
                <div className="flex items-center gap-2">
                  <Checkbox
                    id={`${id}-scheduled`}
                    checked={scheduled}
                    onCheckedChange={(checked) => {
                      setScheduled(checked === true);
                    }}
                  />
                  <Label htmlFor={`${id}-scheduled`} className="font-normal">
                    {t("syncJobs.dialog.scheduled")}
                  </Label>
                </div>
                {scheduled ? (
                  <ScheduleBuilder value={schedule} onChange={setSchedule} />
                ) : (
                  <p className="text-sm text-muted-foreground">
                    {t("syncJobs.dialog.noSchedule")}
                  </p>
                )}
              </div>
              <Field
                id={`${id}-rate`}
                label={t("syncJobs.dialog.rateLimit")}
                hint={t("syncJobs.dialog.rateHint")}
              >
                <Input
                  id={`${id}-rate`}
                  value={form.local ? "" : form.rate}
                  disabled={form.local}
                  maxLength={64}
                  onChange={(e) => {
                    patch({ rate: e.target.value });
                  }}
                />
              </Field>
            </div>

            <div className="space-y-4">
              {!push && offers(PBS_FEATURES.SYNC_LOCAL, form.local) && (
                <Field
                  id={`${id}-location`}
                  label={t("syncJobs.dialog.location")}
                >
                  <Select
                    value={form.local ? "local" : "remote"}
                    onValueChange={(where) => {
                      // As PBS's editor clears them on the switch.
                      patch({
                        local: where === "local",
                        remote: "",
                        remoteStore: "",
                        remoteNs: "",
                        rate: "",
                      });
                    }}
                  >
                    <SelectTrigger id={`${id}-location`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="remote">
                        {t("syncJobs.dialog.locationRemote")}
                      </SelectItem>
                      <SelectItem value="local">
                        {t("syncJobs.dialog.locationLocal")}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
              )}
              {!form.local && (
                <Field
                  id={`${id}-remote`}
                  label={t(
                    push
                      ? "syncJobs.dialog.targetRemote"
                      : "syncJobs.dialog.sourceRemote",
                  )}
                >
                  <ScanSelect
                    id={`${id}-remote`}
                    options={remotes.data?.map((r) => r.name)}
                    failed={remotes.isError}
                    value={form.remote}
                    onChange={(next) => {
                      patch({ remote: next, remoteStore: "", remoteNs: "" });
                    }}
                  />
                </Field>
              )}
              <Field
                id={`${id}-remote-store`}
                label={t(
                  push
                    ? "syncJobs.dialog.targetStore"
                    : "syncJobs.dialog.sourceStore",
                )}
              >
                <ScanSelect
                  id={`${id}-remote-store`}
                  options={
                    form.local
                      ? localStores.filter((s) => s !== form.store)
                      : remoteStores.data?.map((s) => s.store)
                  }
                  label={form.local ? localStoreLabel : undefined}
                  failed={
                    form.local ? datastores.isError : remoteStores.isError
                  }
                  disabled={!form.local && remote === ""}
                  value={form.remoteStore}
                  onChange={(remoteStore) => {
                    patch({ remoteStore, remoteNs: "" });
                  }}
                />
              </Field>
              {offersNamespaces && (
                <Field
                  id={`${id}-remote-ns`}
                  label={t(
                    push
                      ? "syncJobs.dialog.targetNs"
                      : "syncJobs.dialog.sourceNs",
                  )}
                >
                  {form.local ? (
                    <PBSNamespaceSelect
                      id={`${id}-remote-ns`}
                      pbsId={pbsId}
                      store={form.remoteStore}
                      value={form.remoteNs}
                      onChange={(remoteNs) => {
                        patch({ remoteNs });
                      }}
                    />
                  ) : (
                    <ScanSelect
                      id={`${id}-remote-ns`}
                      options={remoteNamespaces.data?.map((n) => n.ns)}
                      failed={remoteNamespaces.isError}
                      disabled={form.remoteStore.trim() === ""}
                      root={nsLabel("")}
                      value={form.remoteNs}
                      onChange={(remoteNs) => {
                        patch({ remoteNs });
                      }}
                    />
                  )}
                </Field>
              )}
              {offersNamespaces && (
                <Field id={`${id}-depth`} label={t("syncJobs.dialog.maxDepth")}>
                  <Select
                    value={form.maxDepth === "" ? FULL : form.maxDepth}
                    onValueChange={(depth) => {
                      patch({ maxDepth: depth === FULL ? "" : depth });
                    }}
                  >
                    <SelectTrigger id={`${id}-depth`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={FULL}>
                        {t("syncJobs.dialog.maxDepthFull")}
                      </SelectItem>
                      {depths.map((depth) => (
                        <SelectItem key={depth} value={depth}>
                          {depth}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
              )}
              <Flag
                id={`${id}-vanished`}
                label={t("syncJobs.dialog.removeVanished")}
                hint={t(
                  canDelete
                    ? "syncJobs.dialog.removeVanishedHint"
                    : "syncJobs.dialog.removeVanishedNeedsDelete",
                )}
                checked={form.removeVanished}
                disabled={!canDelete && !form.removeVanished}
                onChange={(on) => {
                  patch({ removeVanished: on });
                }}
              />
            </div>
          </div>
          <Field id={`${id}-comment`} label={t("syncJobs.dialog.comment")}>
            <Input
              id={`${id}-comment`}
              value={form.comment}
              maxLength={128}
              onChange={(e) => {
                patch({ comment: e.target.value });
              }}
            />
          </Field>
          <Flag
            id={`${id}-advanced`}
            label={t("syncJobs.dialog.advanced")}
            checked={advanced}
            onChange={setAdvanced}
          />
          {(advanced || Object.values(wrong).some(Boolean)) && (
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-4">
                <Field
                  id={`${id}-job-id`}
                  label={t("syncJobs.dialog.jobId")}
                  error={fieldProblem("id")}
                >
                  <Input
                    id={`${id}-job-id`}
                    value={form.id}
                    disabled={isEdit}
                    maxLength={32}
                    placeholder={t("syncJobs.dialog.jobIdAuto")}
                    onChange={(e) => {
                      patch({ id: e.target.value });
                    }}
                  />
                </Field>
                {offers(
                  PBS_FEATURES.SYNC_TRANSFER_LAST,
                  initial.transferLast !== "",
                ) && (
                  <Field
                    id={`${id}-transfer-last`}
                    label={t("syncJobs.dialog.transferLast")}
                    error={fieldProblem("transferLast")}
                    hint={t("syncJobs.dialog.transferLastHint")}
                  >
                    <Input
                      id={`${id}-transfer-last`}
                      type="number"
                      min={1}
                      value={form.transferLast}
                      placeholder={t("syncJobs.dialog.transferLastAll")}
                      onChange={(e) => {
                        patch({ transferLast: e.target.value });
                      }}
                    />
                  </Field>
                )}
                {offers(
                  PBS_FEATURES.SYNC_WORKER_THREADS,
                  initial.workerThreads !== "",
                ) && (
                  <Field
                    id={`${id}-workers`}
                    label={t("syncJobs.dialog.workerThreads")}
                    error={fieldProblem("workerThreads")}
                  >
                    <Input
                      id={`${id}-workers`}
                      type="number"
                      min={1}
                      max={32}
                      value={form.workerThreads}
                      placeholder="1"
                      onChange={(e) => {
                        patch({ workerThreads: e.target.value });
                      }}
                    />
                  </Field>
                )}
                {!push &&
                  offers(
                    PBS_FEATURES.SYNC_RESYNC_CORRUPT,
                    initial.resyncCorrupt,
                  ) && (
                    <Flag
                      id={`${id}-resync`}
                      label={t("syncJobs.dialog.resyncCorrupt")}
                      hint={t("syncJobs.dialog.resyncCorruptHint")}
                      checked={form.resyncCorrupt}
                      onChange={(on) => {
                        patch({ resyncCorrupt: on });
                      }}
                    />
                  )}
              </div>
              <div className="space-y-4">
                {offers(
                  PBS_FEATURES.SYNC_ENCRYPTED_VERIFIED_ONLY,
                  initial.encryptedOnly || initial.verifiedOnly,
                ) && (
                  <>
                    <Flag
                      id={`${id}-encrypted`}
                      label={t("syncJobs.dialog.encryptedOnly")}
                      hint={t("syncJobs.dialog.encryptedOnlyHint")}
                      checked={form.encryptedOnly}
                      onChange={(on) => {
                        patch({ encryptedOnly: on });
                      }}
                    />
                    <Flag
                      id={`${id}-verified`}
                      label={t("syncJobs.dialog.verifiedOnly")}
                      hint={t("syncJobs.dialog.verifiedOnlyHint")}
                      checked={form.verifiedOnly}
                      onChange={(on) => {
                        patch({ verifiedOnly: on });
                      }}
                    />
                  </>
                )}
                {offers(PBS_FEATURES.SYNC_RUN_ON_MOUNT, initial.runOnMount) && (
                  <Flag
                    id={`${id}-run-on-mount`}
                    label={t("syncJobs.dialog.runOnMount")}
                    hint={t("syncJobs.dialog.runOnMountHint")}
                    checked={form.runOnMount}
                    onChange={(on) => {
                      // PBS's editor clears Unmount when done with it.
                      patch({
                        runOnMount: on,
                        unmountOnDone: on && form.unmountOnDone,
                      });
                    }}
                  />
                )}
                {offers(
                  PBS_FEATURES.SYNC_UNMOUNT_ON_DONE,
                  initial.unmountOnDone,
                ) && (
                  <Flag
                    id={`${id}-unmount`}
                    label={t("syncJobs.dialog.unmountOnDone")}
                    hint={t("syncJobs.dialog.unmountOnDoneHint")}
                    checked={form.unmountOnDone}
                    disabled={!form.runOnMount}
                    onChange={(on) => {
                      patch({ unmountOnDone: on });
                    }}
                  />
                )}
              </div>
            </div>
          )}
        </TabsContent>
        <TabsContent value="groups" className="py-2">
          <GroupFilterEditor
            rows={form.groupFilters}
            onChange={(groupFilters) => {
              patch({ groupFilters });
            }}
            groups={groups}
            groupsFailed={ownSource ? snapshots.isError : remoteGroups.isError}
          />
        </TabsContent>
        {offersKeys && (
          <TabsContent value="encryption" className="py-2">
            <SyncJobEncryptionTab
              form={form}
              keys={keys}
              canManage={can.server("manage", "pbs")}
              onChange={patch}
            />
          </TabsContent>
        )}
      </Tabs>

      {stale && reload && (
        <p className="text-sm text-destructive">
          {t("syncJobs.dialog.stale")}{" "}
          <Button
            variant="link"
            size="sm"
            className="h-auto p-0"
            disabled={reload.pending}
            onClick={reload.run}
          >
            {t("syncJobs.dialog.reload")}
          </Button>
        </p>
      )}
      {reload?.failed && (
        <p className="text-sm text-destructive">
          {t("syncJobs.dialog.readFailed")}
        </p>
      )}
      {error && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button disabled={!ready || stale || pending} onClick={save}>
          {pending ? t("common:saving") : t("common:save")}
        </Button>
      </DialogFooter>
    </>
  );
}

/** A checkbox, its label, and a line of help under it. */
function Flag({
  id,
  label,
  hint,
  checked,
  disabled = false,
  onChange,
}: {
  id: string;
  label: string;
  hint?: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <Checkbox
          id={id}
          checked={checked}
          disabled={disabled}
          onCheckedChange={(value) => {
            onChange(value === true);
          }}
        />
        <Label htmlFor={id} className="font-normal">
          {label}
        </Label>
      </div>
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  );
}

/** A labelled field, with a line of help under it. */
function Field({
  id,
  label,
  hint,
  error,
  children,
}: {
  id: string;
  label: string;
  hint?: string;
  /** What is wrong with the value, shown in its place. */
  error?: string | undefined;
  children: ReactNode;
}) {
  return (
    <div className="space-y-2">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {error ? (
        <p className="text-xs text-destructive">{error}</p>
      ) : (
        hint && <p className="text-xs text-muted-foreground">{hint}</p>
      )}
    </div>
  );
}

/**
 * One of what a read listed, or, when the read failed, typed in: a remote's
 * scans need the server to reach the remote. A value the list lacks still
 * shows. With `root`, "" is an option of its own, so labelled.
 */
function ScanSelect({
  id,
  options,
  label,
  failed,
  value,
  onChange,
  disabled = false,
  root,
}: {
  id: string;
  /** Undefined while the read runs. */
  options: readonly string[] | undefined;
  /** How an option shows; its value when left out. */
  label?: ((option: string) => ReactNode) | undefined;
  failed: boolean;
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  root?: string;
}) {
  const { t } = useTranslation("backup");
  if (failed) {
    return (
      <>
        <Input
          id={id}
          value={value}
          disabled={disabled}
          placeholder={root}
          onChange={(e) => {
            onChange(e.target.value);
          }}
        />
        <p className="text-xs text-muted-foreground">
          {t("syncJobs.dialog.scanFailed")}
        </p>
      </>
    );
  }
  const listed = (options ?? []).filter((o) => o !== "");
  const shown =
    value === "" || listed.includes(value) ? listed : [...listed, value];
  return (
    <Select
      value={value === "" ? (root === undefined ? "" : ROOT) : value}
      onValueChange={(next) => {
        onChange(next === ROOT ? "" : next);
      }}
      disabled={disabled}
    >
      <SelectTrigger id={id}>
        <SelectValue placeholder={t("syncJobs.dialog.pick")} />
      </SelectTrigger>
      <SelectContent>
        {root !== undefined && <SelectItem value={ROOT}>{root}</SelectItem>}
        {shown.map((option) => (
          <SelectItem key={option} value={option}>
            {label === undefined ? option : label(option)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
