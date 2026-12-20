import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Copy, Pencil, Plus, Trash2 } from "lucide-react";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { usePermissions } from "@/hooks/usePermissions";
import { cn } from "@/lib/utils";
import {
  ruleSetOwner,
  useDeleteFirewallRule,
  useFirewallRules,
  useUpdateFirewallRule,
  type RuleSetRef,
} from "../api/firewall-rule-queries";
import {
  lockOutKeys,
  lockOutRisk,
  moveTarget,
  RULE_LEVELS,
  type LockOut,
  type RuleWrite,
} from "../lib/firewall-rules";
import type { FirewallRule } from "../types/network";
import { ConfirmFirewallRuleDeleteDialog } from "./ConfirmFirewallRuleDeleteDialog";
import { FirewallRuleDialog, type RuleDialogState } from "./FirewallRuleDialog";

interface FirewallRulesGridProps {
  target: RuleSetRef;
  title: ReactNode;
  /** The list as an empty or failed read names it ("this node's firewall rules"). */
  subject: string;
  /** More controls beside Add rule. */
  actions?: ReactNode;
}

/** Folded below md, as the columns a narrow screen can spare. */
const FOLD = "hidden md:table-cell";

/**
 * A rule set as Proxmox's grid shows it (FirewallRules.js PVE.FirewallRules):
 * Add, Insert security group, and per rule On, move up and down, Edit, Copy
 * and Delete. Every write carries the list's digest, so a list that changed
 * since it was read is refused rather than changed at the wrong position.
 */
