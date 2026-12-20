import { useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { Badge } from "@/components/ui/badge";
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
import {
  IPSetEditDialog,
  IPSetEntryDialog,
  type EntryDialogState,
} from "@/features/clusters/components/FirewallSetDialogs";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  useCreateFirewallIPSet,
  useDeleteFirewallIPSet,
  useDeleteFirewallIPSetEntry,
  useFirewallIPSetEntries,
  useFirewallIPSets,
  type FirewallIPSet,
  type FirewallIPSetEntry,
} from "../api/firewall-extra-queries";
import type { FirewallSetScope } from "../lib/firewall-scope";
import {
  countLabel,
  ROW_DELETE_CLASS,
  ROW_EDIT_CLASS,
} from "./firewall-panel-parts";

/** A scope's IP sets, and the entries of the one selected: the cluster's, or one guest's. */
export function FirewallIPSetsPanel({ scope }: { scope: FirewallSetScope }) {
  // Adding takes manage:network, deleting delete:network, on the cluster's
  // firewall and on a guest's alike.
  const permissions = usePermissions();
  const canManage = permissions.canManage("network");
  const canRemove = permissions.canDelete("network");
  // No Actions column for a user who may take none of them.
  const anyRowAction = canManage || canRemove;
  const setsQuery = useFirewallIPSets(scope);
  const createSet = useCreateFirewallIPSet(scope);
  const deleteSet = useDeleteFirewallIPSet(scope);
  const [pendingDelete, setPendingDelete] = useState<FirewallIPSet | null>(
    null,
  );
  const [editing, setEditing] = useState<FirewallIPSet | null>(null);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [comment, setComment] = useState("");
  const [selectedSet, setSelectedSet] = useState("");
  // The set whose entries show, while the list still has it: a set renamed
  // or deleted elsewhere takes its entries card with it.
  const shownSet = (setsQuery.data ?? []).some((s) => s.name === selectedSet)
    ? selectedSet
    : "";

  const handleCreate = () => {
    const data: { name: string; comment?: string } = { name };
    if (comment) data.comment = comment;
    createSet.mutate(data, {
      onSuccess: () => {
        setOpen(false);
        setName("");
        setComment("");
      },
    });
  };

  return (
    <div className="space-y-4">
      <Panel
        flush
        title="IP sets"
        aside={
          setsQuery.data && setsQuery.data.length > 0
            ? `${String(setsQuery.data.length)} ${setsQuery.data.length === 1 ? "set" : "sets"}. Select one to see its entries.`
            : undefined
        }
        actions={
          canManage ? (
            <Dialog open={open} onOpenChange={setOpen}>
              <DialogTrigger asChild>
                <Button size="sm">
                  <Plus className="h-4 w-4" />
                  Add IP set
                </Button>
              </DialogTrigger>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>Add IP set</DialogTitle>
                </DialogHeader>
                <div className="space-y-4">
                  <div className="space-y-2">
                    <Label htmlFor="fw-ipset-name">Name</Label>
                    <Input
                      id="fw-ipset-name"
                      value={name}
                      onChange={(e) => {
                        setName(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label htmlFor="fw-ipset-comment">Comment</Label>
                    <Input
                      id="fw-ipset-comment"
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
                    disabled={!name || createSet.isPending}
                  >
                    {createSet.isPending ? "Creating..." : "Create"}
                  </Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          ) : undefined
        }
      >
        <>
          {setsQuery.isLoading ? (
            <div className="px-[18px] pb-1">
              <Skeleton className="h-20 w-full" />
            </div>
          ) : setsQuery.data && setsQuery.data.length > 0 ? (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Comment</TableHead>
                  {anyRowAction && (
                    <TableHead className="w-0">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  )}
                </TableRow>
              </TableHeader>
              <TableBody>
                {setsQuery.data.map((s) => (
                  <TableRow
                    key={s.name}
                    className="cursor-pointer"
                    data-state={shownSet === s.name ? "selected" : undefined}
                    onClick={() => {
                      setSelectedSet(shownSet === s.name ? "" : s.name);
                    }}
                  >
                    <TableCell className="font-medium">
                      {s.name}
                      {scope.vmid === undefined && (
                        <ClusterHistoryButton
                          history={clusterHistories.firewallIpset(
                            scope.clusterId,
                            s.name,
                          )}
                          title={s.name}
                        />
                      )}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {s.comment}
                    </TableCell>
                    {anyRowAction && (
                      <TableCell className="py-1 text-right">
                        {canManage && (
                          <Button
                            aria-label={`Edit IP set ${s.name}`}
                            variant="ghost"
                            size="icon"
                            className={ROW_EDIT_CLASS}
                            onClick={(e) => {
                              e.stopPropagation();
                              setEditing(s);
                            }}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                        )}
                        {canRemove && (
                          <Button
                            aria-label={`Delete IPSet ${s.name}`}
                            variant="ghost"
                            size="icon"
                            className={ROW_DELETE_CLASS}
                            onClick={(e) => {
                              e.stopPropagation();
                              setPendingDelete(s);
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
              No IP sets defined.
            </p>
          )}
        </>
      </Panel>
      {/* Proxmox's delete_ipset (pve-firewall src/PVE/API2/Firewall/IPSet.pm)
          dies "IPSet '<name>' is not empty" unless force is set, and
          proxmox.Client DeleteFirewallIPSet never sends it. It checks nothing
          else — not whether a rule still refers to the set. Rendered outside
          the table: a portal's clicks still bubble through the React tree,
          and the row's onClick would toggle the selected set. */}
      <ConfirmDeleteDialog
        target={pendingDelete}
        onClose={() => {
          setPendingDelete(null);
        }}
        onConfirm={(s) => {
          deleteSet.mutate(s.name, {
            // Its entries card goes with it, not on to read the deleted set.
            onSuccess: () => {
              setSelectedSet((cur) => (cur === s.name ? "" : cur));
            },
          });
        }}
        title={(s) => `Delete IP set ${s.name}?`}
        description={(s) =>
          `Proxmox deletes the IP set ${s.name} only if it has no entries left — remove its entries first. It does not check whether a rule still refers to the set. It cannot be undone: to get it back, create it again.`
        }
        confirmLabel="Delete IP set"
      />
      <IPSetEditDialog
        scope={scope}
        target={editing}
        onClose={() => {
          setEditing(null);
        }}
        onRenamed={(from, to) => {
          // The selection follows the set, whose entries go by its new name.
          // Proxmox lists it lower-cased (Firewall.pm parses [ipset <name>] with lc).
          if (selectedSet === from) setSelectedSet(to.toLowerCase());
        }}
      />
      {shownSet && (
        <IPSetEntriesCard
          scope={scope}
          setName={shownSet}
          canManage={canManage}
          canRemove={canRemove}
        />
      )}
    </div>
  );
}

function IPSetEntriesCard({
  scope,
  setName,
  canManage,
  canRemove,
}: {
  scope: FirewallSetScope;
  setName: string;
  canManage: boolean;
  canRemove: boolean;
}) {
  const anyRowAction = canManage || canRemove;
  const entriesQuery = useFirewallIPSetEntries(scope, setName);
  const deleteEntry = useDeleteFirewallIPSetEntry(scope, setName);
  const [pendingDelete, setPendingDelete] = useState<FirewallIPSetEntry | null>(
    null,
  );
  const [editor, setEditor] = useState<EntryDialogState | null>(null);

  return (
    <Panel
      flush
      title={<>Entries in &ldquo;{setName}&rdquo;</>}
      aside={countLabel(entriesQuery.data?.length, "entry", "entries")}
      actions={
        canManage ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setEditor({ mode: "add" });
            }}
          >
            <Plus className="h-4 w-4" />
            Add entry
          </Button>
        ) : undefined
      }
    >
      <>
        {entriesQuery.isLoading ? (
          <div className="px-[18px] pb-1">
            <Skeleton className="h-16 w-full" />
          </div>
        ) : entriesQuery.data && entriesQuery.data.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>CIDR</TableHead>
                <TableHead>Match</TableHead>
                <TableHead>Comment</TableHead>
                {anyRowAction && (
                  <TableHead className="w-0">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {entriesQuery.data.map((e) => (
                <TableRow key={e.cidr}>
                  {/* An entry naming an alias that is gone: Proxmox lists it
                      with errors and leaves it out of the set. */}
                  <TableCell
                    className={
                      e.errors?.["cidr"] !== undefined
                        ? "bg-destructive/10 font-mono text-[12.5px] text-destructive"
                        : "font-mono text-[12.5px]"
                    }
                    title={e.errors?.["cidr"]}
                  >
                    {e.cidr}
                  </TableCell>
                  <TableCell
                    className={
                      e.errors?.["nomatch"] !== undefined
                        ? "bg-destructive/10 text-destructive"
                        : undefined
                    }
                    title={e.errors?.["nomatch"]}
                  >
                    {e.nomatch ? (
                      <Badge variant="secondary">nomatch</Badge>
                    ) : null}
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {e.comment}
                  </TableCell>
                  {anyRowAction && (
                    <TableCell className="py-1 text-right">
                      {canManage && (
                        <Button
                          aria-label={`Edit entry ${e.cidr}`}
                          variant="ghost"
                          size="icon"
                          className={ROW_EDIT_CLASS}
                          onClick={() => {
                            setEditor({ mode: "edit", entry: e });
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                      )}
                      {canRemove && (
                        <Button
                          aria-label={`Delete entry ${e.cidr}`}
                          variant="ghost"
                          size="icon"
                          className={ROW_DELETE_CLASS}
                          onClick={() => {
                            setPendingDelete(e);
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
            No entries.
          </p>
        )}
        {/* Proxmox's remove_ip (pve-firewall src/PVE/API2/Firewall/IPSet.pm)
            rewrites the set without that cidr; pve-firewall reads the change
            on its 10 s update loop ($updatetime in
            src/PVE/Service/pve_firewall.pm). A nomatch entry is written as
            "!cidr" and loaded into the kernel ipset as "add ... cidr nomatch"
            (src/PVE/Firewall.pm, the $entry->{nomatch} branches of the ipset
            writer and ruleset generator): an exclusion. Removing one LIFTS
            that exclusion, so the dialog branches on it. */}
        <ConfirmDeleteDialog
          target={pendingDelete}
          onClose={() => {
            setPendingDelete(null);
          }}
          onConfirm={(e) => {
            deleteEntry.mutate({ cidr: e.cidr, digest: e.digest });
          }}
          title={(e) =>
            `Remove ${e.nomatch ? "!" : ""}${e.cidr} from IP set ${setName}?`
          }
          description={(e) =>
            e.nomatch
              ? `This nomatch entry excludes ${e.cidr} from ${setName}. Removing it lifts the exclusion: addresses in ${e.cidr} that another entry covers start matching the set and its rules.`
              : `Unless another entry of the set covers them, addresses in ${e.cidr} stop matching ${setName} and the rules that use it.`
          }
          confirmLabel="Remove entry"
        />
        <IPSetEntryDialog
          scope={scope}
          setName={setName}
          existing={entriesQuery.data ?? []}
          state={editor}
          onClose={() => {
            setEditor(null);
          }}
        />
      </>
    </Panel>
  );
}
