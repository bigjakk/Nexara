import { useState } from "react";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { Field, FieldGrid } from "@/components/page/Field";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { describeError } from "@/lib/api-error";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { usePBSUsers } from "../access/api/pbs-access-queries";
import {
  usePBSTrafficRule,
  useSavePBSTrafficRule,
  type PBSTrafficBody,
  type PBSTrafficRule,
} from "./pbs-traffic-queries";
import {
  SIZE_UNITS,
  joinSize,
  parseSize,
  splitList,
  splitTimeframes,
  type SizeUnit,
} from "./size";

/** What PBS applies a rule to when no network is named (TrafficControlEdit.js). */
const ALL_NETWORKS = ["0.0.0.0/0", "::/0"];

const selectClass =
  "flex h-9 rounded-md border border-input bg-transparent px-2 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

interface Size {
  amount: string;
  unit: SizeUnit;
}

/** What the form holds: the boxes of PBS's TrafficControlEdit.js. */
interface Draft {
  name: string;
  rateIn: Size;
  burstIn: Size;
  rateOut: Size;
  burstOut: Size;
  comment: string;
  users: string[];
  network: string;
  timeframe: string;
}

const EMPTY: Draft = {
  name: "",
  rateIn: { amount: "", unit: "MiB" },
  burstIn: { amount: "", unit: "MiB" },
  rateOut: { amount: "", unit: "MiB" },
  burstOut: { amount: "", unit: "MiB" },
  comment: "",
  users: [],
  network: "",
  timeframe: "",
};

function draftOf(rule: PBSTrafficRule): Draft {
  return {
    name: rule.name,
    rateIn: parseSize(rule["rate-in"]),
    burstIn: parseSize(rule["burst-in"]),
    rateOut: parseSize(rule["rate-out"]),
    burstOut: parseSize(rule["burst-out"]),
    comment: rule.comment ?? "",
    users: rule.users ?? [],
    network: rule.network.join(", "),
    timeframe: (rule.timeframe ?? []).join("\n"),
  };
}

const SIZE_KEYS = [
  ["rateIn", "rate-in"],
  ["burstIn", "burst-in"],
  ["rateOut", "rate-out"],
  ["burstOut", "burst-out"],
] as const;

