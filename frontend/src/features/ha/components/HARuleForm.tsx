import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  useCreateHARule,
  useCreateHAResource,
  useHAGroups,
  useHAResources,
  useHARules,
  useUpdateHARule,
  haResourceHasFailback,
  haGuestKind,
  haStateOptions,
  HA_STATE_NEEDS_EXECUTE,
  parseNodePriorities,
  parseRetryCount,
  serializeNodePriorities,
  type HARuleEntry,
} from "@/features/ha/api/ha-queries";
import { NodePriorityGrid } from "./NodePriorityGrid";
import { ApiClientError, sessionScope } from "@/lib/api-client";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { everyNodeAtLeast, PVE_NODE_FEATURES } from "@/lib/pve-version";
import type { VMResponse } from "@/types/api";
import type { NodeResponse } from "@/types/api";
import { useTranslation } from "react-i18next";

type RuleType = "node-affinity" | "resource-affinity";
type Affinity = "positive" | "negative";

/** Requested-state options offered when inline-adding a resource to HA management. */

function vmToSID(vm: VMResponse): string {
  return `${vm.type === "lxc" ? "ct" : "vm"}:${String(vm.vmid)}`;
}

/**
 * Proxmox `pve-configid` format: must start with a letter, then one or more
 * letters/digits/hyphen/underscore (so at least 2 chars) — no spaces or other
 * punctuation. Proxmox otherwise rejects the rule with
 * "invalid configuration ID '<name>'"; we mirror the rule client-side to flag
 * it before submit instead of after a round-trip.
 */
const CONFIG_ID_RE = /^[A-Za-z][A-Za-z0-9_-]+$/;

function validateRuleName(name: string): string | null {
  if (!name) return null; // empty is covered by the required attr + disabled submit
  if (!CONFIG_ID_RE.test(name)) {
    return "Use letters, numbers, hyphens, and underscores only — no spaces. Must start with a letter and be at least 2 characters.";
  }
  return null;
}

interface CommonProps {
  clusterId: string;
  /**
   * The cluster's Proxmox VE version, which decides whether the inline
   * add-to-HA may offer and send failback (haResourceHasFailback). The HA tab
   * only offers rules from PVE 9, where it always may; the gate is here so
   * this form cannot send PVE 8 a key it refuses whoever renders it.
   */
  pveVersion: string;
  allVMs: VMResponse[];
  allNodes: NodeResponse[];
  onSuccess: () => void;
}

interface CreateProps extends CommonProps {
  mode: "create";
}

interface EditProps extends CommonProps {
  mode: "edit";
  /** The rule as read; its digest, when it has one, goes with the save. */
  rule: HARuleEntry;
  /** Reads the rule again, offered when a save was refused as stale (409). */
  onReload?: () => void;
}

type Props = CreateProps | EditProps;

/** Translate Proxmox HA rule errors into a friendlier message + hint. */
function describeHARuleError(err: unknown): { title: string; hint?: string } {
  const raw =
    err instanceof ApiClientError
      ? err.body.message
      : err instanceof Error
        ? err.message
        : String(err);
  const unmanaged = /cannot use unmanaged resource\(s\)\s+([^.]+)/i.exec(raw);
  if (unmanaged?.[1]) {
    return {
      title: `Some selected resources aren't HA-managed yet: ${unmanaged[1].trim()}`,
      hint: 'Tick "Add to HA management" above, or add them on the Resources tab first.',
    };
  }
  return { title: raw || "Operation failed" };
}

