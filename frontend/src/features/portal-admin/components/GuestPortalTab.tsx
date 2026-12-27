import { useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Loader2, UserPlus } from "lucide-react";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { WarningCallout } from "@/components/WarningCallout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { permissionSummary } from "@/features/portal/lib/permissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { formatDateTime } from "@/lib/format";
import type {
  PortalAccountStatus,
  PortalPerson,
  StaffPortal,
  UpdateStaffPortal,
} from "@/types/api";
import {
  useDetachGuestPortal,
  useGuestPortal,
  useConfirmGuestIdentity,
  useGuestPortalAction,
  useRemovePortalPerson,
  useResendPortalInvite,
  useSendPortalPasswordReset,
  useUpdateGuestPortal,
  type ExpectedIdentity,
} from "../api/portal-admin-queries";
import { riskCodesOf } from "../lib/container-risks";
import { sameDenied } from "../lib/denied-permissions";
import { isLost } from "../lib/lost-container";
import { fieldErrorsOf, mailOutcomeKey } from "../lib/portal-mail";
import { AddPersonDialog } from "./AddPersonDialog";
import { AllowedActions } from "./AllowedActions";
import { FieldError } from "./FieldError";
import { RestoresPanel } from "./RestoresPanel";
import { RiskLines, SaveError } from "./SaveError";

interface GuestPortalTabProps {
  clusterId: string;
  vmid: number;
  /** The guest's name, for the confirmations that name it. */
  guestName: string;
  /** The guest's kind: a handover needs these grants on it. */
  kind: "vm" | "container";
}

/** The Portal tab of a guest: hand it over, or run what is handed over. */
export function GuestPortalTab({
  clusterId,
  vmid,
  guestName,
  kind,
}: GuestPortalTabProps) {
  const { t } = useTranslation("portal-admin");
  const { hasPermission } = usePermissions();
  // Nobody grants through the portal what they do not hold: the server asks
  // for all five on the cluster, and so does this.
  const canGrant = ["view", "execute", "console", "manage", "delete"].every(
    (action) => hasPermission(action, kind),
  );
  const query = useGuestPortal(clusterId, vmid);
  // What the last action's email did: the tab outlives the handover form.
  const [notice, setNotice] = useState<string | null>(null);

  if (query.isLoading) {
    return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  }
  if (query.data === undefined) {
    return (
      <QueryStateNotice
        query={query}
        subject={t("guest.subject")}
        empty={t("guest.loadFailed")}
      />
    );
  }
  const data = query.data;

  return (
    <div className="max-w-3xl space-y-4">
      {notice !== null && (
        <p role="status" className="rounded-md border p-3 text-sm">
          {notice}
        </p>
      )}
      {data.handed_over && data.machine && data.owner ? (
        <HandedOver
          clusterId={clusterId}
          vmid={vmid}
          guestName={guestName}
          canGrant={canGrant}
          kind={kind}
          portal={data}
          onNotice={setNotice}
        />
      ) : (
        <HandoverForm
          clusterId={clusterId}
          vmid={vmid}
          guestName={guestName}
          canGrant={canGrant}
          kind={kind}
          defaults={data.defaults}
          risks={data.risks}
          onDone={(mail) => {
            setNotice(mailSentence(t, mail));
          }}
        />
      )}
    </div>
  );
}

/** The sentence for an email's outcome, or null when none was involved. */
function mailSentence(t: (key: string) => string, mail: StaffPortal["mail"]) {
  const key = mailOutcomeKey(mail);
  return key === null ? null : t(key);
}

