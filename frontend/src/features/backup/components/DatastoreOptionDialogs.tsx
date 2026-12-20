import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { ConfirmRequiredWarning } from "@/components/ConfirmRequiredWarning";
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
import { Textarea } from "@/components/ui/textarea";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  useDatastoreConfig,
  useUpdateDatastoreConfig,
} from "../api/pbs-datastore-queries";
import {
  NOTIFY_KINDS,
  TUNING_KEYS,
  flagOptionChange,
  isEmptyChange,
  maintenanceChange,
  maintenanceLabel,
  notificationsChange,
  parseMaintenance,
  parseNotify,
  readKeys,
  textOptionChange,
  THRESHOLD_KEYS,
  thresholdsChange,
  tuningChange,
  unsetNotificationMode,
  type DatastoreOptionsChange,
  type NotifyKind,
  type TuningKey,
} from "../lib/datastore-options";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import type {
  NotificationMode,
  PBSDatastoreConfig,
} from "../types/pbs-datastore";
import { ScheduleBuilder } from "./ScheduleBuilder";

/** The Configuration card's editors, one for each row it edits. */
export type DatastoreOptionEditor =
  | "comment"
  | "gcSchedule"
  | "verifyNew"
  | "notifications"
  | "maintenance"
  | "tuning"
  | "gcOnUnmount"
  | "timeSkew"
  | "thresholds"
  | "counterReset";

interface DatastoreOptionDialogProps {
  pbsId: string;
  store: string;
  editor: DatastoreOptionEditor;
  onClose: () => void;
}

/**
 * One datastore option's editor, as PBS's own (www/datastore/OptionView.js):
 * it reads the datastore's configuration afresh, and its Save sends what was
 * changed and the digest of that read, so PBS refuses it if the configuration
 * changed since.
 */
export function DatastoreOptionDialog({
  pbsId,
  store,
  editor,
  onClose,
}: DatastoreOptionDialogProps) {
  const { t } = useTranslation("backup");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t(`datastoreOptions.${editor}.title`)}</DialogTitle>
          <DialogDescription>
            {t(`datastoreOptions.${editor}.description`, { store })}
          </DialogDescription>
        </DialogHeader>
        <OptionEditor
          pbsId={pbsId}
          store={store}
          editor={editor}
          onClose={onClose}
        />
      </DialogContent>
    </Dialog>
  );
}

/** What each editor is given: the read it starts from, and the footer. */
interface EditorProps {
  opened: PBSDatastoreConfig;
  version: string;
  /**
   * Save, Cancel and what went wrong; null keeps Save shut. With `confirm`,
   * Save first asks, in those words, and Confirm sends.
   */
  footer: (
    change: DatastoreOptionsChange | null,
    confirm?: string,
  ) => ReactNode;
}

