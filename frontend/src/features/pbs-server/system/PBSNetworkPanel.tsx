import { useState } from "react";
import { Check, RotateCcw, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { PendingNetworkDiff } from "@/features/networks/components/PendingNetworkChanges";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import {
  useApplyPBSNetwork,
  useDeletePBSInterface,
  usePBSInterfaces,
  useRevertPBSNetwork,
  type PBSInterface,
} from "./api/system-queries";

/**
 * The server's network interfaces, as PBS's Network Interfaces grid has them.
 * Every change is staged on the server and takes effect only when Apply
 * configuration runs; Revert drops what is staged.
 */
export function PBSNetworkPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-system");
  const can = usePBSServerCan(pbsId);
  const query = usePBSInterfaces(pbsId);
  const apply = useApplyPBSNetwork(pbsId);
  const revert = useRevertPBSNetwork(pbsId);
  const remove = useDeletePBSInterface(pbsId);
  const [confirm, setConfirm] = useState<"apply" | "revert" | null>(null);
  const [removing, setRemoving] = useState<PBSInterface | null>(null);
  const [upid, setUpid] = useState<string | null>(null);
  const canManage = can.server("manage", "pbs");

  if (query.data === undefined && isPBSRefusal(query.error)) {
    return <PBSPrivilegeNotice error={query.error} />;
  }
  const data = query.data;
  const pending = data !== undefined && data.changes !== "";

  return (
    <>
      <Panel
        title={t("network.title")}
        aside={t("network.hint")}
        actions={
          canManage && data !== undefined ? (
            <>
              <Button
                variant="outline"
                size="sm"
                disabled={!pending || revert.isPending}
                onClick={() => {
                  setConfirm("revert");
                }}
              >
                <RotateCcw className="mr-2 h-4 w-4" />
                {t("network.revert")}
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={!pending || apply.isPending}
                onClick={() => {
                  setConfirm("apply");
                }}
              >
                <Check className="mr-2 h-4 w-4" />
                {t("network.apply")}
              </Button>
            </>
          ) : undefined
        }
      >
        {data === undefined ? (
          <QueryStateNotice
            query={query}
            subject={t("network.subject")}
            empty={null}
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("network.name")}</TableHead>
                <TableHead>{t("network.type")}</TableHead>
                <TableHead>{t("network.active")}</TableHead>
                <TableHead>{t("network.autostart")}</TableHead>
                <TableHead>{t("network.ports")}</TableHead>
                <TableHead>{t("network.address")}</TableHead>
                <TableHead>{t("network.gateway")}</TableHead>
                <TableHead>{t("network.comment")}</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.interfaces.map((iface) => (
                <TableRow key={iface.name}>
                  <TableCell className="font-medium">{iface.name}</TableCell>
                  <TableCell>{iface.type}</TableCell>
                  <TableCell>
                    <Badge variant={iface.active ? "default" : "secondary"}>
                      {iface.active ? t("network.yes") : t("network.no")}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    {iface.autostart ? t("network.yes") : t("network.no")}
                  </TableCell>
                  <TableCell>
                    {(iface.bridge_ports ?? iface.slaves ?? []).join(" ")}
                  </TableCell>
                  <TableCell>
                    {[iface.cidr, iface.cidr6].filter(Boolean).join(", ")}
                  </TableCell>
                  <TableCell>
                    {[iface.gateway, iface.gateway6].filter(Boolean).join(", ")}
                  </TableCell>
                  <TableCell>{iface.comments ?? ""}</TableCell>
                  <TableCell>
                    {can.server("delete", "pbs") && iface.type !== "eth" && (
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7"
                        aria-label={t("network.remove", { name: iface.name })}
                        onClick={() => {
                          setRemoving(iface);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>
      {pending && (
        <Panel title={t("network.pending")} aside={t("network.pendingHint")}>
          <PendingNetworkDiff diff={data.changes} className="max-h-80" />
        </Panel>
      )}
      <ConfirmDeleteDialog
        target={confirm}
        onClose={() => {
          setConfirm(null);
        }}
        onConfirm={(what) => {
          if (what === "apply") {
            apply.mutate(undefined, {
              onSuccess: (res) => {
                setUpid(res.upid);
              },
            });
          } else {
            revert.mutate();
          }
        }}
        title={(what) =>
          what === "apply" ? t("network.applyTitle") : t("network.revertTitle")
        }
        description={(what) => (
          <>
            <span className="block">
              {what === "apply"
                ? t("network.applyBody")
                : t("network.revertBody")}
            </span>
            {what === "apply" && data !== undefined && (
              <PendingNetworkDiff diff={data.changes} className="mt-2" />
            )}
          </>
        )}
        confirmLabel={(what) =>
          what === "apply" ? t("network.apply") : t("network.revert")
        }
      />
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(iface) => {
          remove.mutate({ name: iface.name, digest: data?.digest ?? "" });
        }}
        title={(iface) => t("network.removeTitle", { name: iface.name })}
        description={() => t("network.removeBody")}
        confirmLabel={t("network.removeConfirm")}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={upid}
        title={t("network.applyTask")}
        canStop={false}
        onClose={() => {
          setUpid(null);
        }}
      />
    </>
  );
}
