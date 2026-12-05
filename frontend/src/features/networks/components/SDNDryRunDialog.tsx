import { useState } from "react";
import { useTranslation } from "react-i18next";
import { FileDiff } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { Field, NativeSelect } from "@/components/page/Field";
import {
  useCluster,
  useClusterNodes,
} from "@/features/clusters/api/cluster-queries";
import { offersOnNode, PVE_NODE_FEATURES } from "@/lib/pve-version";
import { describeError } from "@/lib/api-error";
import { useSDNDryRun } from "../api/network-queries";
import { PendingNetworkDiff } from "./PendingNetworkChanges";

function Pane({ title, diff }: { title: string; diff: string | undefined }) {
  const { t } = useTranslation("networks");
  return (
    <div className="space-y-1">
      <div className="text-sm font-medium">{title}</div>
      {diff ? (
        <PendingNetworkDiff diff={diff} className="max-h-72" />
      ) : (
        <p className="text-sm text-muted-foreground">
          {t("sdnDryRun.noChanges")}
        </p>
      )}
    </div>
  );
}

function DryRunBody({ clusterId, node }: { clusterId: string; node: string }) {
  const { t } = useTranslation("networks");
  const run = useSDNDryRun(clusterId, node);
  if (node === "") return null;
  if (run.isPending) return <Skeleton className="h-24 w-full" />;
  if (run.isError) {
    return (
      <p role="alert" className="text-sm text-destructive">
        {describeError(run.error) || t("sdnDryRun.failed")}
      </p>
    );
  }
  return (
    <div className="space-y-3">
      <Pane title={t("sdnDryRun.frr")} diff={run.data["frr-diff"]} />
      <Pane
        title={t("sdnDryRun.interfaces")}
        diff={run.data["interfaces-diff"]}
      />
    </div>
  );
}

/**
 * Dry-run of Apply changes, as Proxmox's SDN Status view offers it: pick a
 * node and see what the pending configuration would change in its FRR and SDN
 * interfaces files. A node older than the dry-run (9.1.9) is listed but cannot
 * be picked. The credentials in the diffs are masked by the server.
 */
export function SDNDryRunDialog({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("networks");
  const [open, setOpen] = useState(false);
  const [node, setNode] = useState("");
  const { data: cluster } = useCluster(open ? clusterId : "");
  const nodes = useClusterNodes(open ? clusterId : "");
  const rows = [...(nodes.data ?? [])].sort((a, b) =>
    a.name.localeCompare(b.name),
  );
  const offered = (v: string) =>
    offersOnNode(cluster?.pve_version ?? "", v, PVE_NODE_FEATURES.SDN_DRY_RUN);
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setNode("");
          setOpen(true);
        }}
      >
        <FileDiff className="h-4 w-4" />
        {t("sdnDryRun.button")}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-3xl">
          <DialogHeader>
            <DialogTitle>{t("sdnDryRun.title")}</DialogTitle>
            <DialogDescription>{t("sdnDryRun.description")}</DialogDescription>
          </DialogHeader>
          <Field label={t("sdnDryRun.node")} htmlFor="sdn-dry-run-node">
            <NativeSelect
              id="sdn-dry-run-node"
              value={node}
              onChange={(e) => {
                setNode(e.target.value);
              }}
            >
              <option value="">{t("sdnDryRun.pickNode")}</option>
              {rows.map((n) => (
                <option
                  key={n.name}
                  value={n.name}
                  disabled={!offered(n.pve_version)}
                >
                  {offered(n.pve_version)
                    ? n.name
                    : `${n.name} (${t("sdnDryRun.olderNode")})`}
                </option>
              ))}
            </NativeSelect>
          </Field>
          <DryRunBody clusterId={clusterId} node={node} />
        </DialogContent>
      </Dialog>
    </>
  );
}
