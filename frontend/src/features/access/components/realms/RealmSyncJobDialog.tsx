import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { CheckField, Field } from "@/components/page/Field";
import { selectClass } from "@/components/realms/RealmShell";
import { REMOVE_VANISHED } from "@/components/realms/realm-forms";
import { ScheduleBuilder } from "@/features/backup/components/ScheduleBuilder";
import { ScheduleSimulatorDialog } from "@/features/backup/components/ScheduleSimulatorDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useAccessDomains } from "../../api/access-queries";
import {
  useCreateRealmSyncJob,
  useRealmSyncDefaults,
  useUpdateRealmSyncJob,
  type RealmSyncJob,
} from "../../api/realm-sync-job-queries";
import {
  draftWithDefaults,
  jobChangeBody,
  jobCreateBody,
  jobDraft,
  type JobDraft,
} from "../../lib/realm-sync-job-forms";
import { SelfCredentialConfirm } from "../SelfCredentialConfirm";
import { isOverridable } from "../selfCredentialRefusal";

const VANISHED_LABEL = {
  acl: "realms.details.vanishedAcl",
  entry: "realms.details.vanishedEntry",
  properties: "realms.details.vanishedProperties",
} as const;

/** A new job's id as Proxmox's editor makes one: a name nobody types. */
function newJobId() {
  return `realmsync-${crypto.randomUUID().slice(0, 13)}`;
}

