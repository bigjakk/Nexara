import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import {
  useAddFirewallIPSetEntry,
  useFirewallSecurityGroups,
  useUpdateFirewallAlias,
  useUpdateFirewallIPSet,
  useUpdateFirewallIPSetEntry,
  useUpdateFirewallSecurityGroup,
  type FirewallAlias,
  type FirewallIPSet,
  type FirewallIPSetEntry,
  type FirewallSecurityGroup,
} from "@/features/networks/api/firewall-extra-queries";
import { useFirewallRefs } from "@/features/networks/api/firewall-rule-queries";
import { scopedRef } from "@/features/networks/lib/firewall-rules";
import {
  setsRefOf,
  type FirewallSetScope,
} from "@/features/networks/lib/firewall-scope";

/**
 * The firewall's edit dialogs (the cluster's, or a guest's aliases and IP sets), as Proxmox's (panel/IPSet.js,
 * grid/FirewallAliases.js, dc/SecurityGroups.js): an IP set's name and comment,
 * an entry's address, nomatch and comment, an alias's name, address and
 * comment, and a security group's name and comment. Renaming an alias or an IP
 * set does not rewrite the rules that name the old name, in Proxmox either;
 * renaming a security group does.
 */

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/** Open while `target` is set; the body is keyed on it, so a second dialog
 *  opened in place of the first starts afresh. */