function HandoverForm({
  clusterId,
  vmid,
  guestName,
  canGrant,
  kind,
  defaults,
  risks,
  onDone,
}: {
  risks: string[] | undefined;
  canGrant: boolean;
  kind: "vm" | "container";
  clusterId: string;
  vmid: number;
  guestName: string;
  defaults: StaffPortal["defaults"];
  onDone: (mail: StaffPortal["mail"]) => void;
}) {
  const { t } = useTranslation("portal-admin");
  const update = useUpdateGuestPortal(clusterId, vmid);
  const settle = useSaveOutcome();
  const [email, setEmail] = useState("");
  const [limit, setLimit] = useState<string | null>(null);
  const [people, setPeople] = useState<string | null>(null);
  const [memory, setMemory] = useState<boolean | null>(null);
  const [restores, setRestores] = useState<string | null>(null);
  const [backupsKept, setBackupsKept] = useState<string | null>(null);
  const [deniedSet, setDeniedSet] = useState<string[] | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [pending, setPending] = useState<string | null>(null);
  // The request a container_risks refusal turned down, with the inputs it was made from: Hand over
  // anyway resends exactly it, and only while the form still shows those inputs.
  const [refused, setRefused] = useState<{
    body: UpdateStaffPortal;
    key: string;
  } | null>(null);

  // Untouched fields follow the install's defaults, which the guest's own read carries.
  const limitText =
    limit ?? (defaults === undefined ? "" : String(defaults.snapshot_limit));
  const peopleText =
    people ?? (defaults === undefined ? "" : String(defaults.people_limit));
  const memoryOn = memory ?? defaults?.memory_snapshots ?? false;
  const denied = deniedSet ?? defaults?.denied_permissions ?? [];
  const restoresText =
    restores ?? (defaults === undefined ? "" : String(defaults.restore_limit));
  const restoresValue = Number.parseInt(restoresText, 10);
  const backupsText =
    backupsKept ??
    (defaults === undefined ? "" : String(defaults.backup_limit));
  const backupsValue = Number.parseInt(backupsText, 10);
  const limitValue = Number.parseInt(limitText, 10);
  const peopleValue = Number.parseInt(peopleText, 10);
  const valid =
    canGrant &&
    email.trim() !== "" &&
    Number.isInteger(limitValue) &&
    limitValue >= 0 &&
    Number.isInteger(peopleValue) &&
    peopleValue >= 0 &&
    restoresInRange(restoresValue) &&
    backupsInRange(backupsValue);

  const inputsKey = JSON.stringify([
    email,
    limitText,
    peopleText,
    memoryOn,
    restoresText,
    backupsText,
    denied,
  ]);
  const submit = (body: UpdateStaffPortal) => {
    setError(null);
    setRefused(null);
    settle(update.mutateAsync(body), {
      action: `Handing over guest ${String(vmid)}`,
      onSuccess: (result) => {
        onDone(result.mail);
      },
      onError: (err) => {
        setError(err);
        setRefused({ body, key: inputsKey });
      },
    });
  };
  const send = (ownerEmail: string) => {
    submit({
      owner_email: ownerEmail,
      snapshot_limit: limitValue,
      people_limit: peopleValue,
      memory_snapshots: memoryOn,
      restore_limit: restoresValue,
      backup_limit: backupsValue,
      denied_permissions: denied,
    });
  };
  // A risk refusal says nothing about inputs that have changed since.
  const riskShown =
    riskCodesOf(error) !== null &&
    refused !== null &&
    refused.key === inputsKey;

  const fields = fieldErrorsOf(error);

  return (
    <Panel title={t("tab")}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) setPending(email.trim());
        }}
        className="space-y-4"
      >
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {t("guest.intro")}
        </p>
        {risks !== undefined && risks.length > 0 && !riskShown && (
          <WarningCallout title={t("guest.risksTitle")}>
            <RiskLines risks={risks} />
          </WarningCallout>
        )}
        <div className="space-y-2">
          <Label htmlFor="portal-owner-email">{t("guest.ownerEmail")}</Label>
          <Input
            id="portal-owner-email"
            type="email"
            autoComplete="off"
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
            }}
          />
          <FieldError message={fields["owner_email"]} />
        </div>
        <AllowedActions
          idPrefix="portal-handover"
          denied={denied}
          onChange={setDeniedSet}
          kind={kind}
          hint={t("allow.hint")}
          error={fields["denied_permissions"]}
        />
        <LimitFields
          idPrefix="portal-handover"
          denied={denied}
          limit={limitText}
          people={peopleText}
          memory={memoryOn}
          restores={restoresText}
          backups={backupsText}
          onLimit={setLimit}
          onPeople={setPeople}
          onMemory={setMemory}
          onRestores={setRestores}
          onBackups={setBackupsKept}
          errors={fields}
        />
        {!canGrant && (
          <p className="text-sm text-muted-foreground">
            {t("guest.needPermissions", { kind })}
          </p>
        )}
        {error !== null && (riskCodesOf(error) === null || riskShown) && (
          <SaveError
            error={error}
            onAcknowledge={() => {
              if (refused !== null) {
                submit({ ...refused.body, acknowledge_risks: true });
              }
            }}
          />
        )}
        <Button type="submit" disabled={!valid || update.isPending}>
          {update.isPending ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : null}
          {update.isPending ? t("guest.handingOver") : t("guest.handOver")}
        </Button>
      </form>
      <ConfirmDeleteDialog
        target={pending}
        onClose={() => {
          setPending(null);
        }}
        onConfirm={(address) => {
          send(address);
        }}
        title={() => t("guest.handOverTitle", { guest: guestName })}
        description={(address) => t("guest.handOverBody", { email: address })}
        confirmLabel={t("guest.handOver")}
        destructive={false}
      />
    </Panel>
  );
}

