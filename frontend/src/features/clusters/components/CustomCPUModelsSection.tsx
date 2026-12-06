import { useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Panel } from "@/components/page/Panel";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useAuth } from "@/hooks/useAuth";
import {
  PVE_NODE_FEATURES,
  everyNodeAtLeast,
  isPVEVersionKnown,
  releaseMayHave,
} from "@/lib/pve-version";
import { useClusterNodes } from "../api/cluster-queries";
import {
  useCustomCPUModels,
  useDeleteCustomCPUModel,
} from "../api/cpu-model-queries";
import { type CustomCPUModel, bareModelName } from "../lib/cpu-model-form";
import {
  type CPUModelTarget,
  CustomCPUModelDialog,
} from "./CustomCPUModelDialog";

/**
 * The cluster's custom CPU models (Proxmox's Datacenter > Custom CPU Models,
 * Proxmox VE 9.1.15): list, add, edit and delete. A cluster known to be older
 * is told so and nothing is asked of it.
 */
export function CustomCPUModelsSection({
  clusterId,
  pveVersion,
}: {
  clusterId: string;
  pveVersion: string;
}) {
  const { canManage } = useAuth();
  const nodes = useClusterNodes(clusterId);
  const versions = (nodes.data ?? []).map((n) => n.pve_version);
  const offered =
    (!isPVEVersionKnown(pveVersion) ||
      releaseMayHave(pveVersion, PVE_NODE_FEATURES.CUSTOM_CPU_MODELS)) &&
    everyNodeAtLeast(versions, PVE_NODE_FEATURES.CUSTOM_CPU_MODELS);
  const query = useCustomCPUModels(clusterId, offered && !nodes.isPending);
  const remove = useDeleteCustomCPUModel(clusterId);
  const [editor, setEditor] = useState<CPUModelTarget | null>(null);
  const [pendingDelete, setPendingDelete] = useState<CustomCPUModel | null>(
    null,
  );
  const models = query.data ?? [];
  const manage = canManage("cluster");

  if (!offered) {
    return (
      <Panel title="Custom CPU models">
        <p className="px-[18px] pb-3 text-sm text-muted-foreground">
          Custom CPU models need Proxmox VE{" "}
          {PVE_NODE_FEATURES.CUSTOM_CPU_MODELS} or newer on every node of the
          cluster.
        </p>
      </Panel>
    );
  }

  return (
    <Panel
      flush
      title="Custom CPU models"
      aside="CPU types a VM can use as custom-<name>"
      actions={
        manage ? (
          <Button
            size="sm"
            onClick={() => {
              setEditor({ mode: "create" });
            }}
          >
            <Plus className="h-4 w-4" />
            Add model
          </Button>
        ) : undefined
      }
    >
      {models.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={query}
            subject="this cluster's custom CPU models"
            empty="No custom CPU models."
            identity={clusterId}
            skeletonClassName="h-20 w-full"
          />
        </div>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Base model</TableHead>
              <TableHead>Physical address bits</TableHead>
              <TableHead>Hide hypervisor</TableHead>
              <TableHead>Hyper-V vendor</TableHead>
              <TableHead>Flags</TableHead>
              {manage && (
                <TableHead className="w-0">
                  <span className="sr-only">Actions</span>
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {models.map((m) => {
              const name = bareModelName(m.cputype);
              return (
                <TableRow key={m.cputype}>
                  <TableCell className="font-medium">{name}</TableCell>
                  <TableCell>{m["reported-model"]}</TableCell>
                  <TableCell>{m["phys-bits"] ?? ""}</TableCell>
                  <TableCell>{m.hidden === true ? "Yes" : "No"}</TableCell>
                  <TableCell>{m["hv-vendor-id"] ?? ""}</TableCell>
                  <TableCell className="max-w-64 break-words font-mono text-[12.5px]">
                    {m.flags ?? ""}
                  </TableCell>
                  {manage && (
                    <TableCell className="whitespace-nowrap py-1 text-right">
                      <Button
                        aria-label={`Edit ${name}`}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-foreground"
                        onClick={() => {
                          setEditor({ mode: "edit", model: m });
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                      <Button
                        aria-label={`Delete ${name}`}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        onClick={() => {
                          setPendingDelete(m);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </TableCell>
                  )}
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
      {editor !== null && (
        <CustomCPUModelDialog
          key={
            editor.mode === "edit"
              ? `edit:${editor.model.cputype}:${editor.model.digest}`
              : "create"
          }
          clusterId={clusterId}
          target={editor}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={pendingDelete}
        onClose={() => {
          setPendingDelete(null);
        }}
        onConfirm={(m) => {
          remove.mutate(m.cputype);
        }}
        title={(m) => `Delete CPU model ${bareModelName(m.cputype)}?`}
        description={(m) =>
          `Proxmox deletes it as soon as you confirm and does not check which VMs use it: a VM whose CPU type is ${m.cputype} will not start until a model of that name exists again. To undo, add it again.`
        }
      />
    </Panel>
  );
}
