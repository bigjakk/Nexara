import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { useFirewallSecurityGroups } from "../api/firewall-extra-queries";
import {
  ruleSetOwner,
  useCreateFirewallRule,
  useEditFirewallRule,
  useFirewallMacros,
  useFirewallRefs,
  type RuleSetRef,
} from "../api/firewall-rule-queries";
import {
  actionsFor,
  directionsOffered,
  icmpTypesFor,
  IP_PROTOCOLS,
  isICMPProto,
  LOG_LEVELS,
  lockOutKeys,
  lockOutRisk,
  needsProtocol,
  newRuleForm,
  RULE_LEVELS,
  ruleCreateBody,
  ruleEditDiff,
  ruleFormFrom,
  scopedRef,
  type LockOut,
  type RuleForm,
} from "../lib/firewall-rules";
import type { FirewallRule } from "../types/network";

/** What the dialog is open for: a new rule (or, with group, a security group
 *  inserted), an edit of `rule`, or a new rule filled from `rule`. */
export interface RuleDialogState {
  mode: "create" | "edit" | "copy";
  rule?: FirewallRule;
  group?: boolean;
}

/** A Select item cannot carry "", so "no macro" is spelled this way. */
const NO_MACRO = "__none__";

interface FirewallRuleDialogProps {
  target: RuleSetRef;
  /** What is open, or null while closed. */
  state: RuleDialogState | null;
  onClose: () => void;
  /** The rule list as it is cached now, for the lock-out check; without it,
   *  only the rule being saved is looked at. */
  rules?: readonly FirewallRule[];
  /** For a node's rule, the cluster's rules behind it, for the same check. */
  clusterRules?: readonly FirewallRule[] | undefined;
}

/**
 * Proxmox's rule editor for any of the five rule sets (FirewallRules.js
 * PVE.FirewallRulePanel and PVE.FirewallGroupRuleEdit). A create sends what
 * the form sets; an edit only what changed, with the list's digest.
 */
