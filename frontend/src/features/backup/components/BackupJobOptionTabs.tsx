import { useTranslation } from "react-i18next";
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
  notesTemplateVariables,
  notesUidFailsSomewhere,
  type BackupJobOptionErrors,
  type BackupJobOptionSupport,
  type BackupJobOptionsDraft,
  type ChangeDetection,
  type MailWhen,
  type NotifyMode,
} from "../lib/backup-job-options";
import { RetentionFields } from "./RetentionFields";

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

export function BackupJobNotificationsTab({
  draft,
  onChange,
  support,
}: Omit<OptionTabProps, "errors"> & { support: BackupJobOptionSupport }) {
  const { t } = useTranslation("backup");
  // Before Proxmox VE 8.1 recipients were the only setting.
  const showMail =
    draft.notify === "legacy-sendmail" || !support.notificationMode;
  return (
    <div className="space-y-4">
      {support.notificationMode && (
        <Field
          label={t("backupJobDialog.notify")}
          htmlFor="backup-notify"
          hint={t(`backupJobDialog.notifyHints.${draft.notify}`)}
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
                {t("backupJobDialog.notifySystem")}
              </SelectItem>
              <SelectItem value="legacy-sendmail">
                {t("backupJobDialog.notifySendmail")}
              </SelectItem>
              {support.notifyNone && (
                <SelectItem value="none">{t("common:none")}</SelectItem>
              )}
            </SelectContent>
          </Select>
        </Field>
      )}
      {showMail && (
        <FieldGrid>
          <Field
            label={t("backupJobDialog.recipients")}
            htmlFor="backup-mailto"
            hint={t("backupJobDialog.recipientsHint")}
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
          <Field label={t("backupJobDialog.when")} htmlFor="backup-mail-when">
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
                <SelectItem value="always">
                  {t("backupJobDialog.always")}
                </SelectItem>
                <SelectItem value="failure">
                  {t("backupJobDialog.onFailure")}
                </SelectItem>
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
  locked = false,
}: OptionTabProps & { locked?: boolean }) {
  const { t } = useTranslation("backup");
  return (
    <div className="space-y-4">
      <RetentionFields
        draft={draft}
        onChange={onChange}
        errors={errors.keep}
        disabled={locked}
      />
      <p className="text-xs text-muted-foreground">
        {locked
          ? t("backupJobDialog.retentionLocked")
          : t("backupJobDialog.retentionHint")}
      </p>
    </div>
  );
}

export function BackupJobNoteTemplateTab({
  draft,
  onChange,
  errors,
  support,
}: OptionTabProps & { support: BackupJobOptionSupport }) {
  const { t } = useTranslation("backup");
  return (
    <Field
      label={t("backupJobDialog.notes")}
      htmlFor="backup-notes"
      error={errors.notes}
      warning={
        notesUidFailsSomewhere(draft.notes, support)
          ? t("backupJobDialog.notesUidWarning", { variable: "{{uid}}" })
          : undefined
      }
      hint={t("backupJobDialog.notesHint", {
        variables: notesTemplateVariables(support)
          .map((v) => `{{${v}}}`)
          .join(", "),
      })}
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
  const { t } = useTranslation("backup");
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
        placeholder={t("backupJobDialog.default")}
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
            label={t("backupJobDialog.jobId")}
            htmlFor="backup-job-id"
            error={errors.jobId}
            hint={t("backupJobDialog.jobIdHint")}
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
          t("backupJobDialog.bwlimit"),
          t("backupJobDialog.bwlimitHint"),
        )}
        {integerField(
          "zstd",
          "backup-zstd",
          t("backupJobDialog.zstd"),
          t("backupJobDialog.zstdHint"),
          !zstdApplies,
        )}
        {support.performance &&
          integerField(
            "maxWorkers",
            "backup-max-workers",
            t("backupJobDialog.maxWorkers"),
            t("backupJobDialog.maxWorkersHint"),
          )}
      </FieldGrid>
      {support.fleecing && (
        <FieldGrid>
          <CheckField
            id="backup-fleecing"
            label={t("backupJobDialog.fleecing")}
            hint={t("backupJobDialog.fleecingHint")}
            checked={draft.fleecing}
            onCheckedChange={(fleecing) => {
              onChange({ fleecing });
            }}
          />
          <Field
            label={t("backupJobDialog.fleecingStorage")}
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
                <SelectValue
                  placeholder={t("backupJobDialog.selectFleecingStorage")}
                />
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
          label={t("backupJobDialog.repeatMissed")}
          hint={t("backupJobDialog.repeatMissedHint")}
          checked={draft.repeatMissed}
          onCheckedChange={(repeatMissed) => {
            onChange({ repeatMissed });
          }}
        />
        {support.changeDetection && (
          <Field
            label={t("backupJobDialog.changeDetection")}
            htmlFor="backup-change-detection"
            hint={t("backupJobDialog.changeDetectionHint")}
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
                <SelectItem value={DEFAULT_DETECTION}>
                  {t("backupJobDialog.default")}
                </SelectItem>
                {draft.changeDetection === "legacy" && (
                  <SelectItem value="legacy">
                    {t("backupJobDialog.detection.legacy")}
                  </SelectItem>
                )}
                <SelectItem value="data">
                  {t("backupJobDialog.detection.data")}
                </SelectItem>
                <SelectItem value="metadata">
                  {t("backupJobDialog.detection.metadata")}
                </SelectItem>
              </SelectContent>
            </Select>
          </Field>
        )}
      </FieldGrid>
      <p className="text-xs text-muted-foreground">
        {t("backupJobDialog.advancedHint")}
      </p>
    </div>
  );
}