const restoresInRange = (n: number) => Number.isInteger(n) && n >= 0 && n <= 10;
const backupsInRange = (n: number) => Number.isInteger(n) && n >= 0 && n <= 20;

/** The customer's schedule as one line, in UTC as it is stored. */
function scheduleSentence(
  m: NonNullable<StaffPortal["machine"]>,
  t: TFunction<"portal-admin">,
  tPortal: TFunction<"portal">,
): string {
  if (m.backup_schedule === "off") return t("guest.scheduleOff");
  // The minute is Nexara's per machine; the next run carries it.
  const minute =
    m.backup_next_at === null ? 0 : new Date(m.backup_next_at).getUTCMinutes();
  const hour = `${String(m.backup_hour).padStart(2, "0")}:${String(minute).padStart(2, "0")}`;
  const when =
    m.backup_schedule === "daily"
      ? t("guest.scheduleDaily", { hour })
      : t("guest.scheduleWeekly", {
          hour,
          day: tPortal(`backups.schedule.days.${String(m.backup_weekday)}`),
        });
  // As the engine does: a schedule stays stored while staff have backups off, and does not run.
  if (m.backup_limit === 0 || m.denied_permissions.includes("backup.create")) {
    return t("guest.scheduleStopped", { when });
  }
  return m.backup_next_at === null
    ? when
    : `${when}, ${t("guest.scheduleNext", { time: formatDateTime(m.backup_next_at) })}`;
}

