import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Panel } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { formatBytesPerSecond } from "@/lib/format";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { PBSTrafficRuleDialog } from "./PBSTrafficRuleDialog";
import {
  useDeletePBSTrafficRule,
  usePBSTrafficRules,
} from "./pbs-traffic-queries";

/**
 * PBS's Traffic Control tab (config/TrafficControlView.js): the rules with
 * their limits and the rates in use, refreshed while the tab is on screen, with
 * Add, Edit and Remove.
 */
export function PBSTrafficControlTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-metrics");
  const can = usePBSServerCan(pbsId);
  const canWrite = can.server("manage", "pbs");
  const rules = usePBSTrafficRules(pbsId);
  const remove = useDeletePBSTrafficRule(pbsId);
  // The rule an edit opened for; null for none, "new" for an add.
  const [dialog, setDialog] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<string | null>(null);
  const digest = rules.data?.digest ?? "";

  if (rules.isError && isPBSRefusal(rules.error)) {
    return <PBSPrivilegeNotice error={rules.error} />;
  }
  const items = rules.data?.items ?? [];
  const cell = (value: string | undefined) =>
    value === undefined || value === "" ? "—" : value;
  return (
    <Panel
      title={t("traffic.title")}
      actions={
        canWrite ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setAdding(true);
            }}
          >
            <Plus className="h-4 w-4" />
            {t("traffic.add")}
          </Button>
        ) : undefined
      }
    >
      <p className="mb-3 text-sm text-muted-foreground">{t("traffic.hint")}</p>
      {rules.isLoading ? (
        <Skeleton className="h-16 w-full" />
      ) : rules.isError ? (
        <p className="text-sm text-destructive">{rules.error.message}</p>
      ) : items.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("traffic.none")}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("traffic.rule")}</TableHead>
              <TableHead>{t("traffic.rateIn")}</TableHead>
              <TableHead>{t("traffic.rateInUsed")}</TableHead>
              <TableHead>{t("traffic.rateOut")}</TableHead>
              <TableHead>{t("traffic.rateOutUsed")}</TableHead>
              <TableHead>{t("traffic.burstIn")}</TableHead>
              <TableHead>{t("traffic.burstOut")}</TableHead>
              <TableHead>{t("traffic.users")}</TableHead>
              <TableHead>{t("traffic.networks")}</TableHead>
              <TableHead>{t("traffic.timeframes")}</TableHead>
              <TableHead>{t("fields.comment")}</TableHead>
              <TableHead className="w-0">
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((rule) => (
              <TableRow key={rule.name}>
                <TableCell className="font-medium">{rule.name}</TableCell>
                <TableCell>{cell(rule["rate-in"])}</TableCell>
                <TableCell>
                  {formatBytesPerSecond(rule["cur-rate-in"] ?? 0)}
                </TableCell>
                <TableCell>{cell(rule["rate-out"])}</TableCell>
                <TableCell>
                  {formatBytesPerSecond(rule["cur-rate-out"] ?? 0)}
                </TableCell>
                <TableCell>{cell(rule["burst-in"])}</TableCell>
                <TableCell>{cell(rule["burst-out"])}</TableCell>
                <TableCell>{cell(rule.users?.join(", "))}</TableCell>
                <TableCell>{rule.network.join(", ")}</TableCell>
                <TableCell>{cell(rule.timeframe?.join("; "))}</TableCell>
                <TableCell>{cell(rule.comment)}</TableCell>
                <TableCell className="whitespace-nowrap py-1 text-right">
                  {canWrite && (
                    <>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          setDialog(rule.name);
                        }}
                      >
                        {t("common:edit")}
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        aria-label={t("traffic.removeAria", {
                          name: rule.name,
                        })}
                        onClick={() => {
                          setRemoving(rule.name);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {(adding || dialog !== null) && (
        <PBSTrafficRuleDialog
          pbsId={pbsId}
          name={dialog}
          onClose={() => {
            setAdding(false);
            setDialog(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(name) => {
          remove.mutate({ name, digest });
        }}
        title={(name) => t("traffic.removeTitle", { name })}
        description={() => t("traffic.removeDescription")}
        confirmLabel={t("common:remove")}
      />
    </Panel>
  );
}