function OptionEditor({
  pbsId,
  store,
  editor,
  onClose,
}: DatastoreOptionDialogProps) {
  const { t } = useTranslation("backup");
  const query = useDatastoreConfig(pbsId, store, { fresh: true });
  const version = usePBSVersion(pbsId);
  const update = useUpdateDatastoreConfig();
  const settle = useSaveOutcome();
  // The read the form is drawn from, and whose digest a save sends: the first
  // that lands after the dialog opened (the card's may be minutes old). A
  // refetch while it is open never moves it; only Reload does, and the form
  // then starts over from the new read (generation keys it).
  const [opened, setOpened] = useState<PBSDatastoreConfig | null>(null);
  const [generation, setGeneration] = useState(0);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState("");
  const [reloading, setReloading] = useState(false);
  // The confirmation Save is asking, until it is answered or no longer asked.
  const [asking, setAsking] = useState<string | null>(null);
  // Set as Save is pressed, ahead of the render that shows it pending: a
  // second press would send the same digest, refused once the first is in.
  const sending = useRef(false);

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

  // A failed refetch keeps its last data, so only a success moves the pin;
  // until one does, Save stays shut on the stale digest.
  const reload = () => {
    setError("");
    setReloading(true);
    void query.refetch().then((res) => {
      setReloading(false);
      if (res.isSuccess) {
        setStale(false);
        setOpened(res.data);
        setGeneration((g) => g + 1);
      } else {
        setError(t("datastoreOptions.readFailed"));
      }
    });
  };

  const save = (change: DatastoreOptionsChange) => {
    if (opened === null || sending.current) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync({
      pbsId,
      store,
      update:
        opened.digest === undefined
          ? change
          : { ...change, digest: opened.digest },
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("datastoreOptions.saving", { store }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409) {
          setStale(true);
          return;
        }
        setError(describeError(err) || t("datastoreOptions.saveFailed"));
      },
    });
  };

  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">
          {t("datastoreOptions.readFailed")}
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
      <Skeleton className="h-24" />
    );
  }

  const footer = (change: DatastoreOptionsChange | null, confirm?: string) => (
    <>
      {change !== null && confirm !== undefined && asking === confirm && (
        <ConfirmRequiredWarning
          title={t("datastoreOptions.confirmTitle", { store })}
          message={confirm}
          confirmLabel={t("common:confirm")}
          pending={update.isPending}
          onConfirm={() => {
            save(change);
          }}
          onCancel={() => {
            setAsking(null);
          }}
        />
      )}
      {stale && (
        <p className="text-sm text-destructive">
          {t("datastoreOptions.stale")}{" "}
          <Button
            variant="link"
            size="sm"
            className="h-auto p-0"
            disabled={reloading}
            onClick={reload}
          >
            {t("datastoreOptions.reload")}
          </Button>
        </p>
      )}
      {error && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button
          disabled={
            change === null ||
            isEmptyChange(change) ||
            stale ||
            reloading ||
            update.isPending
          }
          onClick={() => {
            if (change === null) return;
            if (confirm !== undefined) setAsking(confirm);
            else save(change);
          }}
        >
          {update.isPending ? t("common:saving") : t("common:save")}
        </Button>
      </DialogFooter>
    </>
  );

  const props: EditorProps = { opened, version, footer };
  switch (editor) {
    case "comment":
      return <CommentEditor key={generation} {...props} />;
    case "gcSchedule":
      return <GCScheduleEditor key={generation} {...props} />;
    case "verifyNew":
      return <VerifyNewEditor key={generation} {...props} />;
    case "notifications":
      return <NotificationsEditor key={generation} {...props} />;
    case "maintenance":
      return <MaintenanceEditor key={generation} {...props} />;
    case "tuning":
      return <TuningEditor key={generation} {...props} />;
    case "gcOnUnmount":
      return <GCOnUnmountEditor key={generation} {...props} />;
    case "timeSkew":
      return <TimeSkewEditor key={generation} {...props} />;
    case "thresholds":
      return <ThresholdsEditor key={generation} {...props} />;
    case "counterReset":
      return <CounterResetEditor key={generation} {...props} />;
  }
}

/**
 * The datastore's comment, which PBS's Summary shows as its notes (Notes.js):
 * Markdown over several lines, up to 8192 characters, from PBS 4.2.15. An older
 * server holds one line of 128 (SINGLE_LINE_COMMENT_SCHEMA), unless a comment
 * with a line break is already stored (set by its CLI): an input would strip it.
 */