function StateDialog<T>({
  target,
  identity,
  onClose,
  children,
}: {
  target: T | null;
  identity: (t: T) => string;
  onClose: () => void;
  children: (t: T) => ReactNode;
}) {
  return (
    <Dialog
      open={target !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      {target !== null && (
        <DialogContent key={identity(target)}>{children(target)}</DialogContent>
      )}
    </Dialog>
  );
}

function Footer({
  onClose,
  onSubmit,
  disabled,
  label,
  error,
}: {
  onClose: () => void;
  onSubmit: () => void;
  disabled: boolean;
  label: string;
  error: string;
}) {
  const { t } = useTranslation("networks");
  return (
    <>
      {error !== "" && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("firewallSetDialogs.cancel")}
        </Button>
        <Button onClick={onSubmit} disabled={disabled}>
          {label}
        </Button>
      </DialogFooter>
    </>
  );
}

/** What the entry dialog is open for: a new entry, or the edit of one. */
export type EntryDialogState =
  { mode: "add" } | { mode: "edit"; entry: FirewallIPSetEntry };

export function IPSetEntryDialog({
  scope,
  setName,
  existing,
  state,
  onClose,
}: {
  scope: FirewallSetScope;
  setName: string;
  /** The set's entries now, which the address suggestions leave out. */
  existing: readonly FirewallIPSetEntry[];
  state: EntryDialogState | null;
  onClose: () => void;
}) {
  return (
    <StateDialog
      target={state}
      identity={(s) => (s.mode === "add" ? "add" : `edit:${s.entry.cidr}`)}
      onClose={onClose}
    >
      {(s) => (
        <EntryForm
          scope={scope}
          setName={setName}
          existing={existing}
          entry={s.mode === "edit" ? s.entry : null}
          onClose={onClose}
        />
      )}
    </StateDialog>
  );
}

function EntryForm({
  scope,
  setName,
  existing,
  entry,
  onClose,
}: {
  scope: FirewallSetScope;
  setName: string;
  existing: readonly FirewallIPSetEntry[];
  entry: FirewallIPSetEntry | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const id = useId();
  const add = useAddFirewallIPSetEntry(scope, setName);
  const update = useUpdateFirewallIPSetEntry(scope, setName);
  const settle = useSaveOutcome();
  // Proxmox's entry editor offers the aliases (pveIPRefSelector, ref_type
  // alias), leaving out those the set already has.
  const refs = useFirewallRefs(setsRefOf(scope), entry === null);
  const taken = new Set(existing.map((e) => e.cidr));
  const aliases = (refs.data ?? [])
    .filter((r) => r.type === "alias")
    .map(scopedRef)
    .filter((ref) => !taken.has(ref));
  const [cidr, setCidr] = useState(entry?.cidr ?? "");
  const [nomatch, setNomatch] = useState((entry?.nomatch ?? 0) !== 0);
  const [comment, setComment] = useState(entry?.comment ?? "");
  const [error, setError] = useState("");
  const pending = add.isPending || update.isPending;

  const submit = () => {
    setError("");
    const shown = {
      onSuccess: onClose,
      onError: (e: unknown) => {
        setError(errorText(e));
      },
    };
    if (entry !== null) {
      settle(
        update.mutateAsync({
          cidr: entry.cidr,
          nomatch: nomatch ? 1 : 0,
          comment,
          digest: entry.digest ?? "",
        }),
        {
          ...shown,
          action: t("firewallSetDialogs.saveEntryAction", {
            cidr: entry.cidr,
            set: setName,
          }),
        },
      );
      return;
    }
    const body: { cidr: string; nomatch?: number; comment?: string } = {
      cidr: cidr.trim(),
    };
    if (nomatch) body.nomatch = 1;
    if (comment !== "") body.comment = comment;
    settle(add.mutateAsync(body), {
      ...shown,
      action: t("firewallSetDialogs.addEntryAction", { set: setName }),
    });
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {entry !== null
            ? t("firewallSetDialogs.editEntryTitle", { cidr: entry.cidr })
            : t("firewallSetDialogs.addEntryTitle", { set: setName })}
        </DialogTitle>
      </DialogHeader>
      <div className="space-y-4">
        <div className="space-y-2">
          <Label htmlFor={`${id}-cidr`}>{t("firewallSetDialogs.cidr")}</Label>
          {entry !== null ? (
            <p id={`${id}-cidr`} className="font-mono text-sm">
              {entry.cidr}
            </p>
          ) : (
            <>
              <Input
                id={`${id}-cidr`}
                list={`${id}-aliases`}
                autoComplete="off"
                placeholder={t("firewallSetDialogs.cidrPlaceholder")}
                value={cidr}
                onChange={(e) => {
                  setCidr(e.target.value);
                }}
              />
              <datalist id={`${id}-aliases`}>
                {aliases.map((ref) => (
                  <option key={ref} value={ref} />
                ))}
              </datalist>
            </>
          )}
        </div>
        <div className="flex items-center gap-2">
          <Checkbox
            id={`${id}-nomatch`}
            checked={nomatch}
            onCheckedChange={(v) => {
              setNomatch(v === true);
            }}
          />
          <Label htmlFor={`${id}-nomatch`}>nomatch</Label>
        </div>
        <p className="text-xs text-muted-foreground">
          {t("firewallSetDialogs.nomatchHint")}
        </p>
        <div className="space-y-2">
          <Label htmlFor={`${id}-comment`}>
            {t("firewallSetDialogs.comment")}
          </Label>
          <Input
            id={`${id}-comment`}
            value={comment}
            onChange={(e) => {
              setComment(e.target.value);
            }}
          />
        </div>
      </div>
      <Footer
        onClose={onClose}
        onSubmit={submit}
        disabled={pending || (entry === null && cidr.trim() === "")}
        label={
          entry !== null
            ? t("firewallSetDialogs.save")
            : t("firewallSetDialogs.add")
        }
        error={error}
      />
    </>
  );
}

/** An IP set's rename and comment edit (Proxmox's IPSet Edit). */
export function IPSetEditDialog({
  scope,
  target,
  onClose,
  onRenamed,
}: {
  scope: FirewallSetScope;
  target: FirewallIPSet | null;
  onClose: () => void;
  /** A rename went through: the set's old name and its new one. */
  onRenamed: (from: string, to: string) => void;
}) {
  return (
    <StateDialog target={target} identity={(s) => s.name} onClose={onClose}>
      {(s) => (
        <SetForm
          scope={scope}
          set={s}
          onClose={onClose}
          onRenamed={onRenamed}
        />
      )}
    </StateDialog>
  );
}

function SetForm({
  scope,
  set,
  onClose,
  onRenamed,
}: {
  scope: FirewallSetScope;
  set: FirewallIPSet;
  onClose: () => void;
  onRenamed: (from: string, to: string) => void;
}) {
  const { t } = useTranslation("networks");
  const id = useId();
  const update = useUpdateFirewallIPSet(scope);
  const settle = useSaveOutcome();
  const [name, setName] = useState(set.name);
  const [comment, setComment] = useState(set.comment ?? "");
  const [error, setError] = useState("");
  const renamed = name.trim() !== set.name;

  const submit = () => {
    setError("");
    const body: {
      name: string;
      rename?: string;
      comment: string;
      digest: string;
    } = { name: set.name, comment, digest: set.digest ?? "" };
    const to = name.trim();
    if (renamed) body.rename = to;
    settle(update.mutateAsync(body), {
      action: t("firewallSetDialogs.saveSetAction", { set: set.name }),
      onSuccess: () => {
        if (renamed) onRenamed(set.name, to);
        onClose();
      },
      onError: (e) => {
        setError(errorText(e));
      },
    });
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {t("firewallSetDialogs.editSetTitle", { set: set.name })}
        </DialogTitle>
      </DialogHeader>
      <div className="space-y-4">
        <div className="space-y-2">
          <Label htmlFor={`${id}-name`}>{t("firewallSetDialogs.name")}</Label>
          <Input
            id={`${id}-name`}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${id}-comment`}>
            {t("firewallSetDialogs.comment")}
          </Label>
          <Input
            id={`${id}-comment`}
            value={comment}
            onChange={(e) => {
              setComment(e.target.value);
            }}
          />
        </div>
        {renamed && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            {t("firewallSetDialogs.renameSetWarning")}
          </p>
        )}
      </div>
      <Footer
        onClose={onClose}
        onSubmit={submit}
        disabled={
          update.isPending ||
          name.trim() === "" ||
          (!renamed && comment === (set.comment ?? ""))
        }
        label={t("firewallSetDialogs.save")}
        error={error}
      />
    </>
  );
}

/** An alias's edit (Proxmox's Alias Edit): name, address and comment. */
export function AliasEditDialog({
  scope,
  target,
  onClose,
}: {
  scope: FirewallSetScope;
  target: FirewallAlias | null;
  onClose: () => void;
}) {
  return (
    <StateDialog target={target} identity={(a) => a.name} onClose={onClose}>
      {(a) => <AliasForm scope={scope} alias={a} onClose={onClose} />}
    </StateDialog>
  );
}

function AliasForm({
  scope,
  alias,
  onClose,
}: {
  scope: FirewallSetScope;
  alias: FirewallAlias;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const id = useId();
  const update = useUpdateFirewallAlias(scope);
  const settle = useSaveOutcome();
  const [name, setName] = useState(alias.name);
  const [cidr, setCidr] = useState(alias.cidr);
  const [comment, setComment] = useState(alias.comment ?? "");
  const [error, setError] = useState("");
  const renamed = name.trim() !== alias.name;

  const submit = () => {
    setError("");
    const body: {
      name: string;
      rename?: string;
      cidr: string;
      comment: string;
      digest: string;
    } = {
      name: alias.name,
      cidr: cidr.trim(),
      comment,
      digest: alias.digest ?? "",
    };
    if (renamed) body.rename = name.trim();
    settle(update.mutateAsync(body), {
      action: t("firewallSetDialogs.saveAliasAction", { alias: alias.name }),
      onSuccess: onClose,
      onError: (e) => {
        setError(errorText(e));
      },
    });
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {t("firewallSetDialogs.editAliasTitle", { alias: alias.name })}
        </DialogTitle>
      </DialogHeader>
      <div className="space-y-4">
        <div className="space-y-2">
          <Label htmlFor={`${id}-name`}>{t("firewallSetDialogs.name")}</Label>
          <Input
            id={`${id}-name`}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${id}-cidr`}>{t("firewallSetDialogs.cidr")}</Label>
          <Input
            id={`${id}-cidr`}
            value={cidr}
            onChange={(e) => {
              setCidr(e.target.value);
            }}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${id}-comment`}>
            {t("firewallSetDialogs.comment")}
          </Label>
          <Input
            id={`${id}-comment`}
            value={comment}
            onChange={(e) => {
              setComment(e.target.value);
            }}
          />
        </div>
        {renamed && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            {t("firewallSetDialogs.renameAliasWarning")}
          </p>
        )}
      </div>
      <Footer
        onClose={onClose}
        onSubmit={submit}
        disabled={
          update.isPending ||
          name.trim() === "" ||
          cidr.trim() === "" ||
          (!renamed &&
            cidr.trim() === alias.cidr &&
            comment === (alias.comment ?? ""))
        }
        label={t("firewallSetDialogs.save")}
        error={error}
      />
    </>
  );
}

/** A security group's rename and comment edit (Proxmox's SecurityGroupEdit),
 *  from the group list read afresh as it opens. */
export function SecurityGroupEditDialog({
  clusterId,
  target,
  onClose,
  onRenamed,
}: {
  clusterId: string;
  target: FirewallSecurityGroup | null;
  onClose: () => void;
  /** A rename went through: the group's old name and its new one. */
  onRenamed: (from: string, to: string) => void;
}) {
  return (
    <StateDialog target={target} identity={(g) => g.group} onClose={onClose}>
      {(g) => (
        <GroupEditor
          clusterId={clusterId}
          group={g.group}
          onClose={onClose}
          onRenamed={onRenamed}
        />
      )}
    </StateDialog>
  );
}

function GroupEditor({
  clusterId,
  group,
  onClose,
  onRenamed,
}: {
  clusterId: string;
  group: string;
  onClose: () => void;
  onRenamed: (from: string, to: string) => void;
}) {
  const { t } = useTranslation("networks");
  const query = useFirewallSecurityGroups(clusterId, true);
  const { opened, generation, reload } = usePinnedRead(query);
  const current = opened?.find((g) => g.group === group);
  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {t("firewallSetDialogs.editGroupTitle", { group })}
        </DialogTitle>
      </DialogHeader>
      {opened === null ? (
        query.isError && !query.isFetching ? (
          <Footer
            onClose={onClose}
            onSubmit={() => {
              void query.refetch();
            }}
            disabled={false}
            label={t("common:refresh")}
            error={t("firewallSetDialogs.groupReadFailed")}
          />
        ) : (
          <Skeleton className="h-32" />
        )
      ) : current === undefined ? (
        <Footer
          onClose={onClose}
          onSubmit={onClose}
          disabled
          label={t("firewallSetDialogs.save")}
          error={t("firewallSetDialogs.groupGone", { group })}
        />
      ) : (
        <GroupForm
          key={generation}
          clusterId={clusterId}
          group={current}
          reload={reload}
          onClose={onClose}
          onRenamed={onRenamed}
        />
      )}
    </>
  );
}

function GroupForm({
  clusterId,
  group,
  reload,
  onClose,
  onRenamed,
}: {
  clusterId: string;
  group: FirewallSecurityGroup;
  reload: () => Promise<boolean>;
  onClose: () => void;
  onRenamed: (from: string, to: string) => void;
}) {
  const { t } = useTranslation("networks");
  const id = useId();
  const update = useUpdateFirewallSecurityGroup(clusterId);
  const settle = useSaveOutcome();
  const [name, setName] = useState(group.group);
  const [comment, setComment] = useState(group.comment ?? "");
  const [error, setError] = useState("");
  // A 409: the list changed since it was read, or the new name is taken.
  const [conflict, setConflict] = useState(false);
  const [reloading, setReloading] = useState(false);
  // The new name while its rename waits on the confirmation: a rename
  // re-saves every node's and guest's firewall file (Groups.pm), where a
  // comment edit re-saves cluster.fw alone.
  const [confirmRename, setConfirmRename] = useState<string | null>(null);
  const renamed = name.trim() !== group.group;

  const save = () => {
    setError("");
    const to = name.trim();
    const body: {
      group: string;
      rename?: string;
      comment: string;
      digest: string;
    } = { group: group.group, comment, digest: group.digest ?? "" };
    if (renamed) body.rename = to;
    settle(update.mutateAsync(body), {
      action: t("firewallSetDialogs.saveGroupAction", { group: group.group }),
      onSuccess: () => {
        if (renamed) onRenamed(group.group, to);
        onClose();
      },
      onError: (e) => {
        setError(errorText(e));
        setConflict(e instanceof ApiClientError && e.status === 409);
      },
    });
  };
  const submit = () => {
    if (renamed) setConfirmRename(name.trim());
    else save();
  };
  const onReload = () => {
    setReloading(true);
    void reload().then((ok) => {
      setReloading(false);
      if (!ok) setError(t("firewallSetDialogs.groupReadFailed"));
    });
  };

  return (
    <>
      <div className="space-y-4">
        <div className="space-y-2">
          <Label htmlFor={`${id}-name`}>{t("firewallSetDialogs.name")}</Label>
          <Input
            id={`${id}-name`}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${id}-comment`}>
            {t("firewallSetDialogs.comment")}
          </Label>
          <Input
            id={`${id}-comment`}
            value={comment}
            onChange={(e) => {
              setComment(e.target.value);
            }}
          />
        </div>
        {renamed && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            {t("firewallSetDialogs.renameGroupWarning")}
          </p>
        )}
        {conflict && (
          <Button
            variant="link"
            size="sm"
            className="h-auto p-0"
            disabled={reloading}
            onClick={onReload}
          >
            {t("firewallSetDialogs.reloadGroups")}
          </Button>
        )}
      </div>
      <Footer
        onClose={onClose}
        onSubmit={submit}
        disabled={
          update.isPending ||
          reloading ||
          name.trim() === "" ||
          (!renamed && comment === (group.comment ?? ""))
        }
        label={t("firewallSetDialogs.save")}
        error={error}
      />
      <ConfirmDeleteDialog
        target={confirmRename}
        onClose={() => {
          setConfirmRename(null);
        }}
        onConfirm={save}
        title={(to) =>
          t("firewallSetDialogs.renameGroupTitle", { group: group.group, to })
        }
        description={() => t("firewallSetDialogs.renameGroupWarning")}
        confirmLabel={t("firewallSetDialogs.renameGroupConfirm")}
      />
    </>
  );
}
