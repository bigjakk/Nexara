import {
  CheckField,
  Field,
  FieldGrid,
  TextArea,
} from "@/components/page/Field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  NOTES_TEMPLATE_VARIABLES,
  type BackupJobOptionErrors,
  type BackupJobOptionSupport,
  type BackupJobOptionsDraft,
  type ChangeDetection,
  type MailWhen,
  type NotifyMode,
} from "../lib/backup-job-options";
import { RETENTION_KEYS } from "../lib/prune-summary";

/*
 * The job dialog's Notifications, Retention, Note Template and Advanced tabs,
 * as Proxmox VE's own job editor has them. The dialog holds the draft; each
 * tab shows its part and hands back what changed.
 */

interface OptionTabProps {
  draft: BackupJobOptionsDraft;
  onChange: (patch: Partial<BackupJobOptionsDraft>) => void;
  errors: BackupJobOptionErrors;
}

const NOTIFY_HINTS: Record<NotifyMode, string> = {
  "notification-system":
    "Proxmox's notification targets and matchers decide who hears about each run.",
  "legacy-sendmail": "Each run is emailed through the node's sendmail.",
  none: "Nobody is told about this job's runs.",
};

export function BackupJobNotificationsTab({
  draft,
  onChange,
  support,
}: Omit<OptionTabProps, "errors"> & { support: BackupJobOptionSupport }) {
  // Before Proxmox VE 8.1 recipients were the only setting.
  const showMail =
    draft.notify === "legacy-sendmail" || !support.notificationMode;
  return (
    <div className="space-y-4">
      {support.notificationMode && (
        <Field
          label="Notify"
          htmlFor="backup-notify"
          hint={NOTIFY_HINTS[draft.notify]}
        >
          <Select
            value={draft.notify}
            onValueChange={(v) => {
              onChange({ notify: v as NotifyMode });
            }}
          >
            <SelectTrigger id="backup-notify">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="notification-system">
                Notification system
              </SelectItem>
              <SelectItem value="legacy-sendmail">
                Email with sendmail (legacy)
              </SelectItem>
              {support.notifyNone && <SelectItem value="none">None</SelectItem>}
            </SelectContent>
          </Select>
        </Field>
      )}
      {showMail && (
        <FieldGrid>
          <Field
            label="Recipients"
            htmlFor="backup-mailto"
            hint="Email addresses or Proxmox users, separated by commas."
          >
            <Input
              id="backup-mailto"
              value={draft.mailto}
              onChange={(e) => {
                onChange({ mailto: e.target.value });
              }}
              placeholder="admin@example.com"
            />
          </Field>
          <Field label="When" htmlFor="backup-mail-when">
            <Select
              value={draft.mailWhen}
              onValueChange={(v) => {
                onChange({ mailWhen: v as MailWhen });
              }}
            >
              <SelectTrigger id="backup-mail-when">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="always">Always</SelectItem>
                <SelectItem value="failure">On failure only</SelectItem>
              </SelectContent>
            </Select>
          </Field>
        </FieldGrid>
      )}
    </div>
  );
}

export function BackupJobRetentionTab({
  draft,
  onChange,
  errors,
}: OptionTabProps) {
  return (
    <div className="space-y-4">
      <CheckField
        id="backup-keep-all"
        label="Keep all backups"
        checked={draft.keepAll}
        onCheckedChange={(keepAll) => {
          onChange({ keepAll });
        }}
      />
      <FieldGrid className="sm:grid-cols-3">
        {RETENTION_KEYS.map(([key, word]) => (
          <Field
            key={key}
            label={`Keep ${word}`}
            htmlFor={`backup-${key}`}
            error={draft.keepAll ? undefined : errors.keep?.[key]}
          >
            <Input
              id={`backup-${key}`}
              inputMode="numeric"
              disabled={draft.keepAll}
              value={draft.keep[key]}
              onChange={(e) => {
                onChange({ keep: { ...draft.keep, [key]: e.target.value } });
              }}
            />
          </Field>
        ))}
      </FieldGrid>
      <p className="text-xs text-muted-foreground">
        Left empty, the storage&apos;s retention applies.
      </p>
    </div>
  );
}

export function BackupJobNoteTemplateTab({
  draft,
  onChange,
  errors,
}: OptionTabProps) {
  return (
    <Field
      label="Backup notes"
      htmlFor="backup-notes"
      error={errors.notes}
      hint={
        <>
          Added to each backup this job makes. Variables:{" "}
          {NOTES_TEMPLATE_VARIABLES.map((v) => `{{${v}}}`).join(", ")}.
        </>
      }
    >
      <TextArea
        id="backup-notes"
        rows={4}
        value={draft.notes}
        onChange={(e) => {
          onChange({ notes: e.target.value });
        }}
      />
    </Field>
  );
}