function LimitFields({
  idPrefix,
  denied,
  limit,
  people,
  memory,
  restores,
  backups,
  onLimit,
  onPeople,
  onMemory,
  onRestores,
  onBackups,
  errors,
}: {
  errors: Record<string, string>;
  idPrefix: string;
  /** What is off for the customer: a limit on something they can't do is held. */
  denied: readonly string[];
  limit: string;
  people: string;
  memory: boolean;
  restores: string;
  backups: string;
  onLimit: (v: string) => void;
  onPeople: (v: string) => void;
  onMemory: (v: boolean) => void;
  onRestores: (v: string) => void;
  onBackups: (v: string) => void;
}) {
  const { t } = useTranslation("portal-admin");
  const noSnapshots = denied.includes("snapshot.create");
  return (
    <div className="flex flex-wrap items-end gap-x-6 gap-y-3">
      <div className="space-y-2">
        <Label htmlFor={`${idPrefix}-limit`}>{t("guest.snapshotLimit")}</Label>
        <Input
          id={`${idPrefix}-limit`}
          type="number"
          min={0}
          className="w-28"
          value={limit}
          disabled={noSnapshots}
          onChange={(e) => {
            onLimit(e.target.value);
          }}
        />
        <FieldError message={errors["snapshot_limit"]} />
      </div>
      <div className="space-y-2">
        <Label htmlFor={`${idPrefix}-people`}>{t("guest.peopleLimit")}</Label>
        <Input
          id={`${idPrefix}-people`}
          type="number"
          min={0}
          max={20}
          className="w-28"
          value={people}
          onChange={(e) => {
            onPeople(e.target.value);
          }}
        />
        <FieldError message={errors["people_limit"]} />
      </div>
      <div className="space-y-2">
        <Label htmlFor={`${idPrefix}-restores`}>
          {t("guest.restoreLimit")}
        </Label>
        <Input
          id={`${idPrefix}-restores`}
          type="number"
          min={0}
          max={10}
          className="w-28"
          value={restores}
          disabled={denied.includes("backup.restore")}
          onChange={(e) => {
            onRestores(e.target.value);
          }}
        />
        <FieldError message={errors["restore_limit"]} />
      </div>
      <div className="space-y-2">
        <Label htmlFor={`${idPrefix}-backups`}>{t("guest.backupLimit")}</Label>
        <Input
          id={`${idPrefix}-backups`}
          type="number"
          min={0}
          max={20}
          className="w-28"
          value={backups}
          disabled={denied.includes("backup.create")}
          onChange={(e) => {
            onBackups(e.target.value);
          }}
        />
        <FieldError message={errors["backup_limit"]} />
      </div>
      <div className="flex items-center gap-2 pb-2">
        <Switch
          id={`${idPrefix}-memory`}
          checked={memory}
          disabled={noSnapshots}
          onCheckedChange={onMemory}
        />
        <Label htmlFor={`${idPrefix}-memory`}>
          {t("guest.memorySnapshots")}
        </Label>
        <FieldError message={errors["memory_snapshots"]} />
      </div>
    </div>
  );
}

function StatusBadge({ status }: { status: PortalAccountStatus }) {
  const { t } = useTranslation("portal-admin");
  return (
    <Badge variant={status === "invited" ? "warning" : "healthy"}>
      {t(`status.${status}`)}
    </Badge>
  );
}