export function FirewallRuleDialog({
  target,
  state,
  onClose,
  rules,
  clusterRules,
}: FirewallRuleDialogProps) {
  return (
    <Dialog
      open={state !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      {state !== null && (
        <DialogContent className="sm:max-w-2xl">
          {/* Keyed on what is open, so a second dialog opened in place of the
              first starts afresh and the first one's save settles as gone. */}
          <RuleEditor
            key={`${state.mode}:${state.group === true ? "group" : ""}:${String(state.rule?.pos ?? "")}`}
            target={target}
            state={state}
            onClose={onClose}
            rules={rules ?? (state.rule !== undefined ? [state.rule] : [])}
            clusterRules={clusterRules}
          />
        </DialogContent>
      )}
    </Dialog>
  );
}

function RuleEditor({
  target,
  state,
  onClose,
  rules,
  clusterRules,
}: {
  target: RuleSetRef;
  state: RuleDialogState;
  onClose: () => void;
  rules: readonly FirewallRule[];
  clusterRules: readonly FirewallRule[] | undefined;
}) {
  const { t } = useTranslation("networks");
  const id = useId();
  const level = RULE_LEVELS[target.ruleSet];
  const [form, setForm] = useState<RuleForm>(() =>
    state.rule !== undefined
      ? ruleFormFrom(state.rule)
      : newRuleForm(target.ruleSet, state.group === true),
  );
  const [error, setError] = useState("");
  // Open, at the position of the rule it is about, while a save that could
  // lock the hosts out waits on its confirmation.
  const [confirmBlock, setConfirmBlock] = useState<LockOut | null>(null);
  const isGroupRule = form.type === "group";
  const editing = state.mode === "edit" ? state.rule : undefined;

  const create = useCreateFirewallRule(target);
  const edit = useEditFirewallRule(target);
  const settle = useSaveOutcome();
  const cluster = useCluster(target.clusterId).data;
  const refs = useFirewallRefs(target, !isGroupRule);
  const macros = useFirewallMacros(target.clusterId, !isGroupRule);
  const groups = useFirewallSecurityGroups(isGroupRule ? target.clusterId : "");

  const directions = directionsOffered(
    target.ruleSet,
    cluster?.pve_version ?? "",
    state.rule?.type,
  );
  const actions = actionsFor(form.type);
  const hasMacro = form.macro !== "";
  const icmp = isICMPProto(form.proto);
  const missingProto = needsProtocol(form, target.ruleSet);
  const diff =
    editing !== undefined
      ? ruleEditDiff(editing, form, target.ruleSet)
      : undefined;
  const pending = create.isPending || edit.isPending;
  const blocked =
    pending ||
    missingProto ||
    (isGroupRule && form.action === "") ||
    (diff !== undefined && Object.keys(diff).length === 0);

  const set = (patch: Partial<RuleForm>) => {
    setForm((f) => ({ ...f, ...patch }));
  };

  const owner = ruleSetOwner(target);
  const submit = () => {
    if (blocked) return;
    // A save that leaves a match-all inbound DROP with fewer rules ahead of
    // it can cut a host off (lockOutRisk), so it asks first.
    const risk = lockOutRisk(
      target.ruleSet,
      rules,
      editing !== undefined
        ? { kind: "edit", pos: editing.pos, rule: form }
        : { kind: "create", rule: form },
      clusterRules,
    );
    if (risk !== null) {
      setConfirmBlock(risk);
      return;
    }
    send();
  };
  const send = () => {
    setError("");
    const shown = {
      onSuccess: onClose,
      onError: (e: unknown) => {
        setError(e instanceof Error ? e.message : String(e));
      },
    };
    if (editing !== undefined && diff !== undefined) {
      settle(
        edit.mutateAsync({
          pos: editing.pos,
          digest: editing.digest,
          rule: diff,
        }),
        {
          ...shown,
          action: t("firewallRuleDialog.saveAction", {
            pos: String(editing.pos),
            owner,
          }),
        },
      );
      return;
    }
    settle(create.mutateAsync(ruleCreateBody(form, target.ruleSet)), {
      ...shown,
      action: t("firewallRuleDialog.addAction", { owner }),
    });
  };

  const pos = String(state.rule?.pos ?? "");
  const title =
    state.mode === "edit"
      ? isGroupRule
        ? t("firewallRuleDialog.titleEditGroup", { pos })
        : t("firewallRuleDialog.titleEdit", { pos })
      : state.mode === "copy"
        ? t("firewallRuleDialog.titleCopy", { pos })
        : isGroupRule
          ? t("firewallRuleDialog.titleInsertGroup")
          : t("firewallRuleDialog.titleAdd");

  const refList = `${id}-refs`;
  const protoList = `${id}-protos`;
  const icmpList = `${id}-icmp`;
  // A stored macro Proxmox no longer lists is still offered, so an edit can
  // keep it.
  const macroNames = (macros.data ?? []).map((m) => m.macro);
  const macroItems =
    form.macro !== "" && !macroNames.includes(form.macro)
      ? [{ macro: form.macro, descr: "" }, ...(macros.data ?? [])]
      : (macros.data ?? []);

  const interfaceField = level.iface && (
    <div className="space-y-2">
      <Label htmlFor={`${id}-iface`}>{t("firewallRuleDialog.interface")}</Label>
      <Input
        id={`${id}-iface`}
        value={form.iface}
        maxLength={20}
        onChange={(e) => {
          set({ iface: e.target.value });
        }}
      />
    </div>
  );
  const enableField = (
    <div className="flex items-center gap-2 pt-1">
      <Checkbox
        id={`${id}-enable`}
        checked={form.enable}
        onCheckedChange={(v) => {
          set({ enable: v === true });
        }}
      />
      <Label htmlFor={`${id}-enable`}>{t("firewallRuleDialog.enable")}</Label>
    </div>
  );
  const commentField = (
    <div className="space-y-2">
      <Label htmlFor={`${id}-comment`}>{t("firewallRuleDialog.comment")}</Label>
      <Input
        id={`${id}-comment`}
        value={form.comment}
        onChange={(e) => {
          set({ comment: e.target.value });
        }}
      />
    </div>
  );

  return (
    <>
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
      </DialogHeader>
      {isGroupRule ? (
        <div className="space-y-4">
          <div className="space-y-2">
            <Label>{t("securityGroup")}</Label>
            <Select
              value={form.action}
              onValueChange={(v) => {
                set({ action: v });
              }}
            >
              <SelectTrigger aria-label={t("securityGroup")}>
                <SelectValue placeholder={t("chooseSecurityGroup")} />
              </SelectTrigger>
              <SelectContent>
                {(groups.data ?? []).map((g) => (
                  <SelectItem key={g.group} value={g.group}>
                    {g.group}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {groups.data?.length === 0 && (
              <p className="text-xs text-muted-foreground">
                {t("noSecurityGroups")}
              </p>
            )}
            {groups.isError && (
              <p className="text-xs text-destructive">
                {t("failedLoadSecurityGroups")}
              </p>
            )}
          </div>
          {interfaceField}
          {enableField}
          {commentField}
        </div>
      ) : (
        <div className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-4">
              <div className="space-y-2">
                <Label>{t("firewallRuleDialog.direction")}</Label>
                <Select
                  value={form.type}
                  onValueChange={(v) => {
                    // Proxmox's setValidActions: a forward rule cannot REJECT.
                    set({
                      type: v,
                      action: actionsFor(v).includes(form.action)
                        ? form.action
                        : "ACCEPT",
                    });
                  }}
                >
                  <SelectTrigger aria-label={t("firewallRuleDialog.direction")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {directions.map((d) => (
                      <SelectItem key={d} value={d}>
                        {d}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label>{t("firewallRuleDialog.action")}</Label>
                <Select
                  value={form.action}
                  onValueChange={(v) => {
                    set({ action: v });
                  }}
                >
                  <SelectTrigger aria-label={t("firewallRuleDialog.action")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {actions.map((a) => (
                      <SelectItem key={a} value={a}>
                        {a}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              {interfaceField}
              <div className="space-y-2">
                <Label htmlFor={`${id}-source`}>
                  {t("firewallRuleDialog.source")}
                </Label>
                <Input
                  id={`${id}-source`}
                  list={refList}
                  autoComplete="off"
                  maxLength={512}
                  placeholder={t("firewallRuleDialog.addressPlaceholder")}
                  value={form.source}
                  onChange={(e) => {
                    set({ source: e.target.value });
                  }}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor={`${id}-dest`}>
                  {t("firewallRuleDialog.destination")}
                </Label>
                <Input
                  id={`${id}-dest`}
                  list={refList}
                  autoComplete="off"
                  maxLength={512}
                  placeholder={t("firewallRuleDialog.addressPlaceholder")}
                  value={form.dest}
                  onChange={(e) => {
                    set({ dest: e.target.value });
                  }}
                />
              </div>
              <datalist id={refList}>
                {(refs.data ?? []).map((r) => (
                  <option key={scopedRef(r)} value={scopedRef(r)}>
                    {r.comment ? `${r.type}: ${r.comment}` : r.type}
                  </option>
                ))}
              </datalist>
            </div>
            <div className="space-y-4">
              {enableField}
              <div className="space-y-2">
                <Label>{t("firewallRuleDialog.macro")}</Label>
                <Select
                  value={form.macro === "" ? NO_MACRO : form.macro}
                  onValueChange={(v) => {
                    // Proxmox clears protocol and ports when a macro is picked.
                    set(
                      v === NO_MACRO
                        ? { macro: "" }
                        : {
                            macro: v,
                            proto: "",
                            sport: "",
                            dport: "",
                            icmpType: "",
                          },
                    );
                  }}
                >
                  <SelectTrigger aria-label={t("firewallRuleDialog.macro")}>
                    <SelectValue>
                      {form.macro === ""
                        ? t("firewallRuleDialog.none")
                        : form.macro}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={NO_MACRO}>
                      {t("firewallRuleDialog.none")}
                    </SelectItem>
                    {macroItems.map((m) => (
                      <SelectItem key={m.macro} value={m.macro}>
                        {m.macro}
                        {m.descr !== "" && (
                          <span className="ml-2 text-muted-foreground">
                            {m.descr}
                          </span>
                        )}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label htmlFor={`${id}-proto`}>
                  {t("firewallRuleDialog.protocol")}
                </Label>
                <Input
                  id={`${id}-proto`}
                  list={protoList}
                  autoComplete="off"
                  disabled={hasMacro}
                  className={missingProto ? "border-destructive" : undefined}
                  value={form.proto}
                  onChange={(e) => {
                    set({ proto: e.target.value });
                  }}
                />
                <datalist id={protoList}>
                  {IP_PROTOCOLS.map((p) => (
                    <option key={p.p} value={p.p}>
                      {`${String(p.n)}: ${p.d}`}
                    </option>
                  ))}
                </datalist>
                {missingProto && (
                  <p className="text-xs text-destructive">
                    {t("firewallRuleDialog.protocolIsRequiredWhenA")}
                  </p>
                )}
              </div>
              <div className="space-y-2">
                <Label htmlFor={`${id}-sport`}>
                  {t("firewallRuleDialog.sourcePort")}
                </Label>
                <Input
                  id={`${id}-sport`}
                  disabled={hasMacro}
                  placeholder={t("firewallRuleDialog.portPlaceholder")}
                  value={form.sport}
                  onChange={(e) => {
                    set({ sport: e.target.value });
                  }}
                />
              </div>
              {icmp ? (
                <div className="space-y-2">
                  <Label htmlFor={`${id}-icmp`}>
                    {t("firewallRuleDialog.icmpType")}
                  </Label>
                  <Input
                    id={`${id}-icmp`}
                    list={icmpList}
                    autoComplete="off"
                    value={form.icmpType}
                    onChange={(e) => {
                      set({ icmpType: e.target.value });
                    }}
                  />
                  <datalist id={icmpList}>
                    {icmpTypesFor(form.proto).map((it) => (
                      <option key={it.name} value={it.name}>
                        {it.type}
                      </option>
                    ))}
                  </datalist>
                </div>
              ) : (
                <div className="space-y-2">
                  <Label htmlFor={`${id}-dport`}>
                    {t("firewallRuleDialog.destinationPort")}
                  </Label>
                  <Input
                    id={`${id}-dport`}
                    disabled={hasMacro}
                    placeholder={t("firewallRuleDialog.portPlaceholder")}
                    value={form.dport}
                    onChange={(e) => {
                      set({ dport: e.target.value });
                    }}
                  />
                </div>
              )}
              <div className="space-y-2">
                <Label>{t("firewallRuleDialog.logLevel")}</Label>
                <Select
                  value={form.log}
                  onValueChange={(v) => {
                    set({ log: v });
                  }}
                >
                  <SelectTrigger aria-label={t("firewallRuleDialog.logLevel")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {LOG_LEVELS.map((l) => (
                      <SelectItem key={l} value={l}>
                        {l}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
          </div>
          {commentField}
          {form.type === "forward" && (
            <p className="text-xs text-muted-foreground">
              {t("firewallRuleDialog.forwardHint")}
            </p>
          )}
        </div>
      )}
      {error !== "" && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("firewallRuleDialog.cancel")}
        </Button>
        <Button onClick={submit} disabled={blocked}>
          {state.mode === "edit"
            ? t("firewallRuleDialog.save")
            : t("firewallRuleDialog.add")}
        </Button>
      </DialogFooter>
      <ConfirmDeleteDialog
        target={confirmBlock}
        onClose={() => {
          setConfirmBlock(null);
        }}
        onConfirm={send}
        title={(risk) =>
          t(lockOutKeys(target.ruleSet, risk).title, { node: target.id })
        }
        description={(risk) =>
          t(lockOutKeys(target.ruleSet, risk).description, {
            pos: String(risk.pos),
          })
        }
        confirmLabel={
          state.mode === "edit"
            ? t("firewallRuleDialog.blockSaveConfirm")
            : t("firewallRuleDialog.blockConfirm")
        }
      />
    </>
  );
}