function CommentEditor({ opened, version, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const [text, setText] = useState(opened.comment ?? "");
  const multiline =
    pbsOffers(version, PBS_FEATURES.DATASTORE_NOTES) ||
    (opened.comment ?? "").includes("\n");
  return (
    <>
      {multiline ? (
        <Textarea
          aria-label={t("datastoreOptions.comment.title")}
          className="min-h-40 font-mono text-[12.5px]"
          value={text}
          maxLength={8192}
          placeholder={t("datastoreOptions.comment.placeholder")}
          onChange={(e) => {
            setText(e.target.value);
          }}
        />
      ) : (
        <Input
          aria-label={t("datastoreOptions.comment.title")}
          value={text}
          maxLength={128}
          onChange={(e) => {
            setText(e.target.value);
          }}
        />
      )}
      {footer(textOptionChange("comment", opened.comment, text))}
    </>
  );
}

/** GC Schedule (GCJobEdit.js): empty is "none (disabled)", a delete. */
function GCScheduleEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const stored = opened["gc-schedule"] ?? "";
  const [scheduled, setScheduled] = useState(stored !== "");
  // PBS's own default for a new datastore.
  const [schedule, setSchedule] = useState(stored || "daily");
  return (
    <>
      <div className="flex items-center gap-2">
        <Checkbox
          id="ds-gc-scheduled"
          checked={scheduled}
          onCheckedChange={(checked) => {
            setScheduled(checked === true);
          }}
        />
        <Label htmlFor="ds-gc-scheduled" className="font-normal">
          {t("datastoreOptions.gcSchedule.scheduled")}
        </Label>
      </div>
      {scheduled ? (
        <ScheduleBuilder value={schedule} onChange={setSchedule} />
      ) : (
        <p className="text-sm text-muted-foreground">
          {t("datastoreOptions.gcSchedule.none")}
        </p>
      )}
      {footer(
        scheduled && schedule.trim() === ""
          ? null
          : textOptionChange("gc-schedule", stored, scheduled ? schedule : ""),
      )}
    </>
  );
}

/** Verify New Snapshots; off is a delete, as PBS's checkbox sends it. */
function VerifyNewEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const [on, setOn] = useState(opened["verify-new"] === true);
  return (
    <>
      <div className="flex items-center gap-2">
        <Checkbox
          id="ds-verify-new"
          checked={on}
          onCheckedChange={(checked) => {
            setOn(checked === true);
          }}
        />
        <Label htmlFor="ds-verify-new" className="font-normal">
          {t("datastoreOptions.verifyNew.label")}
        </Label>
      </div>
      {footer(flagOptionChange("verify-new", opened["verify-new"], on))}
    </>
  );
}

const NOTIFY_LABEL: Record<NotifyKind, string> = {
  verify: "datastoreOptions.notifications.verify",
  sync: "datastoreOptions.notifications.sync",
  prune: "datastoreOptions.notifications.prune",
  gc: "datastoreOptions.notifications.gc",
};

/** The select's value for PBS's default, which Radix cannot hold as "". */
const DEFAULT = "__default__";

/**
 * Notifications (NotifyOptions.js): global settings or legacy sendmail, and
 * for the latter whom it mails and when, per kind of job.
 */
