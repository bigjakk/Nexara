import { useEffect, useRef, useState, type ReactNode } from "react";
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
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  useDatastoreConfig,
  useUpdateDatastoreConfig,
} from "../api/pbs-datastore-queries";
import {
  NOTIFY_KINDS,
  flagOptionChange,
  isEmptyChange,
  notificationsChange,
  parseNotify,
  textOptionChange,
  unsetNotificationMode,
  type DatastoreOptionsChange,
  type NotifyKind,
} from "../lib/datastore-options";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import type {
  NotificationMode,
  PBSDatastoreConfig,
} from "../types/pbs-datastore";
import { ScheduleBuilder } from "./ScheduleBuilder";

/** The Configuration card's editors, one for each row it edits. */
export type DatastoreOptionEditor =
  "comment" | "gcSchedule" | "verifyNew" | "notifications";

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
  /** Save, Cancel and what went wrong; null keeps Save shut. */
  footer: (change: DatastoreOptionsChange | null) => ReactNode;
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

  const footer = (change: DatastoreOptionsChange | null) => (
    <>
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
            if (change !== null) save(change);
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
  }
}

/**
 * The datastore's comment, which PBS's Summary shows as its notes: one line of
 * up to 128 characters, as PBS's API holds it (SINGLE_LINE_COMMENT_SCHEMA).
 */
function CommentEditor({ opened, footer }: EditorProps) {
  const { t } = useTranslation("backup");
  const [text, setText] = useState(opened.comment ?? "");
  return (
    <>
      <Input
        aria-label={t("datastoreOptions.comment.title")}
        value={text}
        maxLength={128}
        onChange={(e) => {
          setText(e.target.value);
        }}
      />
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
  const [mode, setMode] = useState<NotificationMode>(
    opened["notification-mode"] ?? unsetNotificationMode(version),
  );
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