function PersonRow({
  person,
  summary,
  actions,
}: {
  person: PortalPerson;
  /** What the person may do, as one line. */
  summary?: string;
  actions: React.ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2.5">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <span className="break-all text-sm font-medium">{person.email}</span>
          <StatusBadge status={person.status} />
        </div>
        {/* An account made by an invite is named by its address: shown once. */}
        {person.display_name !== "" && person.display_name !== person.email && (
          <div className="text-[12.5px] text-muted-foreground">
            {person.display_name}
          </div>
        )}
        {summary !== undefined && (
          <div className="break-words text-[12.5px] text-muted-foreground">
            {summary}
          </div>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2">{actions}</div>
    </div>
  );
}

function HandedOver({
  clusterId,
  vmid,
  guestName,
  canGrant,
  kind,
  portal,
  onNotice,
}: {
  canGrant: boolean;
  kind: "vm" | "container";
  clusterId: string;
  vmid: number;
  guestName: string;
  portal: StaffPortal;
  onNotice: (text: string | null) => void;
}) {
  const { t } = useTranslation("portal-admin");
  const { t: tPortal } = useTranslation("portal");
  const machine = portal.machine;
  const owner = portal.owner;
  const update = useUpdateGuestPortal(clusterId, vmid);
  const act = useGuestPortalAction(clusterId, vmid);
  const confirmIdentity = useConfirmGuestIdentity(clusterId, vmid);
  const detach = useDetachGuestPortal(clusterId, vmid);
  const removePerson = useRemovePortalPerson(clusterId, vmid);
  const resend = useResendPortalInvite(clusterId, vmid);
  const sendReset = useSendPortalPasswordReset(clusterId, vmid);
  const settle = useSaveOutcome();
  // An active account's action: a password reset link, its outcome in the notice.
  const resetButton = (person: PortalPerson) =>
    person.status === "active" && (
      <MailButton
        kind="reset"
        person={person}
        pending={sendReset.isPending}
        onClick={() => {
          sendReset.mutate(person.user_id, {
            onSuccess: (r) => {
              onNotice(
                t(r.mail === "sent" ? "mail.resetSent" : "mail.resetFailed"),
              );
            },
          });
        }}
      />
    );

  const [limit, setLimit] = useState(String(machine?.snapshot_limit ?? 0));
  const [peopleText, setPeopleText] = useState(
    String(machine?.people_limit ?? 0),
  );
  const [memory, setMemory] = useState(machine?.memory_snapshots ?? false);
  const [restoresText, setRestoresText] = useState(
    String(machine?.restore_limit ?? 0),
  );
  const [backupsText, setBackupsText] = useState(
    String(machine?.backup_limit ?? 0),
  );
  // Only an edit is held here, and only an edit is sent: a tab left open must not turn back on
  // what a colleague turned off since.
  const [deniedEdit, setDeniedEdit] = useState<string[] | null>(null);
  const [newOwner, setNewOwner] = useState("");
  const [error, setError] = useState<unknown>(null);
  const [pendingOwner, setPendingOwner] = useState<string | null>(null);
  const [pendingDetach, setPendingDetach] = useState<true | null>(null);
  const [pendingConfirm, setPendingConfirm] = useState<true | null>(null);
  // The risks a refused confirmation named: shown with the way to go ahead.
  const [confirmRefused, setConfirmRefused] = useState<{
    body: ExpectedIdentity;
    risks: string[];
  } | null>(null);
  // The owner change a container_risks refusal turned down, for the address it named.
  const [ownerRefused, setOwnerRefused] = useState<UpdateStaffPortal | null>(
    null,
  );
  const [pendingRemove, setPendingRemove] = useState<PortalPerson | null>(null);
  const [adding, setAdding] = useState(false);

  if (!machine || !owner) return null;

  const denied = deniedEdit ?? machine.denied_permissions;
  const deniedChanged = !sameDenied(denied, machine.denied_permissions);
  if (deniedEdit !== null && !deniedChanged) setDeniedEdit(null);

  const fields = fieldErrorsOf(error);
  const limitValue = Number.parseInt(limit, 10);
  const peopleValue = Number.parseInt(peopleText, 10);
  const restoresValue = Number.parseInt(restoresText, 10);
  const backupsValue = Number.parseInt(backupsText, 10);
  const limitsValid =
    Number.isInteger(limitValue) &&
    limitValue >= 0 &&
    Number.isInteger(peopleValue) &&
    peopleValue >= 0 &&
    restoresInRange(restoresValue) &&
    backupsInRange(backupsValue);
  const limitsChanged =
    restoresValue !== machine.restore_limit ||
    backupsValue !== machine.backup_limit ||
    limitValue !== machine.snapshot_limit ||
    peopleValue !== machine.people_limit ||
    memory !== machine.memory_snapshots ||
    deniedChanged;
  const scheduleText = scheduleSentence(machine, t, tPortal);
  const people = portal.people ?? [];
  // A lowered limit keeps everyone, so "over" is full too.
  const full = people.length >= machine.people_limit;

  const save = (
    body: Parameters<typeof update.mutateAsync>[0],
    done: () => void,
  ) => {
    setError(null);
    setOwnerRefused(null);
    onNotice(null);
    settle(update.mutateAsync(body), {
      action: `Updating the portal for guest ${String(vmid)}`,
      onSuccess: (result) => {
        done();
        if (body.owner_email !== undefined) {
          onNotice(mailSentence(t, result.mail));
        }
      },
      onError: (err) => {
        setError(err);
        if (riskCodesOf(err) !== null) setOwnerRefused(body);
      },
    });
  };
  const lost =
    machine.restore_attention_at !== null && isLost(kind, portal.restores?.[0]);
  // The refusal stands only while the address field still holds what it was for.
  const riskShown =
    riskCodesOf(error) !== null &&
    ownerRefused !== null &&
    ownerRefused.owner_email === newOwner.trim();

  return (
    <>
      {machine.state === "unavailable" && (
        <WarningCallout>
          {t(
            lost
              ? portal.restores?.[0]?.outcome === "failed_gone"
                ? "guest.gone"
                : "guest.lost"
              : "guest.unavailable",
          )}
        </WarningCallout>
      )}
      {machine.state === "review_needed" && (
        <WarningCallout>
          <p>{t("guest.reviewNeeded")}</p>
          {portal.identity !== undefined && (
            <IdentityCompare identity={portal.identity} />
          )}
          {/* Without the current guest there is nothing to confirm against. */}
          {portal.identity?.current != null && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="mt-1.5"
              disabled={confirmIdentity.isPending || !canGrant}
              onClick={() => {
                setPendingConfirm(true);
              }}
            >
              {t("guest.confirmIdentity")}
            </Button>
          )}
          {confirmRefused !== null &&
            confirmRefused.body.expected_uid ===
              portal.identity?.current?.uid &&
            confirmRefused.body.expected_created_at ===
              portal.identity.current.created_at && (
              <div className="mt-1.5">
                <RiskLines risks={confirmRefused.risks} />
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="mt-1.5"
                  disabled={confirmIdentity.isPending}
                  onClick={() => {
                    confirmIdentity.mutate(
                      { ...confirmRefused.body, acknowledge_risks: true },
                      {
                        onSuccess: () => {
                          setConfirmRefused(null);
                        },
                      },
                    );
                  }}
                >
                  {t("guest.handOverAnyway")}
                </Button>
              </div>
            )}
          {!canGrant && (
            <p className="mt-1.5 text-[13px]">
              {t("guest.needPermissions", { kind })}
            </p>
          )}
        </WarningCallout>
      )}
      {machine.suspended && (
        <WarningCallout>{t("guest.suspendedBanner")}</WarningCallout>
      )}
      {portal.risks !== undefined && portal.risks.length > 0 && !riskShown && (
        <WarningCallout title={t("guest.risksTitle")}>
          <RiskLines risks={portal.risks} />
        </WarningCallout>
      )}

      <Panel
        title={t("tab")}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={act.isPending}
              onClick={() => {
                act.mutate(machine.suspended ? "resume" : "suspend");
              }}
            >
              {machine.suspended ? t("guest.resume") : t("guest.suspend")}
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setPendingDetach(true);
              }}
            >
              {t("guest.detach")}
            </Button>
          </div>
        }
      >
        <h3 className="text-sm font-medium">{t("guest.owner")}</h3>
        <div className="divide-y">
          <PersonRow
            person={owner}
            actions={
              resetButton(owner) ||
              (owner.status === "invited" && (
                <MailButton
                  kind="resend"
                  person={owner}
                  pending={resend.isPending}
                  onClick={() => {
                    resend.mutate(owner.user_id, {
                      onSuccess: (r) => {
                        onNotice(
                          t(
                            r.mail === "sent"
                              ? "mail.resent"
                              : "mail.resendFailed",
                          ),
                        );
                      },
                    });
                  }}
                />
              ))
            }
          />
        </div>

        <div className="mt-4 flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-medium">
            {t("guest.people")}
            <span className="ml-2 font-normal text-muted-foreground">
              {t("guest.peopleCount", {
                count: people.length,
                limit: machine.people_limit,
              })}
            </span>
          </h3>
          {canGrant && (
            <Button
              variant="outline"
              size="sm"
              disabled={full}
              onClick={() => {
                onNotice(null);
                setAdding(true);
              }}
            >
              <UserPlus className="h-4 w-4" />
              {t("guest.addPerson")}
            </Button>
          )}
        </div>
        {canGrant && full && (
          <p className="pt-1 text-[13px] text-muted-foreground">
            {t("guest.peopleFull")}
          </p>
        )}
        {people.length === 0 ? (
          <p className="py-2 text-sm text-muted-foreground">
            {t("guest.noPeople")}
          </p>
        ) : (
          <div className="divide-y">
            {people.map((p) => (
              <PersonRow
                key={p.user_id}
                person={p}
                summary={permissionSummary(tPortal, p.permissions, kind)}
                actions={
                  <>
                    {resetButton(p)}
                    {p.status === "invited" && (
                      <MailButton
                        kind="resend"
                        person={p}
                        pending={resend.isPending}
                        onClick={() => {
                          resend.mutate(p.user_id, {
                            onSuccess: (r) => {
                              onNotice(
                                t(
                                  r.mail === "sent"
                                    ? "mail.resent"
                                    : "mail.resendFailed",
                                ),
                              );
                            },
                          });
                        }}
                      />
                    )}
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={t("guest.removeFor", { email: p.email })}
                      onClick={() => {
                        setPendingRemove(p);
                      }}
                    >
                      {t("guest.remove")}
                    </Button>
                  </>
                }
              />
            ))}
          </div>
        )}
      </Panel>

      <Panel title={t("guest.limits")}>
        <div className="space-y-4">
          <AllowedActions
            idPrefix="portal-limits"
            denied={denied}
            onChange={setDeniedEdit}
            kind={kind}
            hint={t("allow.hint")}
            error={fields["denied_permissions"]}
          />
          <LimitFields
            idPrefix="portal-limits"
            denied={denied}
            limit={limit}
            people={peopleText}
            memory={memory}
            restores={restoresText}
            backups={backupsText}
            onLimit={setLimit}
            onPeople={setPeopleText}
            onMemory={setMemory}
            onRestores={setRestoresText}
            onBackups={setBackupsText}
            errors={fields}
          />
          <p className="text-sm text-muted-foreground">
            {t("guest.scheduleLabel")}: {scheduleText}{" "}
            <span className="text-[12.5px]">{t("guest.scheduleNote")}</span>
          </p>
          <Button
            disabled={!limitsValid || !limitsChanged || update.isPending}
            onClick={() => {
              save(
                {
                  snapshot_limit: limitValue,
                  people_limit: peopleValue,
                  memory_snapshots: memory,
                  restore_limit: restoresValue,
                  backup_limit: backupsValue,
                  ...(deniedChanged ? { denied_permissions: denied } : {}),
                },
                () => undefined,
              );
            }}
          >
            {t("guest.saveLimits")}
          </Button>
        </div>
      </Panel>

      <RestoresPanel
        clusterId={clusterId}
        vmid={vmid}
        kind={kind}
        canGrant={canGrant}
        portal={portal}
      />

      <Panel title={t("guest.changeOwner")}>
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (newOwner.trim() !== "") setPendingOwner(newOwner.trim());
          }}
        >
          <div className="min-w-0 flex-1 space-y-2 basis-64">
            <Label htmlFor="portal-new-owner">{t("guest.newOwnerEmail")}</Label>
            <Input
              id="portal-new-owner"
              type="email"
              autoComplete="off"
              value={newOwner}
              onChange={(e) => {
                setNewOwner(e.target.value);
              }}
            />
            <FieldError message={fields["owner_email"]} />
          </div>
          <Button
            type="submit"
            variant="outline"
            disabled={!canGrant || newOwner.trim() === "" || update.isPending}
          >
            {t("guest.changeOwner")}
          </Button>
          {!canGrant && (
            <p className="w-full text-[13px] text-muted-foreground">
              {t("guest.needPermissions", { kind })}
            </p>
          )}
        </form>
      </Panel>

      {error !== null && (riskCodesOf(error) === null || riskShown) && (
        <SaveError
          error={error}
          onAcknowledge={() => {
            if (ownerRefused !== null) {
              save({ ...ownerRefused, acknowledge_risks: true }, () => {
                setNewOwner("");
              });
            }
          }}
        />
      )}

      <ConfirmDeleteDialog
        target={pendingOwner}
        onClose={() => {
          setPendingOwner(null);
        }}
        onConfirm={(email) => {
          save({ owner_email: email }, () => {
            setNewOwner("");
          });
        }}
        title={(email) =>
          t("guest.changeOwnerTitle", { guest: guestName, email })
        }
        description={() => t("guest.changeOwnerBody")}
        confirmLabel={t("guest.changeOwner")}
      />
      <ConfirmDeleteDialog
        target={pendingConfirm}
        onClose={() => {
          setPendingConfirm(null);
        }}
        onConfirm={() => {
          const current = portal.identity?.current;
          if (current == null) return;
          const body = {
            expected_uid: current.uid,
            expected_created_at: current.created_at,
          };
          setConfirmRefused(null);
          confirmIdentity.mutate(body, {
            onError: (err) => {
              const risks = riskCodesOf(err);
              if (risks !== null) setConfirmRefused({ body, risks });
            },
          });
        }}
        title={() => t("guest.confirmIdentityTitle", { guest: guestName })}
        description={() =>
          t("guest.confirmIdentityBody", {
            email: owner.email,
            stored: portal.identity?.stored.name ?? "",
            current: portal.identity?.current?.name ?? "",
          })
        }
        confirmLabel={t("guest.confirmIdentity")}
        destructive={false}
      />
      {adding && (
        <AddPersonDialog
          clusterId={clusterId}
          vmid={vmid}
          guestName={guestName}
          kind={kind}
          ownerId={owner.user_id}
          denied={machine.denied_permissions}
          onClose={() => {
            setAdding(false);
          }}
          onAdded={(mail) => {
            setAdding(false);
            onNotice(mailSentence(t, mail));
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={pendingRemove}
        onClose={() => {
          setPendingRemove(null);
        }}
        onConfirm={(p) => {
          removePerson.mutate(p.user_id);
        }}
        title={(p) => t("guest.removeTitle", { email: p.email })}
        description={() => t("guest.removeBody")}
        confirmLabel={t("guest.remove")}
      />
      <ConfirmDeleteDialog
        target={pendingDetach}
        onClose={() => {
          setPendingDetach(null);
        }}
        onConfirm={() => {
          detach.mutate();
        }}
        title={() => t("guest.detachTitle", { guest: guestName })}
        description={() => t("guest.detachBody")}
        confirmLabel={t("guest.detach")}
      />
    </>
  );
}

/** The guest handed over and the one holding the VMID now, side by side. */
function IdentityCompare({
  identity,
}: {
  identity: NonNullable<StaffPortal["identity"]>;
}) {
  const { t } = useTranslation("portal-admin");
  const { stored, current } = identity;
  const column = (
    heading: string,
    name: string,
    type: string,
    when: string,
    uid: string,
  ) => (
    <div className="min-w-0 flex-1 basis-40">
      <div className="text-[12.5px] font-medium">{heading}</div>
      <div className="break-all text-sm">{name}</div>
      <div className="text-[12.5px]">
        {type}, {when}
      </div>
      <div className="font-mono text-[12px]">{uid.slice(0, 8)}</div>
    </div>
  );
  return (
    <div className="mt-2 flex flex-wrap gap-4">
      {column(
        t("guest.handedOverAs"),
        stored.name,
        stored.type,
        t("guest.firstSeen", { when: formatDateTime(stored.first_seen) }),
        stored.uid,
      )}
      {current !== null &&
        column(
          t("guest.foundNow"),
          current.name,
          current.type,
          t("guest.created", { when: formatDateTime(current.created_at) }),
          current.uid,
        )}
    </div>
  );
}

/** Resend an invited person's invite, or send an active one a password reset link. */
function MailButton({
  kind,
  person,
  pending,
  onClick,
}: {
  kind: "resend" | "reset";
  person: PortalPerson;
  pending: boolean;
  onClick: () => void;
}) {
  const { t } = useTranslation("portal-admin");
  const label = kind === "resend" ? "guest.resend" : "guest.sendReset";
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={pending}
      aria-label={t(`${label}For`, { email: person.email })}
      onClick={onClick}
    >
      {t(label)}
    </Button>
  );
}