function NotificationsEditor({ opened, version, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  // notification-mode came with PBS 3.2; before, legacy mail is all there is.
  const offersMode =
    pbsOffers(version, PBS_FEATURES.NOTIFICATION_MODE) ||
    opened["notification-mode"] !== undefined;
  // Until the user picks one, an unset mode follows the version, whose read may land after the
  // configuration's: what an unset mode means depends on it.
  const [picked, setMode] = useState<NotificationMode | null>(null);
  const mode =
    picked ?? opened["notification-mode"] ?? unsetNotificationMode(version);
  const [recipient, setRecipient] = useState(opened["notify-user"] ?? "");
  const [choices, setChoices] = useState(() => parseNotify(opened.notify));
  const legacy = !offersMode || mode === "legacy-sendmail";

  return (
    <>
      {offersMode && (
        <fieldset className="space-y-2">
          <legend className="sr-only">
            {t("datastoreOptions.notifications.title")}
          </legend>
          {(["notification-system", "legacy-sendmail"] as const).map((m) => (
            <label key={m} className="flex items-center gap-2 text-sm">
              <input
                type="radio"
                name="ds-notification-mode"
                checked={mode === m}
                onChange={() => {
                  setMode(m);
                }}
              />
              {t(`datastoreOptions.notifications.${m}`)}
            </label>
          ))}
        </fieldset>
      )}
      <div className="grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-2.5">
        <Label htmlFor="ds-notify-user" className="font-normal">
          {t("datastoreOptions.notifications.recipient")}
        </Label>
        <Input
          id="ds-notify-user"
          value={recipient}
          placeholder="root@pam"
          disabled={!legacy}
          onChange={(e) => {
            setRecipient(e.target.value);
          }}
        />
        {NOTIFY_KINDS.map((kind) => (
          <NotifyRow
            key={kind}
            kind={kind}
            label={t(NOTIFY_LABEL[kind])}
            value={choices[kind]}
            disabled={!legacy}
            onChange={(when) => {
              setChoices((c) => ({ ...c, [kind]: when }));
            }}
          />
        ))}
      </div>
      {footer(
        notificationsChange(
          opened,
          { ...(offersMode ? { mode } : {}), recipient, choices },
          version,
        ),
      )}
    </>
  );
}

function NotifyRow({
  kind,
  label,
  value,
  disabled,
  onChange,
}: {
  kind: NotifyKind;
  label: string;
  value: string;
  disabled: boolean;
  onChange: (when: string) => void;
}) {
  const { t } = useTranslation("backup");
  // A prune job mails on errors by default, the others always.
  const byDefault =
    kind === "prune"
      ? t("datastoreOptions.notifications.defaultErrors")
      : t("datastoreOptions.notifications.defaultAlways");
  return (
    <>
      <Label className="font-normal">{label}</Label>
      <Select
        value={value === "" ? DEFAULT : value}
        disabled={disabled}
        onValueChange={(v) => {
          onChange(v === DEFAULT ? "" : v);
        }}
      >
        <SelectTrigger aria-label={label}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={DEFAULT}>{byDefault}</SelectItem>
          {(["always", "error", "never"] as const).map((when) => (
            <SelectItem key={when} value={when}>
              {t(`datastoreOptions.notifications.${when}`)}
            </SelectItem>
          ))}
          {/* A value PBS's editor does not list stays as it is. */}
          {!["", "always", "error", "never"].includes(value) && (
            <SelectItem value={value}>{value}</SelectItem>
          )}
        </SelectContent>
      </Select>
    </>
  );
}

/** The maintenance types an operator sets; PBS sets the others itself. */
const SETTABLE_MAINTENANCE = ["read-only", "offline"];

/**
 * Maintenance mode (MaintenanceOptions.js): None, Read only or Offline, and a
 * description. A state PBS set itself (unmount, s3-refresh) shows as it is,
 * with its description left alone, as PBS's editor shows it.
 */
function MaintenanceEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const stored = parseMaintenance(opened["maintenance-mode"]);
  const own =
    stored !== null && !SETTABLE_MAINTENANCE.includes(stored.type)
      ? stored.type
      : null;
  const [type, setType] = useState(stored?.type ?? "");
  const [message, setMessage] = useState(stored?.message ?? "");
  const settable = SETTABLE_MAINTENANCE.includes(type);
  return (
    <>
      <div className="space-y-2">
        <Label htmlFor="ds-maintenance-type">
          {t("datastoreOptions.maintenance.type")}
        </Label>
        <Select
          value={type === "" ? DEFAULT : type}
          onValueChange={(v) => {
            setType(v === DEFAULT ? "" : v);
          }}
        >
          <SelectTrigger id="ds-maintenance-type">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={DEFAULT}>{t("common:none")}</SelectItem>
            {SETTABLE_MAINTENANCE.map((m) => (
              <SelectItem key={m} value={m}>
                {t(`datastoreOptions.maintenance.${m}`)}
              </SelectItem>
            ))}
            {own !== null && (
              <SelectItem value={own}>
                {maintenanceLabel(`type=${own}`)}
              </SelectItem>
            )}
          </SelectContent>
        </Select>
      </div>
      <div className="space-y-2">
        <Label htmlFor="ds-maintenance-message">
          {t("datastoreOptions.maintenance.message")}
        </Label>
        <Input
          id="ds-maintenance-message"
          value={message}
          maxLength={64}
          disabled={!settable}
          onChange={(e) => {
            setMessage(e.target.value);
          }}
        />
      </div>
      {footer(
        maintenanceChange(
          opened["maintenance-mode"],
          type,
          settable ? message : (stored?.message ?? ""),
        ),
        // Entering read-only or offline is confirmed: backups fail then.
        settable && type !== stored?.type
          ? t(`datastoreOptions.maintenance.confirm.${type}`)
          : undefined,
      )}
    </>
  );
}

/** The choices of the tuning selects, PBS's default first (Utils.js tuningOptions). */
const TUNING_CHOICES = {
  "chunk-order": ["none", "inode"],
  "sync-level": ["none", "file", "filesystem"],
} as const;