/** Proxmox's Add and Edit Realm Sync Job (dc/RealmSyncJob.js). */
export function RealmSyncJobDialog({
  clusterId,
  job,
  onClose,
}: {
  clusterId: string;
  /** The job edited; null adds one. */
  job: RealmSyncJob | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const realms = useAccessDomains(clusterId);
  const create = useCreateRealmSyncJob(clusterId);
  const update = useUpdateRealmSyncJob(clusterId, job?.id ?? "");
  const defaultsOf = useRealmSyncDefaults(clusterId);
  const settle = useSaveOutcome();
  const sending = useRef(false);
  const [draft, setDraft] = useState<JobDraft>(() => jobDraft(job));
  const [error, setError] = useState("");
  const [override, setOverride] = useState<string | null>(null);
  const directories = (realms.data ?? []).filter(
    (r) => r.type === "ldap" || r.type === "ad",
  );
  const patch = (next: Partial<JobDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };

  const body = job === null ? null : jobChangeBody(job, draft);
  const unchanged = body !== null && Object.keys(body).length === 0;
  const complete =
    draft.realm !== "" && draft.schedule.trim() !== "" && draft.scope !== "";
  const pending = create.isPending || update.isPending;

  // The id is made once, so a save sent again with force is the same job.
  const newId = useRef(newJobId());
  const save = (force: boolean) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const sent =
      job === null
        ? create.mutateAsync({
            body: jobCreateBody(newId.current, draft),
            force,
          })
        : update.mutateAsync({ body: body ?? {}, force });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("realms.jobs.saving"),
      onSuccess: onClose,
      onError: (err) => {
        if (!force && isOverridable(err)) {
          setOverride(err.message);
          return;
        }
        setOverride(null);
        setError(describeError(err) || t("realms.jobs.saveFailed"));
      },
    });
  };

  const pickRealm = (realm: string) => {
    patch({ realm });
    if (realm === "") return;
    defaultsOf(realm).then(
      (read) => {
        setDraft((d) =>
          d.realm === realm
            ? draftWithDefaults(d, realm, read["sync-defaults-options"])
            : d,
        );
      },
      () => undefined,
    );
  };

  return (
    <>
      <Dialog
        open={override === null}
        onOpenChange={(open) => {
          if (!open) onClose();
        }}
      >
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>
              {job === null
                ? t("realms.jobs.addTitle")
                : t("realms.jobs.editTitle", { id: job.id })}
            </DialogTitle>
            <DialogDescription>
              {t("realms.jobs.defaultsHint")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <Field label={t("realms.realm")} htmlFor="realm-job-realm">
              {job === null ? (
                <select
                  id="realm-job-realm"
                  className={selectClass}
                  value={draft.realm}
                  onChange={(e) => {
                    pickRealm(e.target.value);
                  }}
                >
                  <option value="" disabled>
                    {t("realms.jobs.chooseRealm")}
                  </option>
                  {directories.map((r) => (
                    <option key={r.realm} value={r.realm}>
                      {r.realm}
                    </option>
                  ))}
                </select>
              ) : (
                <p className="font-mono text-sm">{job.realm}</p>
              )}
            </Field>
            <div className="space-y-2">
              <Label>{t("realms.jobs.schedule")}</Label>
              <ScheduleBuilder
                value={draft.schedule}
                onChange={(schedule) => {
                  patch({ schedule });
                }}
              />
              <ScheduleSimulatorDialog
                clusterId={clusterId}
                schedule={draft.schedule}
                variant="button"
              />
            </div>
            <CheckField
              id="realm-job-enabled"
              label={t("realms.jobs.enable")}
              checked={draft.enabled}
              onCheckedChange={(enabled) => {
                patch({ enabled });
              }}
            />
            <Field label={t("realms.details.scope")} htmlFor="realm-job-scope">
              <select
                id="realm-job-scope"
                className={selectClass}
                value={draft.scope}
                onChange={(e) => {
                  const v = e.target.value;
                  patch({
                    scope:
                      v === "users" || v === "groups" || v === "both" ? v : "",
                  });
                }}
              >
                <option value="" disabled>
                  {t("realms.sync.scopeChoose")}
                </option>
                <option value="users">{t("realms.details.scopeUsers")}</option>
                <option value="groups">
                  {t("realms.details.scopeGroups")}
                </option>
                <option value="both">{t("realms.details.scopeBoth")}</option>
              </select>
            </Field>
            <Field
              label={t("realms.details.enableNew")}
              htmlFor="realm-job-enable-new"
            >
              <select
                id="realm-job-enable-new"
                className={selectClass}
                value={draft.enableNew}
                onChange={(e) => {
                  patch({
                    enableNew:
                      e.target.value === ""
                        ? ""
                        : e.target.value === "true"
                          ? "true"
                          : "false",
                  });
                }}
              >
                <option value="">{t("realms.details.yesDefault")}</option>
                <option value="true">{t("common:yes")}</option>
                <option value="false">{t("common:no")}</option>
              </select>
            </Field>
            <div className="space-y-2">
              <p className="text-sm font-medium">
                {t("realms.details.removeVanished")}
              </p>
              {REMOVE_VANISHED.map((option) => (
                <CheckField
                  key={option}
                  id={`realm-job-vanished-${option}`}
                  label={t(VANISHED_LABEL[option])}
                  checked={draft.removeVanished.has(option)}
                  onCheckedChange={(checked) => {
                    const next = new Set(draft.removeVanished);
                    if (checked) next.add(option);
                    else next.delete(option);
                    patch({ removeVanished: next });
                  }}
                />
              ))}
            </div>
            <Field label={t("realms.jobs.comment")} htmlFor="realm-job-comment">
              <Input
                id="realm-job-comment"
                value={draft.comment}
                onChange={(e) => {
                  patch({ comment: e.target.value });
                }}
              />
            </Field>
          </div>
          {error !== "" && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              {t("common:cancel")}
            </Button>
            <Button
              disabled={!complete || unchanged || pending}
              onClick={() => {
                save(false);
              }}
            >
              {job === null ? t("realms.form.add") : t("realms.form.save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {override !== null && (
        <SelfCredentialConfirm
          title={t("realms.jobs.overrideTitle")}
          message={override}
          confirmValue={draft.realm}
          actionLabel={t("realms.jobs.overrideAction")}
          pending={pending}
          onCancel={() => {
            setOverride(null);
          }}
          onConfirm={() => {
            save(true);
          }}
        />
      )}
    </>
  );
}