const DEFAULT_DETECTION = "__default__";

export function BackupJobAdvancedTab({
  draft,
  onChange,
  errors,
  isCreate,
  support,
  zstdApplies,
  fleecingStorages,
}: OptionTabProps & {
  isCreate: boolean;
  support: BackupJobOptionSupport;
  /** Zstd threads count only for zstd compression to a non-PBS storage. */
  zstdApplies: boolean;
  fleecingStorages: string[];
}) {
  const storages =
    draft.fleecingStorage !== "" &&
    !fleecingStorages.includes(draft.fleecingStorage)
      ? [draft.fleecingStorage, ...fleecingStorages]
      : fleecingStorages;
  const integerField = (
    key: "bwlimit" | "zstd" | "maxWorkers",
    id: string,
    label: string,
    hint: string,
    disabled = false,
  ) => (
    <Field label={label} htmlFor={id} hint={hint} error={errors[key]}>
      <Input
        id={id}
        inputMode="numeric"
        placeholder="Default"
        disabled={disabled}
        value={draft[key]}
        onChange={(e) => {
          const value = e.target.value;
          onChange(
            key === "bwlimit"
              ? { bwlimit: value }
              : key === "zstd"
                ? { zstd: value }
                : { maxWorkers: value },
          );
        }}
      />
    </Field>
  );
  return (
    <div className="space-y-4">
      <FieldGrid>
        {isCreate && (
          <Field
            label="Job ID"
            htmlFor="backup-job-id"
            error={errors.jobId}
            hint="Notification matchers can match on it. Blank makes one."
          >
            <Input
              id="backup-job-id"
              value={draft.jobId}
              onChange={(e) => {
                onChange({ jobId: e.target.value });
              }}
            />
          </Field>
        )}
        {integerField(
          "bwlimit",
          "backup-bwlimit",
          "Bandwidth limit (KiB/s)",
          "0 is no limit.",
        )}
        {integerField(
          "zstd",
          "backup-zstd",
          "Zstd threads",
          "0 uses half the cores.",
          !zstdApplies,
        )}
        {support.performance &&
          integerField(
            "maxWorkers",
            "backup-max-workers",
            "IO workers",
            "VMs only, 1 to 256.",
          )}
      </FieldGrid>
      {support.fleecing && (
        <FieldGrid>
          <CheckField
            id="backup-fleecing"
            label="Fleecing"
            hint="VMs only: a write cache on fast storage that eases IO inside the guest during the backup."
            checked={draft.fleecing}
            onCheckedChange={(fleecing) => {
              onChange({ fleecing });
            }}
          />
          <Field
            label="Fleecing storage"
            htmlFor="backup-fleecing-storage"
            error={draft.fleecing ? errors.fleecingStorage : undefined}
          >
            <Select
              value={draft.fleecingStorage}
              disabled={!draft.fleecing}
              onValueChange={(fleecingStorage) => {
                onChange({ fleecingStorage });
              }}
            >
              <SelectTrigger id="backup-fleecing-storage">
                <SelectValue placeholder="Select a storage" />
              </SelectTrigger>
              <SelectContent>
                {storages.map((s) => (
                  <SelectItem key={s} value={s}>
                    {s}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </FieldGrid>
      )}
      <FieldGrid>
        <CheckField
          id="backup-repeat-missed"
          label="Repeat missed"
          hint="Run as soon as possible when a run was missed, e.g. while the node was off."
          checked={draft.repeatMissed}
          onCheckedChange={(repeatMissed) => {
            onChange({ repeatMissed });
          }}
        />
        {support.changeDetection && (
          <Field
            label="PBS change detection"
            htmlFor="backup-change-detection"
            hint="For containers backed up to Proxmox Backup Server."
          >
            <Select
              value={draft.changeDetection || DEFAULT_DETECTION}
              onValueChange={(v) => {
                onChange({
                  changeDetection: (v === DEFAULT_DETECTION
                    ? ""
                    : v) as ChangeDetection,
                });
              }}
            >
              <SelectTrigger id="backup-change-detection">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={DEFAULT_DETECTION}>Default</SelectItem>
                {draft.changeDetection === "legacy" && (
                  <SelectItem value="legacy">Legacy</SelectItem>
                )}
                <SelectItem value="data">Data</SelectItem>
                <SelectItem value="metadata">Metadata</SelectItem>
              </SelectContent>
            </Select>
          </Field>
        )}
      </FieldGrid>
      <p className="text-xs text-muted-foreground">
        Empty fields use the node&apos;s vzdump.conf or Proxmox&apos;s default.
      </p>
    </div>
  );
}