/** A number field's floor, its bounds and what is used when it is empty. */
const TUNING_NUMBERS: {
  key: TuningKey;
  floor: string;
  min: number;
  max?: number;
  step?: number;
}[] = [
  {
    key: "gc-atime-cutoff",
    floor: PBS_FEATURES.GC_ATIME_TUNING,
    min: 1,
    max: 2880,
  },
  {
    key: "gc-cache-capacity",
    floor: PBS_FEATURES.GC_ATIME_TUNING,
    min: 0,
    max: 8 * 1024 * 1024,
    step: 1024,
  },
  {
    key: "default-verification-readers",
    floor: PBS_FEATURES.VERIFY_DEFAULTS,
    min: 1,
    max: 32,
  },
  {
    key: "default-verification-workers",
    floor: PBS_FEATURES.VERIFY_DEFAULTS,
    min: 1,
    max: 32,
  },
];

/** "0", "false", "no" and "off" are false, as PBS's parser reads a flag. */
function isFalse(value: string): boolean {
  return ["0", "false", "no", "off"].includes(value.toLowerCase());
}

/**
 * Tuning Options (OptionView.js): each field empty or at Default is left out,
 * and all of them so deletes tuning. A field the server's version lacks is
 * offered only when the stored tuning already uses it.
 */
function TuningEditor({ opened, version, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const stored = readKeys(opened.tuning, TUNING_KEYS);
  const [fields, setFields] = useState(stored);
  const offers = (key: TuningKey, floor: string) =>
    pbsOffers(version, floor) || stored[key] !== "";
  const set = (key: TuningKey, value: string) => {
    setFields((f) => ({ ...f, [key]: value }));
  };
  return (
    <>
      <div className="grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-2.5">
        {(["chunk-order", "sync-level"] as const).map((key) => (
          <TuningSelect
            key={key}
            label={t(`datastoreOptions.tuning.${key}`)}
            byDefault={t(`datastoreOptions.tuning.${key}-default`)}
            choices={TUNING_CHOICES[key]}
            value={fields[key]}
            onChange={(v) => {
              set(key, v);
            }}
          />
        ))}
        {offers("gc-atime-safety-check", PBS_FEATURES.GC_ATIME_TUNING) && (
          <>
            <Label htmlFor="ds-tuning-atime" className="font-normal">
              {t("datastoreOptions.tuning.gc-atime-safety-check")}
            </Label>
            <Checkbox
              id="ds-tuning-atime"
              checked={!isFalse(fields["gc-atime-safety-check"])}
              onCheckedChange={(checked) => {
                // Checked is PBS's default, which the editor leaves out.
                set("gc-atime-safety-check", checked === true ? "" : "0");
              }}
            />
          </>
        )}
        {TUNING_NUMBERS.filter((n) => offers(n.key, n.floor)).map((n) => (
          <Fragment key={n.key}>
            <Label htmlFor={`ds-tuning-${n.key}`} className="font-normal">
              {t(`datastoreOptions.tuning.${n.key}`)}
            </Label>
            <Input
              id={`ds-tuning-${n.key}`}
              type="number"
              inputMode="numeric"
              min={n.min}
              max={n.max}
              step={n.step}
              placeholder={t(`datastoreOptions.tuning.${n.key}-default`)}
              value={fields[n.key]}
              onChange={(e) => {
                set(n.key, e.target.value.trim());
              }}
            />
          </Fragment>
        ))}
      </div>
      {footer(tuningChange(opened.tuning, fields))}
    </>
  );
}

function TuningSelect({
  label,
  byDefault,
  choices,
  value,
  onChange,
}: {
  label: string;
  byDefault: string;
  choices: readonly string[];
  value: string;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation("backup");
  return (
    <>
      <Label className="font-normal">{label}</Label>
      <Select
        value={value === "" ? DEFAULT : value}
        onValueChange={(v) => {
          onChange(v === DEFAULT ? "" : v);
        }}
      >
        <SelectTrigger aria-label={label}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={DEFAULT}>{byDefault}</SelectItem>
          {choices.map((c) => (
            <SelectItem key={c} value={c}>
              {t(`datastoreOptions.tuning.${c}`)}
            </SelectItem>
          ))}
          {value !== "" && !choices.includes(value) && (
            <SelectItem value={value}>{value}</SelectItem>
          )}
        </SelectContent>
      </Select>
    </>
  );
}

/** GC on Unmount: a removable datastore's; off is a delete. */
function GCOnUnmountEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const [on, setOn] = useState(opened["gc-on-unmount"] === true);
  return (
    <>
      <div className="flex items-center gap-2">
        <Checkbox
          id="ds-gc-on-unmount"
          checked={on}
          onCheckedChange={(checked) => {
            setOn(checked === true);
          }}
        />
        <Label htmlFor="ds-gc-on-unmount" className="font-normal">
          {t("datastoreOptions.gcOnUnmount.label")}
        </Label>
      </div>
      {footer(flagOptionChange("gc-on-unmount", opened["gc-on-unmount"], on))}
    </>
  );
}

/** Max Snapshot Time Skew (MaxSnapshotTimeSkewEdit.js): empty is the default. */
function TimeSkewEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const [text, setText] = useState(opened["max-snapshot-time-skew"] ?? "");
  return (
    <>
      <Input
        aria-label={t("datastoreOptions.timeSkew.title")}
        value={text}
        placeholder={t("datastoreOptions.timeSkew.default")}
        onChange={(e) => {
          setText(e.target.value);
        }}
      />
      {footer(
        textOptionChange(
          "max-snapshot-time-skew",
          opened["max-snapshot-time-skew"],
          text,
        ),
      )}
    </>
  );
}

