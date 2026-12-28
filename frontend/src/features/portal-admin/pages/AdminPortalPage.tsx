import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { Loader2 } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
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
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { WarningCallout } from "@/components/WarningCallout";
import { PageHeader } from "@/components/page/PageHeader";
import { Panel } from "@/components/page/Panel";
import {
  SettingRow,
  SettingsFooter,
  SettingsSection,
} from "@/components/page/Settings";
import { useNotificationChannels } from "@/features/alerts/api/alert-queries";
import { AdminNav } from "@/features/admin/components/AdminNav";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import type { PortalMachineRow, PortalSettings } from "@/types/api";
import { fieldErrorsOf } from "../lib/portal-mail";
import { sameDenied } from "../lib/denied-permissions";
import { AllowedActions } from "../components/AllowedActions";
import { FieldError } from "../components/FieldError";
import { BackupStoragesSection } from "../components/BackupStoragesSection";
import { GuestPortalTab } from "../components/GuestPortalTab";
import { ConfirmRequiredWarning } from "@/components/ConfirmRequiredWarning";
import {
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";
import {
  useDetachGuestPortal,
  usePortalMachines,
  usePortalSettings,
  useSendPortalTest,
  useUpdatePortalSettings,
} from "../api/portal-admin-queries";

const NO_CHANNEL = "none";

export function AdminPortalPage() {
  const { t } = useTranslation("portal-admin");
  const settings = usePortalSettings();

  return (
    <div>
      <AdminNav />
      <div className="max-w-5xl space-y-5">
        <PageHeader
          help="portalAdmin"
          title={t("page.title")}
          summary={t("page.summary")}
        />
        {settings.data === undefined ? (
          <QueryStateNotice
            query={settings}
            subject={t("page.subject")}
            empty={t("page.loadFailed")}
          />
        ) : (
          <>
            <AccessSection settings={settings.data} />
            <DefaultsSection settings={settings.data} />
            <BackupStoragesSection />
          </>
        )}
        <MachinesTable />
      </div>
    </div>
  );
}

function AccessSection({ settings }: { settings: PortalSettings }) {
  const { t } = useTranslation("portal-admin");
  const update = useUpdatePortalSettings();
  const settle = useSaveOutcome();
  const channels = useNotificationChannels();
  const emailChannels =
    channels.data?.filter((c) => c.channel_type === "email" && c.enabled) ?? [];

  const [enabled, setEnabled] = useState(settings.enabled);
  const [url, setUrl] = useState(settings.public_url);
  // The channels the form was loaded or last saved with: only a change from
  // these is sent, so a later re-read never makes an untouched form send one.
  const [loaded, setLoaded] = useState({
    mail: settings.mail_channel_id ?? NO_CHANNEL,
    staff: settings.staff_channel_id ?? NO_CHANNEL,
  });
  const [channel, setChannel] = useState(loaded.mail);
  const chosenChannel = emailChannels.find((c) => c.id === channel);
  // Staff are told through any kind of channel.
  const enabledChannels = channels.data?.filter((c) => c.enabled) ?? [];
  const [staff, setStaff] = useState(loaded.staff);
  const chosenStaff = enabledChannels.find((c) => c.id === staff);
  // A saved channel since disabled or deleted tells nobody either.
  const nobodyTold =
    settings.staff_channel_id === null ||
    (channels.data !== undefined &&
      !enabledChannels.some((c) => c.id === settings.staff_channel_id));
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  const [insecure, setInsecure] = useState<ConfirmRequired | null>(null);

  const dirty =
    enabled !== settings.enabled ||
    url.trim() !== settings.public_url ||
    channel !== loaded.mail ||
    staff !== loaded.staff;

  // `acknowledged` answers the plain-http prompt.
  const save = (acknowledged = false) => {
    setError(null);
    setSaved(false);
    setInsecure(null);
    settle(
      update.mutateAsync({
        enabled,
        public_url: url.trim(),
        // A channel is sent only when changed: a saved one since disabled or
        // deleted would be refused, and the whole save with it. With it goes the
        // channel as this page showed it, refused if it was edited since.
        ...(channel !== loaded.mail
          ? {
              mail_channel_id: channel === NO_CHANNEL ? null : channel,
              ...(chosenChannel
                ? { mail_channel_updated_at: chosenChannel.updated_at }
                : {}),
            }
          : {}),
        ...(staff !== loaded.staff
          ? {
              staff_channel_id: staff === NO_CHANNEL ? null : staff,
              ...(chosenStaff
                ? { staff_channel_updated_at: chosenStaff.updated_at }
                : {}),
            }
          : {}),
        ...(acknowledged ? { allow_insecure_url: true } : {}),
      }),
      {
        action: "Saving the portal settings",
        onSuccess: (data) => {
          // The server stores the address in its own form: show that one.
          setEnabled(data.enabled);
          setUrl(data.public_url);
          setChannel(data.mail_channel_id ?? NO_CHANNEL);
          setStaff(data.staff_channel_id ?? NO_CHANNEL);
          setLoaded({
            mail: data.mail_channel_id ?? NO_CHANNEL,
            staff: data.staff_channel_id ?? NO_CHANNEL,
          });
          setSaved(true);
        },
        onError: (e) => {
          const gate = confirmRequiredFromError(
            e,
            ["insecure_url_confirmation_required"],
            null,
          );
          if (gate === null) setError(e);
          // Edited since this page listed it: show the channel as it is now.
          if (e instanceof ApiClientError && e.body.error === "channel_changed")
            void channels.refetch();
          setInsecure(gate);
        },
      },
    );
  };

  const fields = fieldErrorsOf(error);

  return (
    <SettingsSection title={t("page.access")}>
      {(!settings.ready.public_url || !settings.ready.mail) && (
        <div className="space-y-2 pb-3">
          {!settings.ready.public_url && (
            <WarningCallout>{t("page.notReadyUrl")}</WarningCallout>
          )}
          {!settings.ready.mail && (
            <WarningCallout>{t("page.notReadyMail")}</WarningCallout>
          )}
        </div>
      )}
      <SettingRow
        label={t("page.enabled")}
        description={t("page.enabledHint")}
        htmlFor="portal-enabled"
      >
        <Switch
          id="portal-enabled"
          checked={enabled}
          onCheckedChange={setEnabled}
        />
        <FieldError message={fields["enabled"]} />
      </SettingRow>
      <SettingRow
        label={t("page.publicUrl")}
        description={t("page.publicUrlHint")}
        htmlFor="portal-public-url"
      >
        <Input
          id="portal-public-url"
          type="url"
          placeholder="https://portal.example.com"
          value={url}
          onChange={(e) => {
            setUrl(e.target.value);
            // The acknowledgement was for the address that was asked about.
            setInsecure(null);
          }}
        />
        <FieldError message={fields["public_url"]} />
        {insecure !== null && (
          <ConfirmRequiredWarning
            title={t("page.insecureTitle")}
            message={t("page.insecureBody")}
            confirmLabel={t("page.insecureConfirm")}
            pending={update.isPending}
            onConfirm={() => {
              save(true);
            }}
            onCancel={() => {
              setInsecure(null);
            }}
          />
        )}
      </SettingRow>
      <SettingRow
        label={t("page.mailChannel")}
        description={t("page.mailChannelHint")}
        htmlFor="portal-mail-channel"
      >
        <Select value={channel} onValueChange={setChannel}>
          <SelectTrigger id="portal-mail-channel">
            <SelectValue placeholder={t("page.selectChannel")} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={NO_CHANNEL}>{t("page.noChannel")}</SelectItem>
            {emailChannels.map((c) => (
              <SelectItem key={c.id} value={c.id}>
                {c.name}
                {/* Where invites will go: the channel's mail server and sender. */}
                {c.summary && (
                  <span className="text-muted-foreground">
                    {" "}
                    ({c.summary.from} · {c.summary.host})
                  </span>
                )}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldError message={fields["mail_channel_id"]} />
        <ChannelTest
          key={loaded.mail}
          kind="mail"
          held={channel !== loaded.mail}
        />
      </SettingRow>
      <SettingRow
        label={t("page.staffChannel")}
        description={t("page.staffChannelHint")}
        htmlFor="portal-staff-channel"
      >
        <Select value={staff} onValueChange={setStaff}>
          <SelectTrigger id="portal-staff-channel">
            <SelectValue placeholder={t("page.selectStaffChannel")} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={NO_CHANNEL}>{t("page.noChannel")}</SelectItem>
            {enabledChannels.map((c) => (
              <SelectItem key={c.id} value={c.id}>
                {c.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldError message={fields["staff_channel_id"]} />
        {nobodyTold && (
          <WarningCallout>{t("page.staffChannelNone")}</WarningCallout>
        )}
        <ChannelTest
          key={loaded.staff}
          kind="notice"
          held={staff !== loaded.staff || nobodyTold}
        />
      </SettingRow>
      <SettingsFooter>
        {error !== null && Object.keys(fields).length === 0 && (
          <span role="alert" className="mr-auto text-sm text-destructive">
            {describeError(error)}
          </span>
        )}
        {error === null && saved && !dirty && (
          <span role="status" className="mr-auto text-sm text-muted-foreground">
            {t("page.saved")}
          </span>
        )}
        <Button
          onClick={() => {
            save();
          }}
          disabled={!dirty || update.isPending}
        >
          {update.isPending ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : null}
          {t("page.save")}
        </Button>
      </SettingsFooter>
    </SettingsSection>
  );
}

/**
 * The test of one channel, beside the channel it tests: the mail channel's goes to the caller's own
 * address, the staff channel's is a notice as staff would get it. It goes by the saved channel, so
 * another choice holds it and hides what the last test said.
 */
function ChannelTest({
  kind,
  held,
}: {
  kind: "mail" | "notice";
  held: boolean;
}) {
  const { t } = useTranslation("portal-admin");
  const test = useSendPortalTest(kind);
  const settle = useSaveOutcome();
  const [result, setResult] = useState<string | null>(null);

  const send = () => {
    setResult(null);
    settle(test.mutateAsync(), {
      action:
        kind === "mail" ? "Sending the test email" : "Sending the test notice",
      onSuccess: ({ sent_to }) => {
        setResult(
          kind === "mail"
            ? t("page.testMailSent", { address: sent_to })
            : t("page.testNoticeSent", { channel: sent_to }),
        );
      },
      onError: (e) => {
        setResult(describeError(e) || t("common:requestFailed"));
      },
    });
  };

  return (
    <>
      <Button
        variant="outline"
        onClick={send}
        disabled={held || test.isPending}
      >
        {t(kind === "mail" ? "page.testMail" : "page.testNotice")}
      </Button>
      {result !== null && !held && (
        <span role="status" className="w-full text-sm text-muted-foreground">
          {result}
        </span>
      )}
    </>
  );
}

function DefaultsSection({ settings }: { settings: PortalSettings }) {
  const { t } = useTranslation("portal-admin");
  const update = useUpdatePortalSettings();
  const settle = useSaveOutcome();
  const { hasGlobalPermission } = usePermissions();
  // A restore limit above 0 can lift the clusters' own, so the server asks manage:storage
  // install-wide to change it; without it the field is held and left out of a save.
  const canSetBw = hasGlobalPermission("manage", "storage");
  const d = settings.defaults;
  const [limit, setLimit] = useState(String(d.snapshot_limit));
  const [people, setPeople] = useState(String(d.people_limit));
  const [memory, setMemory] = useState(d.memory_snapshots);
  const [minFree, setMinFree] = useState(String(d.min_free_pct));
  const [days, setDays] = useState(String(d.invite_days));
  const [restoreLimit, setRestoreLimit] = useState(String(d.restore_limit));
  const [restoreAtOnce, setRestoreAtOnce] = useState(
    String(d.restore_concurrency),
  );
  const [restoreBw, setRestoreBw] = useState(String(d.restore_bwlimit));
  const [backupLimit, setBackupLimit] = useState(String(d.backup_limit));
  const [backupAtOnce, setBackupAtOnce] = useState(
    String(d.backup_concurrency),
  );
  const [denied, setDenied] = useState(d.denied_permissions);
  const [error, setError] = useState<unknown>(null);
  const fields = fieldErrorsOf(error);

  const numbers = [
    limit,
    minFree,
    days,
    people,
    restoreLimit,
    restoreAtOnce,
    restoreBw,
    backupLimit,
    backupAtOnce,
  ].map((v) => Number.parseInt(v, 10));
  const inRange = (n: number | undefined, min: number, max: number) =>
    n !== undefined && Number.isInteger(n) && n >= min && n <= max;
  const valid =
    numbers.slice(0, 4).every((n) => Number.isInteger(n) && n >= 0) &&
    inRange(numbers[4], 0, 10) &&
    inRange(numbers[5], 1, 10) &&
    inRange(numbers[6], 0, Number.MAX_SAFE_INTEGER) &&
    inRange(numbers[7], 0, 20) &&
    inRange(numbers[8], 1, 10);
  const dirty =
    limit !== String(d.snapshot_limit) ||
    people !== String(d.people_limit) ||
    memory !== d.memory_snapshots ||
    minFree !== String(d.min_free_pct) ||
    days !== String(d.invite_days) ||
    restoreLimit !== String(d.restore_limit) ||
    restoreAtOnce !== String(d.restore_concurrency) ||
    restoreBw !== String(d.restore_bwlimit) ||
    backupLimit !== String(d.backup_limit) ||
    backupAtOnce !== String(d.backup_concurrency) ||
    !sameDenied(denied, d.denied_permissions);

  const save = () => {
    setError(null);
    settle(
      update.mutateAsync({
        defaults: {
          snapshot_limit: numbers[0] ?? 0,
          people_limit: numbers[3] ?? 0,
          memory_snapshots: memory,
          min_free_pct: numbers[1] ?? 0,
          invite_days: numbers[2] ?? 0,
          restore_limit: numbers[4] ?? 0,
          restore_concurrency: numbers[5] ?? 1,
          ...(canSetBw ? { restore_bwlimit: numbers[6] ?? 0 } : {}),
          backup_limit: numbers[7] ?? 0,
          backup_concurrency: numbers[8] ?? 1,
          denied_permissions: denied,
        },
      }),
      {
        action: "Saving the portal defaults",
        onSuccess: (data) => {
          setLimit(String(data.defaults.snapshot_limit));
          setPeople(String(data.defaults.people_limit));
          setMemory(data.defaults.memory_snapshots);
          setMinFree(String(data.defaults.min_free_pct));
          setDays(String(data.defaults.invite_days));
          setRestoreLimit(String(data.defaults.restore_limit));
          setRestoreAtOnce(String(data.defaults.restore_concurrency));
          setRestoreBw(String(data.defaults.restore_bwlimit));
          setBackupLimit(String(data.defaults.backup_limit));
          setBackupAtOnce(String(data.defaults.backup_concurrency));
          setDenied(data.defaults.denied_permissions);
        },
        onError: setError,
      },
    );
  };

  const number = (
    id: string,
    label: string,
    value: string,
    set: (v: string) => void,
    field: string,
    hint?: string,
    min = 0,
    max?: number,
    /** Why the field is held, when it is. */
    held?: string,
  ) => (
    <SettingRow label={label} description={hint} htmlFor={id}>
      <Input
        id={id}
        type="number"
        min={min}
        max={max}
        className="w-28"
        value={value}
        disabled={held !== undefined}
        onChange={(e) => {
          set(e.target.value);
        }}
      />
      {held !== undefined && (
        <p className="w-full text-[13px] text-muted-foreground sm:text-right">
          {held}
        </p>
      )}
      <FieldError message={fields[`defaults.${field}`]} />
    </SettingRow>
  );

  return (
    <SettingsSection title={t("page.defaults")}>
      <div className="py-3.5 first:pt-1">
        <AllowedActions
          idPrefix="portal-def"
          denied={denied}
          onChange={setDenied}
          kind="vm"
          hint={t("allow.defaultHint")}
          error={fields["defaults.denied_permissions"]}
        />
      </div>
      {number(
        "portal-def-limit",
        t("page.snapshotLimit"),
        limit,
        setLimit,
        "snapshot_limit",
      )}
      {number(
        "portal-def-people",
        t("page.peopleLimit"),
        people,
        setPeople,
        "people_limit",
        t("page.peopleLimitHint"),
      )}
      <SettingRow label={t("page.memorySnapshots")} htmlFor="portal-def-memory">
        <Switch
          id="portal-def-memory"
          checked={memory}
          onCheckedChange={setMemory}
        />
        <FieldError message={fields["defaults.memory_snapshots"]} />
      </SettingRow>
      {number(
        "portal-def-free",
        t("page.minFreePct"),
        minFree,
        setMinFree,
        "min_free_pct",
        t("page.minFreePctHint"),
      )}
      {number(
        "portal-def-days",
        t("page.inviteDays"),
        days,
        setDays,
        "invite_days",
      )}
      {number(
        "portal-def-restores",
        t("page.restoreLimit"),
        restoreLimit,
        setRestoreLimit,
        "restore_limit",
        t("page.restoreLimitHint"),
        0,
        10,
      )}
      {number(
        "portal-def-restore-open",
        t("page.restoreConcurrency"),
        restoreAtOnce,
        setRestoreAtOnce,
        "restore_concurrency",
        undefined,
        1,
        10,
      )}
      {number(
        "portal-def-restore-bw",
        t("page.restoreBwlimit"),
        restoreBw,
        setRestoreBw,
        "restore_bwlimit",
        t("page.restoreBwlimitHint"),
        0,
        undefined,
        canSetBw ? undefined : t("page.restoreBwlimitHeld"),
      )}
      {number(
        "portal-def-backups",
        t("page.backupLimit"),
        backupLimit,
        setBackupLimit,
        "backup_limit",
        t("page.backupLimitHint"),
        0,
        20,
      )}
      {number(
        "portal-def-backup-open",
        t("page.backupConcurrency"),
        backupAtOnce,
        setBackupAtOnce,
        "backup_concurrency",
        undefined,
        1,
        10,
      )}
      <SettingsFooter>
        {error !== null && Object.keys(fields).length === 0 && (
          <span role="alert" className="mr-auto text-sm text-destructive">
            {describeError(error)}
          </span>
        )}
        <Button onClick={save} disabled={!dirty || !valid || update.isPending}>
          {update.isPending ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : null}
          {t("page.save")}
        </Button>
      </SettingsFooter>
    </SettingsSection>
  );
}

const nameOf = (m: PortalMachineRow) =>
  m.guest_name !== "" ? m.guest_name : String(m.vmid);

function DetachButton({ machine }: { machine: PortalMachineRow }) {
  const { t } = useTranslation("portal-admin");
  const detach = useDetachGuestPortal(machine.cluster_id, machine.vmid);
  const [pending, setPending] = useState<PortalMachineRow | null>(null);

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        aria-label={t("page.detachFor", { guest: nameOf(machine) })}
        disabled={detach.isPending}
        onClick={() => {
          setPending(machine);
        }}
      >
        {t("guest.detach")}
      </Button>
      <ConfirmDeleteDialog
        target={pending}
        onClose={() => {
          setPending(null);
        }}
        onConfirm={() => {
          detach.mutate();
        }}
        title={(m) => t("guest.detachTitle", { guest: nameOf(m) })}
        description={() => t("guest.detachBody")}
        confirmLabel={t("guest.detach")}
      />
    </>
  );
}

function MachinesTable() {
  const { t } = useTranslation("portal-admin");
  const query = usePortalMachines();
  const rows = query.data?.items ?? [];
  // The machine whose handover is open here. Detached, it leaves the list and the dialog closes.
  const [managed, setManaged] = useState<string | null>(null);
  const shown = rows.find((m) => m.id === managed);

  return (
    <Panel title={t("page.machines")} flush>
      {rows.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={query}
            subject={t("page.machines").toLowerCase()}
            empty={t("page.machinesEmpty")}
            skeletonClassName="h-20 w-full"
          />
        </div>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("page.guest")}</TableHead>
              <TableHead className="hidden md:table-cell">
                {t("page.cluster")}
              </TableHead>
              <TableHead>{t("page.owner")}</TableHead>
              <TableHead>{t("page.status")}</TableHead>
              <TableHead className="hidden md:table-cell">
                {t("page.people")}
              </TableHead>
              <TableHead>{t("page.state")}</TableHead>
              <TableHead>
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((m) => (
              <TableRow key={m.id}>
                <TableCell className="font-medium">
                  {m.guest_id !== null ? (
                    <Link
                      to={`/inventory/${m.kind === "container" ? "ct" : "vm"}/${m.cluster_id}/${m.guest_id}`}
                      className="hover:underline"
                    >
                      {nameOf(m)}
                    </Link>
                  ) : (
                    nameOf(m)
                  )}
                  <span className="ml-1.5 text-[12.5px] text-muted-foreground">
                    {m.vmid}
                  </span>
                </TableCell>
                <TableCell className="hidden md:table-cell">
                  {m.cluster_name}
                </TableCell>
                <TableCell className="break-all">{m.owner_email}</TableCell>
                <TableCell>
                  <Badge
                    variant={
                      m.owner_status === "invited" ? "warning" : "healthy"
                    }
                  >
                    {t(`status.${m.owner_status}`)}
                  </Badge>
                </TableCell>
                <TableCell className="hidden md:table-cell">
                  {m.people_count}
                </TableCell>
                <TableCell>
                  <Badge
                    variant={m.state === "available" ? "healthy" : "warning"}
                  >
                    {t(`state.${m.state}`)}
                  </Badge>
                  {m.restore_attention_at != null && (
                    <Badge variant="warning" className="ml-1.5">
                      {t("needsAttention")}
                    </Badge>
                  )}
                  {m.suspended && (
                    <Badge variant="secondary" className="ml-1.5">
                      {t("state.suspended")}
                    </Badge>
                  )}
                </TableCell>
                <TableCell>
                  <div className="flex justify-end gap-2">
                    {/* Its guest is not there, so neither is the page with its Portal tab. */}
                    {m.state === "unavailable" && (
                      <Button
                        variant="outline"
                        size="sm"
                        aria-label={t("page.manageFor", { guest: nameOf(m) })}
                        onClick={() => {
                          setManaged(m.id);
                        }}
                      >
                        {t("page.manage")}
                      </Button>
                    )}
                    <DetachButton machine={m} />
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {shown !== undefined && (
        <Dialog
          open
          onOpenChange={(o) => {
            if (!o) setManaged(null);
          }}
        >
          <DialogContent className="max-h-[85vh] max-w-3xl overflow-y-auto">
            <DialogHeader>
              <DialogTitle>{nameOf(shown)}</DialogTitle>
              <DialogDescription>{t("page.manageBody")}</DialogDescription>
            </DialogHeader>
            <GuestPortalTab
              clusterId={shown.cluster_id}
              vmid={shown.vmid}
              guestName={nameOf(shown)}
              kind={shown.kind === "container" ? "container" : "vm"}
            />
          </DialogContent>
        </Dialog>
      )}
    </Panel>
  );
}
