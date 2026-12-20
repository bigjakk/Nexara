import { useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { usePermissions } from "@/hooks/usePermissions";
import { AliasEditDialog } from "@/features/clusters/components/FirewallSetDialogs";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  useCreateFirewallAlias,
  useDeleteFirewallAlias,
  useFirewallAliases,
  type FirewallAlias,
} from "../api/firewall-extra-queries";
import type { FirewallSetScope } from "../lib/firewall-scope";
import {
  countLabel,
  ROW_DELETE_CLASS,
  ROW_EDIT_CLASS,
} from "./firewall-panel-parts";

/** A scope's firewall aliases: the cluster's, or one guest's. */
export function FirewallAliasesPanel({ scope }: { scope: FirewallSetScope }) {
  // Adding takes manage:network, deleting delete:network, on the cluster's
  // firewall and on a guest's alike.
  const permissions = usePermissions();
  const canManage = permissions.canManage("network");
  const canRemove = permissions.canDelete("network");
  // No Actions column for a user who may take none of them.
  const anyRowAction = canManage || canRemove;
  const owner =
    scope.vmid === undefined ? "the cluster firewall" : "this guest's firewall";
  const aliasesQuery = useFirewallAliases(scope);
  const createAlias = useCreateFirewallAlias(scope);
  const deleteAlias = useDeleteFirewallAlias(scope);
  const [pendingDelete, setPendingDelete] = useState<FirewallAlias | null>(
    null,
  );
  const [editing, setEditing] = useState<FirewallAlias | null>(null);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [cidr, setCidr] = useState("");
  const [comment, setComment] = useState("");

  const handleCreate = () => {
    const data: { name: string; cidr: string; comment?: string } = {
      name,
      cidr,
    };
    if (comment) data.comment = comment;
    createAlias.mutate(data, {
      onSuccess: () => {
        setOpen(false);
        setName("");
        setCidr("");
        setComment("");
      },
    });
  };

  return (
    <Panel
      flush
      title="Aliases"
      aside={countLabel(aliasesQuery.data?.length, "alias", "aliases")}
      actions={
        canManage ? (
          <Dialog open={open} onOpenChange={setOpen}>
            <DialogTrigger asChild>
              <Button size="sm">
                <Plus className="h-4 w-4" />
                Add alias
              </Button>
            </DialogTrigger>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Add alias</DialogTitle>
              </DialogHeader>
              <div className="space-y-4">
                <div className="space-y-2">
                  <Label htmlFor="fw-alias-name">Name</Label>
                  <Input
                    id="fw-alias-name"
                    value={name}
                    onChange={(e) => {
                      setName(e.target.value);
                    }}
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="fw-alias-cidr">CIDR</Label>
                  <Input
                    id="fw-alias-cidr"
                    value={cidr}
                    onChange={(e) => {
                      setCidr(e.target.value);
                    }}
                    placeholder="192.0.2.0/24"
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="fw-alias-comment">Comment</Label>
                  <Input
                    id="fw-alias-comment"
                    value={comment}
                    onChange={(e) => {
                      setComment(e.target.value);
                    }}
                  />
                </div>
              </div>
              <DialogFooter>
                <Button
                  onClick={handleCreate}
                  disabled={!name || !cidr || createAlias.isPending}
                >
                  {createAlias.isPending ? "Creating..." : "Create"}
                </Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        ) : undefined
      }
    >
      <>
        {aliasesQuery.isLoading ? (
          <div className="px-[18px] pb-1">
            <Skeleton className="h-20 w-full" />
          </div>
        ) : aliasesQuery.data && aliasesQuery.data.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>CIDR</TableHead>
                <TableHead>Comment</TableHead>
                {anyRowAction && (
                  <TableHead className="w-0">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {aliasesQuery.data.map((a) => (
                <TableRow key={a.name}>
                  <TableCell className="font-medium">
                    {a.name}
                    {scope.vmid === undefined && (
                      <ClusterHistoryButton
                        history={clusterHistories.firewallAlias(
                          scope.clusterId,
                          a.name,
                        )}
                        title={a.name}
                      />
                    )}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {a.cidr}
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {a.comment}
                  </TableCell>
                  {anyRowAction && (
                    <TableCell className="py-1 text-right">
                      {canManage && (
                        <Button
                          aria-label={`Edit alias ${a.name}`}
                          variant="ghost"
                          size="icon"
                          className={ROW_EDIT_CLASS}
                          onClick={() => {
                            setEditing(a);
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                      )}
                      {canRemove && (
                        <Button
                          aria-label={`Delete alias ${a.name}`}
                          variant="ghost"
                          size="icon"
                          className={ROW_DELETE_CLASS}
                          onClick={() => {
                            setPendingDelete(a);
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      )}
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        ) : (
          <p className="px-[18px] pb-1 text-sm text-muted-foreground">
            No aliases defined.
          </p>
        )}
        {/* Proxmox's remove_alias (pve-firewall
            src/PVE/API2/Firewall/Aliases.pm) deletes the alias from the
            firewall config without checking whether a rule or IP set
            still names it. */}
        <ConfirmDeleteDialog
          target={pendingDelete}
          onClose={() => {
            setPendingDelete(null);
          }}
          onConfirm={(a) => {
            deleteAlias.mutate({ name: a.name, digest: a.digest });
          }}
          title={(a) => `Delete alias ${a.name}?`}
          description={(a) =>
            `Proxmox removes the alias ${a.name} (${a.cidr}) from ${owner} at once, without checking whether a rule or IP set still refers to it. It cannot be undone: to get it back, create it again.`
          }
          confirmLabel="Delete alias"
        />
        <AliasEditDialog
          scope={scope}
          target={editing}
          onClose={() => {
            setEditing(null);
          }}
        />
      </>
    </Panel>
  );
}