export function FirewallRulesGrid({
  target,
  title,
  subject,
  actions,
}: FirewallRulesGridProps) {
  const { t } = useTranslation("networks");
  const level = RULE_LEVELS[target.ruleSet];
  const rulesQuery = useFirewallRules(target);
  const rules = rulesQuery.data;
  // A node's rules come ahead of the cluster's on the node, so the lock-out
  // check of a node's write reads the cluster's too; unread, it goes without.
  const clusterRules = useFirewallRules({
    ruleSet: "cluster",
    clusterId: target.ruleSet === "node" ? target.clusterId : "",
    id: "",
  }).data;
  const update = useUpdateFirewallRule(target);
  const remove = useDeleteFirewallRule(target);
  // Adding, editing, toggling and moving a rule take manage:network on the
  // cluster, and deleting one delete:network.
  const { canManage, canDelete } = usePermissions();
  const canEdit = canManage("network");
  const canRemove = canDelete("network");
  const [editor, setEditor] = useState<RuleDialogState | null>(null);
  const [pendingDelete, setPendingDelete] = useState<FirewallRule | null>(null);
  // A row's On or move that could lock the hosts out, waiting on its
  // confirmation, with where it leaves the rule that would do it.
  const [pendingWrite, setPendingWrite] = useState<{
    rule: FirewallRule;
    write: RuleWrite;
    risk: LockOut;
  } | null>(null);
  // Every write moves positions or re-reads them: until the list is in again
  // a position clicked may name another rule.
  const busy = update.isPending || remove.isPending;
  const last = (rules?.length ?? 0) - 1;
  const disabledCount = (rules ?? []).filter((r) => !r.enable).length;

  const send = (rule: FirewallRule, write: RuleWrite) => {
    update.mutate({
      pos: rule.pos,
      digest: rule.digest,
      rule:
        write.kind === "move"
          ? { moveto: write.moveto }
          : { enable: write.kind === "enable" && write.on ? 1 : 0 },
    });
  };
  /** On or a move, asked first when it could lock the hosts out. */
  const write = (rule: FirewallRule, w: RuleWrite) => {
    const risk = lockOutRisk(target.ruleSet, rules ?? [], w, clusterRules);
    if (risk !== null) {
      setPendingWrite({ rule, write: w, risk });
      return;
    }
    send(rule, w);
  };
  const deleteRisk =
    pendingDelete === null
      ? null
      : lockOutRisk(
          target.ruleSet,
          rules ?? [],
          { kind: "delete", pos: pendingDelete.pos },
          clusterRules,
        );

  /** A cell, red with Proxmox's message when the rule's field did not parse. */
  const cell = (
    rule: FirewallRule,
    fields: string[],
    value: ReactNode,
    className?: string,
  ) => {
    const message = fields
      .map((f) => rule.errors?.[f])
      .find((m) => m !== undefined);
    return (
      <TableCell
        className={cn(
          className,
          message !== undefined && "bg-destructive/10 text-destructive",
        )}
        title={message}
      >
        {value}
      </TableCell>
    );
  };
  const none = <span className="text-muted-foreground">—</span>;

  return (
    <>
      <Panel
        flush
        title={title}
        aside={
          !rules || rules.length === 0
            ? undefined
            : disabledCount > 0
              ? t("firewallRulesGrid.rulesDisabled", {
                  count: rules.length,
                  disabled: String(disabledCount),
                })
              : t("firewallRulesGrid.rulesCount", { count: rules.length })
        }
        actions={
          canEdit || actions !== undefined ? (
            <>
              {canEdit && (
                <Button
                  size="sm"
                  onClick={() => {
                    setEditor({ mode: "create" });
                  }}
                >
                  <Plus className="h-4 w-4" />
                  {t("firewallRuleDialog.addRule")}
                </Button>
              )}
              {canEdit && level.groups && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setEditor({ mode: "create", group: true });
                  }}
                >
                  {t("firewallRuleDialog.insertGroup")}
                </Button>
              )}
              {actions}
            </>
          ) : undefined
        }
      >
        {!rules || rules.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={rulesQuery}
              subject={subject}
              empty={t("firewallRulesGrid.empty")}
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">#</TableHead>
                <TableHead className="w-10">
                  {t("firewallRulesGrid.on")}
                </TableHead>
                <TableHead>{t("firewallRulesGrid.type")}</TableHead>
                <TableHead>{t("firewallRulesGrid.action")}</TableHead>
                <TableHead>{t("firewallRulesGrid.macro")}</TableHead>
                {level.iface && (
                  <TableHead className={FOLD}>
                    {t("firewallRulesGrid.interface")}
                  </TableHead>
                )}
                <TableHead>{t("firewallRulesGrid.protocol")}</TableHead>
                <TableHead>{t("firewallRulesGrid.source")}</TableHead>
                <TableHead className={FOLD}>
                  {t("firewallRulesGrid.sport")}
                </TableHead>
                <TableHead>{t("firewallRulesGrid.destination")}</TableHead>
                <TableHead>{t("firewallRulesGrid.dport")}</TableHead>
                <TableHead className={FOLD}>
                  {t("firewallRulesGrid.log")}
                </TableHead>
                <TableHead>{t("firewallRulesGrid.comment")}</TableHead>
                <TableHead className="w-0">
                  <span className="sr-only">
                    {t("firewallRulesGrid.actions")}
                  </span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rules.map((rule) => {
                const group = rule.type === "group";
                const proto = rule.proto
                  ? `${rule.proto}${rule["icmp-type"] ? ` ${rule["icmp-type"]}` : ""}`
                  : undefined;
                const skipped =
                  rule.errors !== undefined &&
                  Object.keys(rule.errors).length > 0;
                return (
                  <TableRow
                    key={rule.pos}
                    className={
                      rule.enable ? undefined : "text-muted-foreground"
                    }
                  >
                    <TableCell className="tabular-nums text-muted-foreground">
                      {rule.pos}
                    </TableCell>
                    <TableCell>
                      <Checkbox
                        aria-label={t("firewallRulesGrid.ruleOn", {
                          pos: String(rule.pos),
                        })}
                        checked={rule.enable > 0}
                        disabled={!canEdit || busy}
                        onCheckedChange={(v) => {
                          write(rule, {
                            kind: "enable",
                            pos: rule.pos,
                            on: v === true,
                          });
                        }}
                      />
                    </TableCell>
                    {cell(rule, ["type"], rule.type)}
                    {cell(
                      rule,
                      ["action"],
                      rule.action,
                      "font-mono text-[12.5px] font-semibold",
                    )}
                    {cell(rule, ["macro"], rule.macro || none)}
                    {level.iface &&
                      cell(rule, ["iface"], rule.iface || none, FOLD)}
                    {cell(
                      rule,
                      ["proto", "icmp-type"],
                      proto ??
                        (group || rule.macro
                          ? none
                          : t("firewallRulesGrid.any")),
                    )}
                    {cell(
                      rule,
                      ["source"],
                      rule.source ||
                        (group ? none : t("firewallRulesGrid.any")),
                      "font-mono text-[12.5px]",
                    )}
                    {cell(
                      rule,
                      ["sport"],
                      rule.sport || none,
                      cn("font-mono text-[12.5px]", FOLD),
                    )}
                    {cell(
                      rule,
                      ["dest"],
                      rule.dest || (group ? none : t("firewallRulesGrid.any")),
                      "font-mono text-[12.5px]",
                    )}
                    {cell(
                      rule,
                      ["dport"],
                      rule.dport || none,
                      "font-mono text-[12.5px]",
                    )}
                    {cell(rule, ["log"], rule.log || none, FOLD)}
                    <TableCell className="min-w-[10rem] whitespace-normal text-muted-foreground">
                      {skipped && (
                        <span className="block text-xs text-destructive">
                          {t("firewallRulesGrid.skipped")}
                        </span>
                      )}
                      {rule.comment || (skipped ? undefined : none)}
                    </TableCell>
                    <TableCell className="py-1 text-right">
                      <div className="flex justify-end">
                        {canEdit && (
                          <>
                            <Button
                              aria-label={t("firewallRulesGrid.moveUp", {
                                pos: String(rule.pos),
                              })}
                              variant="ghost"
                              size="icon"
                              className="h-8 w-8 text-muted-foreground"
                              disabled={busy || rule.pos === 0}
                              onClick={() => {
                                write(rule, {
                                  kind: "move",
                                  pos: rule.pos,
                                  moveto: moveTarget(rule.pos, "up"),
                                });
                              }}
                            >
                              <ArrowUp className="h-4 w-4" />
                            </Button>
                            <Button
                              aria-label={t("firewallRulesGrid.moveDown", {
                                pos: String(rule.pos),
                              })}
                              variant="ghost"
                              size="icon"
                              className="h-8 w-8 text-muted-foreground"
                              disabled={busy || rule.pos === last}
                              onClick={() => {
                                write(rule, {
                                  kind: "move",
                                  pos: rule.pos,
                                  moveto: moveTarget(rule.pos, "down"),
                                });
                              }}
                            >
                              <ArrowDown className="h-4 w-4" />
                            </Button>
                            <Button
                              aria-label={t("firewallRulesGrid.edit", {
                                pos: String(rule.pos),
                              })}
                              variant="ghost"
                              size="icon"
                              className="h-8 w-8 text-muted-foreground"
                              disabled={busy}
                              onClick={() => {
                                setEditor({ mode: "edit", rule });
                              }}
                            >
                              <Pencil className="h-4 w-4" />
                            </Button>
                            {!group && (
                              <Button
                                aria-label={t("firewallRulesGrid.copy", {
                                  pos: String(rule.pos),
                                })}
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground"
                                onClick={() => {
                                  setEditor({ mode: "copy", rule });
                                }}
                              >
                                <Copy className="h-4 w-4" />
                              </Button>
                            )}
                          </>
                        )}
                        {canRemove && (
                          <Button
                            aria-label={t("firewallRulesGrid.delete", {
                              pos: String(rule.pos),
                            })}
                            variant="ghost"
                            size="icon"
                            className="h-8 w-8 text-muted-foreground hover:text-destructive"
                            disabled={busy}
                            onClick={() => {
                              setPendingDelete(rule);
                            }}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Panel>

      <FirewallRuleDialog
        target={target}
        state={editor}
        rules={rules ?? []}
        clusterRules={clusterRules}
        onClose={() => {
          setEditor(null);
        }}
      />

      <ConfirmFirewallRuleDeleteDialog
        target={pendingDelete}
        onClose={() => {
          setPendingDelete(null);
        }}
        onConfirm={(rule) => {
          remove.mutate({ pos: rule.pos, digest: rule.digest });
        }}
        owner={ruleSetOwner(target)}
        current={rules}
        warning={
          deleteRisk === null
            ? undefined
            : t(lockOutKeys(target.ruleSet, deleteRisk).description, {
                pos: String(deleteRisk.pos),
              })
        }
      />

      <ConfirmDeleteDialog
        target={pendingWrite}
        onClose={() => {
          setPendingWrite(null);
        }}
        onConfirm={(p) => {
          send(p.rule, p.write);
        }}
        title={(p) =>
          t(lockOutKeys(target.ruleSet, p.risk).title, { node: target.id })
        }
        description={(p) =>
          t(lockOutKeys(target.ruleSet, p.risk).description, {
            pos: String(p.risk.pos),
          })
        }
        confirmLabel={(p) =>
          p.write.kind === "move"
            ? t("firewallRulesGrid.blockMoveConfirm")
            : p.write.kind === "enable" && p.write.on
              ? t("firewallRulesGrid.blockConfirm")
              : t("firewallRulesGrid.blockOffConfirm")
        }
      />
    </>
  );
}