/**
 * Notification Thresholds (NotificationThresholds.js), an S3 datastore's: the
 * request counts and traffic sizes, each empty for none; all of them empty is
 * a delete. The keys no field shows are kept.
 */
function ThresholdsEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const [fields, setFields] = useState(
    readKeys(opened["notification-thresholds"], THRESHOLD_KEYS),
  );
  return (
    <>
      <div className="grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-2.5">
        {THRESHOLD_KEYS.map((key) => (
          <Fragment key={key}>
            <Label htmlFor={`ds-threshold-${key}`} className="font-normal">
              {t(`datastoreOptions.thresholds.${key}`)}
            </Label>
            <Input
              id={`ds-threshold-${key}`}
              inputMode={
                key === "s3-upload" || key === "s3-download"
                  ? "text"
                  : "numeric"
              }
              placeholder={t("datastoreOptions.thresholds.none")}
              value={fields[key]}
              onChange={(e) => {
                setFields((f) => ({ ...f, [key]: e.target.value.trim() }));
              }}
            />
          </Fragment>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">
        {t("datastoreOptions.thresholds.sizeHint")}
      </p>
      {footer(thresholdsChange(opened["notification-thresholds"], fields))}
    </>
  );
}

/** Threshold Reset Schedule (ThresholdResetScheduleEdit.js): empty is "none (disabled)", a delete. */
function CounterResetEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const stored = opened["counter-reset-schedule"] ?? "";
  const [scheduled, setScheduled] = useState(stored !== "");
  const [schedule, setSchedule] = useState(stored || "monthly");
  return (
    <>
      <div className="flex items-center gap-2">
        <Checkbox
          id="ds-counter-reset-scheduled"
          checked={scheduled}
          onCheckedChange={(checked) => {
            setScheduled(checked === true);
          }}
        />
        <Label htmlFor="ds-counter-reset-scheduled" className="font-normal">
          {t("datastoreOptions.counterReset.scheduled")}
        </Label>
      </div>
      {scheduled ? (
        <ScheduleBuilder value={schedule} onChange={setSchedule} />
      ) : (
        <p className="text-sm text-muted-foreground">
          {t("datastoreOptions.counterReset.none")}
        </p>
      )}
      {footer(
        scheduled && schedule.trim() === ""
          ? null
          : textOptionChange(
              "counter-reset-schedule",
              stored,
              scheduled ? schedule : "",
            ),
      )}
    </>
  );
}