function sameList(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

/**
 * The body of a save: a create sends what is filled in; a change sends only
 * what differs from the read and clears an emptied setting with `delete`.
 * Users are left out where PBS has no such setting (usersOffered).
 */
function bodyOf(
  draft: Draft,
  opened: Draft | null,
  usersOffered: boolean,
): PBSTrafficBody {
  const body: PBSTrafficBody = {};
  const clear: string[] = [];
  for (const [field, key] of SIZE_KEYS) {
    const now = joinSize(draft[field].amount, draft[field].unit);
    const was =
      opened === null ? "" : joinSize(opened[field].amount, opened[field].unit);
    if (now === was) continue;
    if (now !== "") body[key] = now;
    else clear.push(key);
  }
  const comment = draft.comment.trim();
  if (comment !== (opened?.comment ?? "")) {
    if (comment !== "") body.comment = comment;
    else clear.push("comment");
  }
  const timeframe = splitTimeframes(draft.timeframe);
  if (!sameList(timeframe, splitTimeframes(opened?.timeframe ?? ""))) {
    if (timeframe.length > 0) body.timeframe = timeframe;
    else clear.push("timeframe");
  }
  if (usersOffered && !sameList(draft.users, opened?.users ?? [])) {
    if (draft.users.length > 0) body.users = draft.users;
    else clear.push("users");
  }
  const network = splitList(draft.network);
  if (opened === null || !sameList(network, splitList(opened.network))) {
    body.network = network.length > 0 ? network : ALL_NETWORKS;
  }
  if (clear.length > 0) body.delete = clear;
  return body;
}

/**
 * PBS's Add and Edit traffic control rule (config/TrafficControlView.js,
 * window/TrafficControlEdit.js): Name, Rate In and Out ("Unlimited"), Burst In
 * and Out ("Same as Rate"), Comment, Users ("Applies to all users"), Networks
 * and Timeframes. The sizes take PBS's units.
 */
export function PBSTrafficRuleDialog({
  pbsId,
  name,
  onClose,
}: {
  pbsId: string;
  /** The rule edited; null adds one. */
  name: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {name === null
              ? t("traffic.addTitle")
              : t("traffic.editTitle", { name })}
          </DialogTitle>
          <DialogDescription className="sr-only">
            {t("traffic.title")}
          </DialogDescription>
        </DialogHeader>
        {name === null ? (
          <Form
            pbsId={pbsId}
            name={null}
            opened={null}
            digest={undefined}
            onClose={onClose}
          />
        ) : (
          <EditForm pbsId={pbsId} name={name} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditForm({
  pbsId,
  name,
  onClose,
}: {
  pbsId: string;
  name: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  const read = usePBSTrafficRule(pbsId, name);
  const { opened, generation } = usePinnedRead(read);
  if (read.isError && opened === null) {
    return (
      <>
        <p role="alert" className="text-sm text-destructive">
          {describeError(read.error)}
        </p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
        </DialogFooter>
      </>
    );
  }
  if (opened === null) return <Skeleton className="h-40 w-full" />;
  return (
    <Form
      key={generation}
      pbsId={pbsId}
      name={name}
      opened={draftOf(opened)}
      digest={opened.digest}
      onClose={onClose}
    />
  );
}

function SizeInput({
  id,
  value,
  placeholder,
  onChange,
}: {
  id: string;
  value: Size;
  placeholder: string;
  onChange: (next: Size) => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  return (
    <div className="flex gap-2">
      <Input
        id={id}
        type="number"
        min={0}
        value={value.amount}
        placeholder={placeholder}
        onChange={(e) => {
          onChange({ ...value, amount: e.target.value });
        }}
      />
      <select
        aria-label={t("traffic.unit")}
        className={selectClass}
        value={value.unit}
        onChange={(e) => {
          onChange({ ...value, unit: e.target.value as SizeUnit });
        }}
      >
        {SIZE_UNITS.map((u) => (
          <option key={u} value={u}>
            {u}
          </option>
        ))}
      </select>
    </div>
  );
}

function Form({
  pbsId,
  name,
  opened,
  digest,
  onClose,
}: {
  pbsId: string;
  name: string | null;
  opened: Draft | null;
  digest: string | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  const save = useSavePBSTrafficRule(pbsId);
  const settle = useSaveOutcome();
  const version = usePBSVersion(pbsId);
  const usersOffered = pbsOffers(version, PBS_FEATURES.TRAFFIC_USERS);
  const users = usePBSUsers(pbsId, { enabled: usersOffered });
  const [draft, setDraft] = useState<Draft>(opened ?? EMPTY);
  const [error, setError] = useState("");
  const creating = name === null;
  const target = creating ? draft.name.trim() : name;
  const set = <K extends keyof Draft>(key: K, value: Draft[K]) => {
    setDraft((d) => ({ ...d, [key]: value }));
  };
  // A user the rule names stays listed even where the user list is not readable.
  const choices = [
    ...new Set([...draft.users, ...(users.data ?? []).map((u) => u.userid)]),
  ].sort();

  const onSave = () => {
    const body = bodyOf(draft, opened, usersOffered);
    if (!creating && Object.keys(body).length === 0) {
      onClose();
      return;
    }
    if (digest !== undefined) body.digest = digest;
    setError("");
    settle(save.mutateAsync({ name: target, create: creating, body }), {
      action: t("traffic.saving", { name: target }),
      onSuccess: onClose,
      onError: (err) => {
        setError(describeError(err) || t("traffic.saveFailed"));
      },
    });
  };

  return (
    <>
      <FieldGrid>
        <Field
          label={t("fields.name")}
          htmlFor="pbs-traffic-name"
          className="sm:col-span-2"
        >
          <Input
            id="pbs-traffic-name"
            value={draft.name}
            disabled={!creating}
            maxLength={32}
            autoComplete="off"
            onChange={(e) => {
              set("name", e.target.value);
            }}
          />
        </Field>
        <Field label={t("traffic.rateIn")} htmlFor="pbs-traffic-rate-in">
          <SizeInput
            id="pbs-traffic-rate-in"
            value={draft.rateIn}
            placeholder={t("traffic.unlimited")}
            onChange={(v) => {
              set("rateIn", v);
            }}
          />
        </Field>
        <Field label={t("traffic.rateOut")} htmlFor="pbs-traffic-rate-out">
          <SizeInput
            id="pbs-traffic-rate-out"
            value={draft.rateOut}
            placeholder={t("traffic.unlimited")}
            onChange={(v) => {
              set("rateOut", v);
            }}
          />
        </Field>
        <Field label={t("traffic.burstIn")} htmlFor="pbs-traffic-burst-in">
          <SizeInput
            id="pbs-traffic-burst-in"
            value={draft.burstIn}
            placeholder={t("traffic.sameAsRate")}
            onChange={(v) => {
              set("burstIn", v);
            }}
          />
        </Field>
        <Field label={t("traffic.burstOut")} htmlFor="pbs-traffic-burst-out">
          <SizeInput
            id="pbs-traffic-burst-out"
            value={draft.burstOut}
            placeholder={t("traffic.sameAsRate")}
            onChange={(v) => {
              set("burstOut", v);
            }}
          />
        </Field>
        <Field
          label={t("traffic.networks")}
          htmlFor="pbs-traffic-network"
          hint={t("traffic.networksHint")}
          className="sm:col-span-2"
        >
          <Input
            id="pbs-traffic-network"
            value={draft.network}
            placeholder={t("traffic.allNetworks")}
            autoComplete="off"
            onChange={(e) => {
              set("network", e.target.value);
            }}
          />
        </Field>
        {usersOffered && (
          <Field
            label={t("traffic.users")}
            hint={draft.users.length === 0 ? t("traffic.allUsers") : undefined}
            className="sm:col-span-2"
          >
            <div className="max-h-32 space-y-1 overflow-y-auto rounded-md border p-2">
              {choices.length === 0 && (
                <p className="text-sm text-muted-foreground">
                  {t("traffic.noUsers")}
                </p>
              )}
              {choices.map((userid) => (
                <label key={userid} className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={draft.users.includes(userid)}
                    onChange={(e) => {
                      set(
                        "users",
                        e.target.checked
                          ? [...draft.users, userid]
                          : draft.users.filter((u) => u !== userid),
                      );
                    }}
                  />
                  {userid}
                </label>
              ))}
            </div>
          </Field>
        )}
        <Field
          label={t("traffic.timeframes")}
          htmlFor="pbs-traffic-timeframe"
          hint={t("traffic.timeframesHint")}
          className="sm:col-span-2"
        >
          <Textarea
            id="pbs-traffic-timeframe"
            rows={2}
            value={draft.timeframe}
            placeholder={t("traffic.always")}
            spellCheck={false}
            onChange={(e) => {
              set("timeframe", e.target.value);
            }}
          />
        </Field>
        <Field
          label={t("fields.comment")}
          htmlFor="pbs-traffic-comment"
          className="sm:col-span-2"
        >
          <Input
            id="pbs-traffic-comment"
            value={draft.comment}
            maxLength={128}
            onChange={(e) => {
              set("comment", e.target.value);
            }}
          />
        </Field>
      </FieldGrid>
      {error !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button disabled={target === "" || save.isPending} onClick={onSave}>
          {save.isPending ? t("dialog.working") : t("common:save")}
        </Button>
      </DialogFooter>
    </>
  );
}