export function HARuleForm(props: Props) {
  const { t } = useTranslation("ha");
  const createMut = useCreateHARule(props.clusterId);
  const updateMut = useUpdateHARule(props.clusterId);
  const createResourceMut = useCreateHAResource(props.clusterId);
  const settle = useSaveOutcome();
  const haResourcesQuery = useHAResources(props.clusterId);
  const groupsQuery = useHAGroups(props.clusterId);
  const hasFailback = haResourceHasFailback(props.pveVersion);

  const managedSIDs = useMemo(() => {
    const set = new Set<string>();
    for (const r of haResourcesQuery.data ?? []) set.add(r.sid);
    return set;
  }, [haResourcesQuery.data]);

  const initial = props.mode === "edit" ? props.rule : null;
  const initialType: RuleType =
    (initial?.type as RuleType | undefined) ?? "node-affinity";
  // A node affinity rule's direction (pve-ha-manager 5.2.5), positive unless
  // the rule says otherwise.
  const initialNodeAffinity: Affinity =
    initialType === "node-affinity" && initial?.affinity === "negative"
      ? "negative"
      : "positive";

  const [name, setName] = useState(initial?.rule ?? "");
  const [type, setType] = useState<RuleType>(initialType);
  const [selectedSIDs, setSelectedSIDs] = useState<Set<string>>(() => {
    if (!initial?.resources) return new Set();
    return new Set(
      initial.resources
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean),
    );
  });
  const [nodePriorities, setNodePriorities] = useState<Map<string, number>>(
    () => parseNodePriorities(initial?.nodes),
  );
  const [nodeAffinity, setNodeAffinity] =
    useState<Affinity>(initialNodeAffinity);
  const [strict, setStrict] = useState<boolean>(initial?.strict === 1);
  const [affinity, setAffinity] = useState<"positive" | "negative">(
    (initial?.affinity as "positive" | "negative" | undefined) ?? "positive",
  );
  const [comment, setComment] = useState(initial?.comment ?? "");
  // Proxmox's Enable, on by default for a new rule.
  const [enabled, setEnabled] = useState<boolean>(initial?.disable !== 1);
  // The save was refused for a stale digest: Reload is offered.
  const [stale, setStale] = useState(false);

  // Inline HA-management of selected resources Proxmox doesn't track yet.
  // When enabled, those resources are created (with the settings below) before
  // the rule itself, so Proxmox no longer rejects the rule as "unmanaged".
  const [autoManage, setAutoManage] = useState(true);
  const [resState, setResState] = useState<string>("started");
  const [resGroup, setResGroup] = useState<string>("__none__");
  const [resMaxRestart, setResMaxRestart] = useState<string>("1");
  const [resMaxRelocate, setResMaxRelocate] = useState<string>("1");
  const [resFailback, setResFailback] = useState<boolean>(true);
  const [submitError, setSubmitError] = useState<{
    title: string;
    hint?: string;
  } | null>(null);
  const [vmFilter, setVmFilter] = useState("");

  // Re-seeds the fields when a DIFFERENT rule is handed in. Keyed on the rule,
  // not on props, which is a new object on every render of the parent: keyed
  // on props it reset an unsaved edit whenever the HA tab's polls re-rendered.
  useEffect(() => {
    if (!initial) return;
    setName(initial.rule);
    setType(initial.type as RuleType);
    setSelectedSIDs(
      new Set(
        initial.resources
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      ),
    );
    setNodePriorities(parseNodePriorities(initial.nodes));
    setNodeAffinity(initialNodeAffinity);
    setStrict(initial.strict === 1);
    setAffinity(
      (initial.affinity as "positive" | "negative" | undefined) ?? "positive",
    );
    setComment(initial.comment ?? "");
    setEnabled(initial.disable !== 1);
  }, [initial, initialNodeAffinity]);

  // Negative node affinity from pve-ha-manager 5.2.5: offered when no node is
  // known to be older, or for a rule that already is one.
  const nodeAffinityOffered =
    everyNodeAtLeast(
      props.allNodes.map((n) => n.pve_version),
      PVE_NODE_FEATURES.HA_NODE_AFFINITY_NEGATIVE,
    ) || initialNodeAffinity === "negative";

  // As Proxmox's editor: a switch the user makes inverts the checked nodes.
  const switchNodeAffinity = (next: Affinity) => {
    if (next === nodeAffinity) return;
    setNodeAffinity(next);
    if (nodePriorities.size > 0 && props.allNodes.length > 0) {
      setNodePriorities(
        new Map(
          props.allNodes
            .filter((n) => !nodePriorities.has(n.name))
            .map((n) => [n.name, 0]),
        ),
      );
    }
  };

  const toggleSID = (sid: string, checked: boolean) => {
    const next = new Set(selectedSIDs);
    if (checked) next.add(sid);
    else next.delete(sid);
    setSelectedSIDs(next);
  };

  // Validate the rule name against Proxmox's config-ID format up front (create
  // mode only — in edit mode the name is locked and already accepted).
  const nameError = useMemo(
    () => (props.mode === "create" ? validateRuleName(name) : null),
    [name, props.mode],
  );

  // Filter the resource list by SID / name / vmid for the search box.
  const filteredVMs = useMemo(() => {
    const q = vmFilter.trim().toLowerCase();
    if (!q) return props.allVMs;
    return props.allVMs.filter(
      (vm) =>
        vmToSID(vm).toLowerCase().includes(q) ||
        vm.name.toLowerCase().includes(q) ||
        String(vm.vmid).includes(q),
    );
  }, [props.allVMs, vmFilter]);

  // A state other than ignored takes execute on every guest it is set for.
  const { canExecute } = usePermissions();

  // Pre-flight: which selected SIDs aren't yet HA-managed?
  const unmanagedSelected = useMemo(() => {
    if (!haResourcesQuery.isSuccess) return [] as string[];
    const out: string[] = [];
    for (const sid of selectedSIDs) {
      if (!managedSIDs.has(sid)) out.push(sid);
    }
    return out;
  }, [selectedSIDs, managedSIDs, haResourcesQuery.isSuccess]);
  const canPower = unmanagedSelected.every((sid) =>
    canExecute(haGuestKind(sid)),
  );
  // Without the permission only ignored can be asked for.
  const stateToSet = canPower ? resState : "ignored";

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setSubmitError(null);
    setStale(false);
    const resources = Array.from(selectedSIDs).join(",");
    // A negative rule takes bare nodes: Proxmox refuses priorities on one.
    const nodesStr = serializeNodePriorities(
      nodePriorities,
      nodeAffinity === "positive",
    );

    // The session this was saved in. The writes below outlive the dialog, and
    // a sign-out with it: once that session has ended, no further write goes
    // out for it — each changes the cluster's HA configuration, and would carry
    // whoever signs in next's token.
    const ended = sessionScope();

    const write = async () => {
      // Bring any not-yet-managed selections under HA first, so Proxmox accepts
      // the rule. Sequential — concurrent writes contend on the HA config lock.
      if (autoManage && unmanagedSelected.length > 0) {
        // 10 is the inputs' own max; parseRetryCount says why not parseInt.
        const maxRestartNum = parseRetryCount(resMaxRestart, 10);
        const maxRelocateNum = parseRetryCount(resMaxRelocate, 10);
        const groupValue = resGroup === "__none__" ? "" : resGroup;
        for (const sid of unmanagedSelected) {
          if (ended()) return;
          await createResourceMut.mutateAsync({
            sid,
            state: stateToSet,
            ...(groupValue ? { group: groupValue } : {}),
            ...(maxRestartNum !== undefined
              ? { max_restart: maxRestartNum }
              : {}),
            ...(maxRelocateNum !== undefined
              ? { max_relocate: maxRelocateNum }
              : {}),
            ...(hasFailback ? { failback: resFailback ? 1 : 0 } : {}),
          });
        }
      }

      if (ended()) return;

      if (props.mode === "create") {
        await createMut.mutateAsync({
          rule: name,
          type,
          resources,
          ...(type === "node-affinity"
            ? {
                nodes: nodesStr,
                strict: strict ? 1 : 0,
                // Positive is the default, which a Proxmox before 9.2.6
                // would refuse as a key it does not know.
                ...(nodeAffinity === "negative"
                  ? { affinity: "negative" }
                  : {}),
              }
            : {
                affinity,
              }),
          ...(comment ? { comment } : {}),
          ...(enabled ? {} : { disable: 1 }),
        });
      } else {
        await updateMut.mutateAsync({
          rule: props.rule.rule,
          type,
          resources,
          ...(type === "node-affinity"
            ? {
                nodes: nodesStr,
                strict: strict ? 1 : 0,
                // Sent only when changed; positive leaves as delete=affinity.
                ...(nodeAffinity !== initialNodeAffinity
                  ? { affinity: nodeAffinity }
                  : {}),
              }
            : {
                affinity,
              }),
          comment,
          disable: enabled ? 0 : 1,
          ...(props.rule.digest !== undefined
            ? { digest: props.rule.digest }
            : {}),
        });
      }
    };
    // The form shows a failure itself (the hooks opt out of the app's toast),
    // and one that lands after it was closed is toasted instead.
    settle(write(), {
      action: t("haRuleFormActions.savingHARule", {
        rule: props.mode === "create" ? name : props.rule.rule,
      }),
      onSuccess: () => {
        props.onSuccess();
      },
      onError: (err) => {
        setSubmitError(describeHARuleError(err));
        setStale(err instanceof ApiClientError && err.status === 409);
      },
    });
  };

  const isPending =
    createResourceMut.isPending || createMut.isPending || updateMut.isPending;
  const groups = groupsQuery.data ?? [];
  // A save refused as stale stays shut until the rule is read again.
  const reload = props.mode === "edit" ? props.onReload : undefined;
  const submitDisabled =
    isPending ||
    (stale && reload !== undefined) ||
    !name ||
    nameError !== null ||
    selectedSIDs.size === 0 ||
    (type === "node-affinity" && nodePriorities.size === 0);

  return (
    <form onSubmit={handleSubmit} className="space-y-4">
      <div className="space-y-2">
        <Label>Rule name</Label>
        <Input
          value={name}
          onChange={(e) => {
            setName(e.target.value);
          }}
          required
          disabled={props.mode === "edit"}
          placeholder="my-rule"
          aria-invalid={nameError !== null}
          className={
            nameError
              ? "border-destructive focus-visible:ring-destructive"
              : undefined
          }
        />
        {nameError && <p className="text-xs text-destructive">{nameError}</p>}
      </div>

      <div className="space-y-2">
        <Label>Type</Label>
        <Select
          value={type}
          onValueChange={(v) => {
            setType(v as RuleType);
          }}
          disabled={props.mode === "edit"}
        >
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="node-affinity">Node affinity</SelectItem>
            <SelectItem value="resource-affinity">Resource affinity</SelectItem>
          </SelectContent>
        </Select>
      </div>

      <div className="space-y-2">
        <Label>Resources</Label>
        {props.allVMs.length > 0 && (
          <div className="relative">
            <Search className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input
              placeholder="Search by name or ID…"
              value={vmFilter}
              onChange={(e) => {
                setVmFilter(e.target.value);
              }}
              className="h-8 pl-8"
            />
          </div>
        )}
        <div className="max-h-40 overflow-y-auto rounded-md border p-2 space-y-1">
          {props.allVMs.length === 0 && (
            <p className="text-sm text-muted-foreground">No VMs/CTs found</p>
          )}
          {props.allVMs.length > 0 && filteredVMs.length === 0 && (
            <p className="text-sm text-muted-foreground">
              No VMs/CTs match “{vmFilter}”
            </p>
          )}
          {filteredVMs.map((vm) => {
            const sid = vmToSID(vm);
            const isManaged = managedSIDs.has(sid);
            return (
              <label
                key={vm.id}
                className="flex items-center gap-2 text-sm cursor-pointer hover:bg-muted/50 rounded px-1 py-0.5"
              >
                <Checkbox
                  checked={selectedSIDs.has(sid)}
                  onCheckedChange={(c) => {
                    toggleSID(sid, c === true);
                  }}
                />
                <span className="font-mono text-xs">{sid}</span>
                <span className="text-muted-foreground">{vm.name}</span>
                {!isManaged && (
                  <span className="ml-auto text-[10px] uppercase tracking-wide text-amber-600 dark:text-amber-400">
                    not HA-managed
                  </span>
                )}
              </label>
            );
          })}
        </div>
        {selectedSIDs.size > 0 && (
          <p className="text-xs text-muted-foreground">
            {selectedSIDs.size} selected
          </p>
        )}
        {unmanagedSelected.length > 0 && (
          <div className="space-y-3 rounded-md border border-amber-300 bg-amber-50 p-3 dark:border-amber-800 dark:bg-amber-950/60">
            <div className="flex items-start gap-2 text-xs text-amber-900 dark:text-amber-200">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <div>
                <span className="font-mono">
                  {unmanagedSelected.join(", ")}
                </span>{" "}
                {unmanagedSelected.length === 1 ? "is" : "are"} not yet
                HA-managed. Proxmox won't accept the rule until{" "}
                {unmanagedSelected.length === 1 ? "it is" : "they are"} added to
                HA management.
              </div>
            </div>

            <label className="flex cursor-pointer items-center gap-2 text-sm text-amber-900 dark:text-amber-100">
              <Checkbox
                checked={autoManage}
                onCheckedChange={(c) => {
                  setAutoManage(c === true);
                }}
              />
              <span>
                Add {unmanagedSelected.length === 1 ? "it" : "them"} to HA
                management with the settings below
              </span>
            </label>

            {autoManage && (
              <div className="space-y-3 rounded-md border bg-background p-3">
                <div className="grid grid-cols-2 gap-3">
                  <div className="space-y-1.5">
                    <Label className="text-xs">Requested state</Label>
                    <Select value={stateToSet} onValueChange={setResState}>
                      <SelectTrigger className="h-8">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {haStateOptions(canPower, undefined).map((s) => (
                          <SelectItem key={s} value={s}>
                            {s}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    {!canPower && (
                      <p className="text-xs text-muted-foreground">
                        {HA_STATE_NEEDS_EXECUTE}
                      </p>
                    )}
                  </div>
                  <div className="space-y-1.5">
                    <Label className="text-xs">Group</Label>
                    <Select value={resGroup} onValueChange={setResGroup}>
                      <SelectTrigger className="h-8">
                        <SelectValue placeholder="— None —" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="__none__">— None —</SelectItem>
                        {groups.map((g) => (
                          <SelectItem key={g.group} value={g.group}>
                            {g.group}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </div>

                <div className="grid grid-cols-2 gap-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="auto-max-restart" className="text-xs">
                      Max restart
                    </Label>
                    <Input
                      id="auto-max-restart"
                      type="number"
                      min="0"
                      max="10"
                      className="h-8"
                      value={resMaxRestart}
                      onChange={(e) => {
                        setResMaxRestart(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="auto-max-relocate" className="text-xs">
                      Max relocate
                    </Label>
                    <Input
                      id="auto-max-relocate"
                      type="number"
                      min="0"
                      max="10"
                      className="h-8"
                      value={resMaxRelocate}
                      onChange={(e) => {
                        setResMaxRelocate(e.target.value);
                      }}
                    />
                  </div>
                </div>

                {hasFailback && (
                  <div className="flex items-center justify-between gap-2">
                    <div>
                      <Label
                        htmlFor="auto-failback"
                        className="cursor-pointer text-sm"
                      >
                        Failback
                      </Label>
                      <p className="text-xs text-muted-foreground">
                        Move back to a higher-priority node when available.
                      </p>
                    </div>
                    <Switch
                      id="auto-failback"
                      checked={resFailback}
                      onCheckedChange={setResFailback}
                    />
                  </div>
                )}

                <p className="text-[11px] text-muted-foreground">
                  Applied to{" "}
                  {unmanagedSelected.length === 1
                    ? "this resource"
                    : `all ${String(unmanagedSelected.length)} resources`}{" "}
                  added here. Adjust individually later on the Resources tab.
                </p>
              </div>
            )}
          </div>
        )}
      </div>

      {type === "node-affinity" && (
        <>
          {nodeAffinityOffered && (
            <div className="space-y-2">
              <Label>{t("haRuleForm.affinity")}</Label>
              <Select
                value={nodeAffinity}
                onValueChange={(v) => {
                  switchNodeAffinity(v as Affinity);
                }}
              >
                <SelectTrigger aria-label={t("haRuleForm.affinity")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="positive">
                    {t("haRuleForm.preferNodes")}
                  </SelectItem>
                  <SelectItem value="negative">
                    {t("haRuleForm.avoidNodes")}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
          )}

          <div className="space-y-2">
            <Label>
              {nodeAffinity === "positive"
                ? "Nodes and priorities"
                : t("haRuleForm.nodesToAvoid")}
            </Label>
            {nodeAffinity === "positive" && (
              <p className="text-xs text-muted-foreground">
                Higher priority wins. Leave at 0 for equal weight.
              </p>
            )}
            <NodePriorityGrid
              nodes={props.allNodes}
              value={nodePriorities}
              onChange={setNodePriorities}
              withPriorities={nodeAffinity === "positive"}
            />
          </div>

          <div className="flex items-center justify-between rounded-md border p-3">
            <div>
              <Label htmlFor="strict" className="cursor-pointer">
                Strict
              </Label>
              <p className="text-xs text-muted-foreground">
                {nodeAffinity === "positive"
                  ? "VMs may run only on listed nodes (no failover beyond)."
                  : t("haRuleForm.strictAvoidHelp")}
              </p>
            </div>
            <Switch id="strict" checked={strict} onCheckedChange={setStrict} />
          </div>
        </>
      )}

      {type === "resource-affinity" && (
        <div className="space-y-2">
          <Label>Affinity</Label>
          <Select
            value={affinity}
            onValueChange={(v) => {
              setAffinity(v as "positive" | "negative");
            }}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="positive">Positive (keep together)</SelectItem>
              <SelectItem value="negative">Negative (keep apart)</SelectItem>
            </SelectContent>
          </Select>
        </div>
      )}

      <div className="space-y-2">
        <Label htmlFor="rule-comment">Comment</Label>
        <Textarea
          id="rule-comment"
          rows={2}
          value={comment}
          onChange={(e) => {
            setComment(e.target.value);
          }}
        />
      </div>

      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label htmlFor="enable" className="cursor-pointer">
            {t("haRuleForm.enable")}
          </Label>
          <p className="text-xs text-muted-foreground">
            {t("haRuleForm.enableHelp")}
          </p>
        </div>
        <Switch id="enable" checked={enabled} onCheckedChange={setEnabled} />
      </div>

      {submitError && (
        <div className="flex items-start gap-2 rounded-md border border-destructive bg-destructive/10 p-3 text-sm text-destructive">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <div>{submitError.title}</div>
            {submitError.hint && (
              <div className="mt-1 text-xs opacity-90">{submitError.hint}</div>
            )}
            {stale && reload !== undefined && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="mt-2"
                onClick={reload}
              >
                {t("haRuleForm.reload")}
              </Button>
            )}
          </div>
        </div>
      )}

      <Button type="submit" disabled={submitDisabled}>
        {isPending ? "Saving..." : props.mode === "create" ? "Create" : "Save"}
      </Button>
    </form>
  );
}

/**
 * The HA tab's rule editor: the rules list read again as it opens (staleTime
 * 0) and pinned (usePinnedRead), so its save sends that read's digest, never
 * the cached list's. Reload, after a save refused as stale, reads it again and
 * starts the form over.
 */
export function EditHARuleForm({
  ruleId,
  ...common
}: CommonProps & { ruleId: string }) {
  const { t } = useTranslation("ha");
  const query = useHARules(common.clusterId, { fresh: true });
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <p className="text-sm text-destructive">{t("haRuleForm.readFailed")}</p>
    ) : (
      <Skeleton className="h-48" />
    );
  }
  const rule = opened.find((r) => r.rule === ruleId);
  if (rule === undefined) {
    return (
      <p className="text-sm text-muted-foreground">{t("haRuleForm.gone")}</p>
    );
  }
  return (
    <HARuleForm
      key={generation}
      mode="edit"
      {...common}
      rule={rule}
      onReload={() => {
        void reload();
      }}
    />
  );
}
