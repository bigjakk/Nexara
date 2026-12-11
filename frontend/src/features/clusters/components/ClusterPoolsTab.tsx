import { describeError } from "@/lib/api-error";
import { Fragment, useRef, useState, useMemo } from "react";
import { Panel } from "@/components/page/Panel";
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
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Check,
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  Database,
  Monitor,
  Pencil,
  Plus,
  Trash2,
  X,
} from "lucide-react";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
import { cn } from "@/lib/utils";
import { isPVEAtLeast, PVE_FEATURES } from "@/lib/pve-version";
import { unaddressableHint } from "@/lib/api-path";
import { useAuth } from "@/hooks/useAuth";
import { ObjectPermissionsButton } from "@/features/access/components/ObjectPermissions";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  useResourcePools,
  useResourcePool,
  useCreatePool,
  useUpdatePool,
  useDeletePool,
} from "@/features/pools/api/pool-queries";
import type { PoolMember } from "@/features/pools/api/pool-queries";
import {
  useCluster,
  useClusterVMs,
  useClusterStorage,
} from "@/features/clusters/api/cluster-queries";
import { formatBytes } from "@/lib/format";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";

interface ClusterPoolsTabProps {
  clusterId: string;
}

/**
 * Why Nexara cannot manage this pool, or null when it can. A pool id travels
 * as a parameter, so a nested one ("infra/prod") is fine; only a "." or ".."
 * segment is refused, by the server, as it could name a parent.
 */
function poolHint(poolid: string): string | null {
  for (const segment of poolid.split("/")) {
    const hint = unaddressableHint(segment);
    if (hint !== null) {
      return hint;
    }
  }
  return null;
}

export function ClusterPoolsTab({ clusterId }: ClusterPoolsTabProps) {
  const { canManage, canView } = useAuth();
  const poolsQuery = useResourcePools(clusterId);
  const createPool = useCreatePool(clusterId);
  const deletePool = useDeletePool(clusterId);

  const [createOpen, setCreateOpen] = useState(false);
  const [poolId, setPoolId] = useState("");
  const [comment, setComment] = useState("");
  const [expanded, setExpanded] = useState<string | null>(null);
  const [editPoolId, setEditPoolId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);

  const handleCreate = (e: React.SyntheticEvent) => {
    e.preventDefault();
    const data: { poolid: string; comment?: string } = { poolid: poolId };
    if (comment) data.comment = comment;
    createPool.mutate(data, {
      onSuccess: () => {
        setCreateOpen(false);
        setPoolId("");
        setComment("");
      },
    });
  };

  const pools = poolsQuery.data ?? [];
  const showActions = canManage("pool") || canView("access");

  return (
    <>
      <Panel
        flush
        title="Resource pools"
        aside={
          pools.length > 0
            ? `${String(pools.length)}, each opens to its members`
            : undefined
        }
        actions={
          <>
            <ClusterHistoryButton
              history={clusterHistories.pools(clusterId)}
              title="resource pools"
            />
            {canManage("pool") && (
              <Dialog open={createOpen} onOpenChange={setCreateOpen}>
                <DialogTrigger asChild>
                  <Button size="sm">
                    <Plus className="mr-2 h-4 w-4" />
                    Create pool
                  </Button>
                </DialogTrigger>
                <DialogContent className="max-w-sm">
                  <DialogHeader>
                    <DialogTitle>Create resource pool</DialogTitle>
                  </DialogHeader>
                  <form onSubmit={handleCreate} className="space-y-4">
                    <div>
                      <Label>Pool ID</Label>
                      <Input
                        value={poolId}
                        onChange={(e) => {
                          setPoolId(e.target.value);
                        }}
                        required
                      />
                    </div>
                    <div>
                      <Label>Comment</Label>
                      <Input
                        value={comment}
                        onChange={(e) => {
                          setComment(e.target.value);
                        }}
                      />
                    </div>
                    <Button type="submit" disabled={createPool.isPending}>
                      {createPool.isPending ? "Creating..." : "Create"}
                    </Button>
                  </form>
                </DialogContent>
              </Dialog>
            )}
          </>
        }
      >
        {poolsQuery.isLoading ? (
          <div className="px-[18px]">
            <Skeleton className="h-20 w-full" />
          </div>
        ) : pools.length === 0 ? (
          <p className="px-[18px] text-sm text-muted-foreground">
            No resource pools configured.
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-8"></TableHead>
                <TableHead>Pool ID</TableHead>
                <TableHead>Comment</TableHead>
                {showActions && (
                  <TableHead className="text-right">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {pools.map((pool) => (
                <Fragment key={pool.poolid}>
                  <TableRow
                    className="cursor-pointer"
                    onClick={() => {
                      setExpanded(
                        expanded === pool.poolid ? null : pool.poolid,
                      );
                    }}
                  >
                    <TableCell className="text-muted-foreground">
                      {expanded === pool.poolid ? (
                        <ChevronDown className="h-4 w-4" />
                      ) : (
                        <ChevronRight className="h-4 w-4" />
                      )}
                    </TableCell>
                    <TableCell className="font-medium">
                      {pool.poolid}
                      {/* The History route is path-bound, so a nested pool has none. */}
                      {poolHint(pool.poolid) === null &&
                        !pool.poolid.includes("/") && (
                          <ClusterHistoryButton
                            history={clusterHistories.pool(
                              clusterId,
                              pool.poolid,
                            )}
                            title={pool.poolid}
                          />
                        )}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {pool.comment || "—"}
                    </TableCell>
                    {showActions && (
                      <TableCell className="text-right">
                        {/* A pool Nexara cannot address (poolHint) keeps its
                            row, and shows why in place of its actions — the
                            requests would be refused anyway, by apiPath or by
                            the route. Visible text rather than a tooltip on
                            a disabled button: a disabled Button takes no
                            pointer events and no focus, so its title never
                            shows. The "Immutable" label on built-in roles is
                            the same pattern. */}
                        {poolHint(pool.poolid) !== null ? (
                          <span className="text-xs text-muted-foreground">
                            {poolHint(pool.poolid)}
                          </span>
                        ) : (
                          <>
                            {/* Offered with view:access, apart from managing pools. */}
                            <ObjectPermissionsButton
                              clusterId={clusterId}
                              path={`/pool/${pool.poolid}`}
                            />
                            {canManage("pool") && (
                              <>
                                <Button
                                  aria-label={`Edit ${pool.poolid}`}
                                  variant="ghost"
                                  size="sm"
                                  className="text-muted-foreground hover:text-foreground"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setEditPoolId(pool.poolid);
                                  }}
                                >
                                  <Pencil className="h-4 w-4" />
                                </Button>
                                <Button
                                  aria-label={`Delete ${pool.poolid}`}
                                  variant="ghost"
                                  size="sm"
                                  className="text-muted-foreground hover:text-destructive"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setDeleteTarget(pool.poolid);
                                  }}
                                >
                                  <Trash2 className="h-4 w-4" />
                                </Button>
                              </>
                            )}
                          </>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                  {expanded === pool.poolid && (
                    // The members sit in a recessed band under their pool.
                    <TableRow className="bg-foreground/[0.03] hover:bg-foreground/[0.03]">
                      <TableCell colSpan={showActions ? 4 : 3} className="py-3">
                        <PoolMembers
                          clusterId={clusterId}
                          poolId={pool.poolid}
                          canManage={canManage("pool")}
                        />
                      </TableCell>
                    </TableRow>
                  )}
                </Fragment>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete pool {deleteTarget}?</AlertDialogTitle>
            {/* What Proxmox does, from delete_pool in pve-manager
                PVE/API2/Pool.pm: it refuses while the pool contains a guest,
                a storage or a nested pool (a destroyed guest or storage does
                not count), and on success it also deletes the ACL entries on
                /pool/<poolid> (PVE::AccessControl::delete_pool_acl). */}
            <AlertDialogDescription>
              Proxmox refuses to delete a pool that still has members — guests,
              storage or nested pools — so remove those first. Deleting the pool
              also removes the permissions granted on it. This cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              disabled={deletePool.isPending}
              onClick={(e: React.MouseEvent) => {
                e.preventDefault();
                if (deleteTarget === null) return;
                deletePool.mutate(deleteTarget, {
                  onSettled: () => {
                    setDeleteTarget(null);
                  },
                });
              }}
            >
              {deletePool.isPending ? "Deleting..." : "Delete pool"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Edit Comment Dialog */}
      {editPoolId != null && (
        <EditCommentDialog
          clusterId={clusterId}
          poolId={editPoolId}
          onClose={() => {
            setEditPoolId(null);
          }}
        />
      )}
    </>
  );
}

// --- Edit Comment Dialog (pencil button) ---

function EditCommentDialog({
  clusterId,
  poolId,
  onClose,
}: {
  clusterId: string;
  poolId: string;
  onClose: () => void;
}) {
  const poolQuery = useResourcePool(clusterId, poolId);
  const updatePool = useUpdatePool(clusterId);
  const [editComment, setEditComment] = useState<string | null>(null);

  const currentComment = editComment ?? poolQuery.data?.comment ?? "";

  const handleSave = (e: React.SyntheticEvent) => {
    e.preventDefault();
    // The comment goes only when it was edited, so a save never rewrites it
    // with a value this form did not show.
    updatePool.mutate(
      {
        poolid: poolId,
        ...(editComment === null ? {} : { comment: editComment }),
      },
      { onSuccess: onClose },
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(v) => {
        if (!v) onClose();
      }}
    >
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Edit pool: {poolId}</DialogTitle>
        </DialogHeader>
        {poolQuery.isError ? (
          <div className="space-y-3">
            <p className="text-sm text-destructive">
              Could not read the pool: {describeError(poolQuery.error)}
            </p>
            <div className="flex gap-2">
              <Button
                type="button"
                onClick={() => {
                  void poolQuery.refetch();
                }}
              >
                Retry
              </Button>
              <Button type="button" variant="outline" onClick={onClose}>
                Cancel
              </Button>
            </div>
          </div>
        ) : !poolQuery.isSuccess ? (
          <Skeleton className="h-20 w-full" />
        ) : (
          <form onSubmit={handleSave} className="space-y-4">
            <div className="space-y-2">
              <Label>Comment</Label>
              <Input
                value={currentComment}
                onChange={(e) => {
                  setEditComment(e.target.value);
                }}
                placeholder="Pool description"
              />
            </div>
            <div className="flex gap-2">
              <Button type="submit" disabled={updatePool.isPending}>
                {updatePool.isPending ? "Saving..." : "Save"}
              </Button>
              <Button type="button" variant="outline" onClick={onClose}>
                Cancel
              </Button>
            </div>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

// --- Add VM Dialog ---

function AddVMDialog({
  clusterId,
  poolId,
  memberVMIDs,
}: {
  clusterId: string;
  poolId: string;
  memberVMIDs: Set<number>;
}) {
  const vmsQuery = useClusterVMs(clusterId);
  const updatePool = useUpdatePool(clusterId);
  const [open, setOpen] = useState(false);
  // The server sends allow-move only to a cluster known to be on 8.1 or later.
  const release = useCluster(open ? clusterId : "").data?.pve_version ?? "";
  const [selected, setSelected] = useState<number[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);

  const availableVMs = useMemo(
    () => (vmsQuery.data ?? []).filter((vm) => !memberVMIDs.has(vm.vmid)),
    [vmsQuery.data, memberVMIDs],
  );

  const toggleVM = (vmid: number) => {
    setSelected((prev) =>
      prev.includes(vmid) ? prev.filter((id) => id !== vmid) : [...prev, vmid],
    );
  };

  const handleAdd = () => {
    if (selected.length === 0) return;
    // allow-move, as Proxmox's Add Virtual Machine always sends it: a guest
    // in another pool leaves it (the server sends it from Proxmox VE 8.1).
    updatePool.mutate(
      { poolid: poolId, vms: selected.join(","), "allow-move": true },
      {
        onSuccess: () => {
          setOpen(false);
          setSelected([]);
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (!v) {
          setSelected([]);
          setPickerOpen(false);
        }
      }}
    >
      <DialogTrigger asChild>
        <Button size="sm" variant="outline">
          <Monitor className="mr-2 h-4 w-4" />
          Add VM
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Add VMs to {poolId}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <Popover open={pickerOpen} onOpenChange={setPickerOpen}>
            <PopoverTrigger asChild>
              <Button
                variant="outline"
                role="combobox"
                className="w-full justify-between font-normal"
              >
                {selected.length > 0
                  ? `${String(selected.length)} VM${selected.length > 1 ? "s" : ""} selected`
                  : "Select VMs..."}
                <ChevronsUpDown className="ml-2 h-4 w-4 shrink-0 opacity-50" />
              </Button>
            </PopoverTrigger>
            <PopoverContent
              className="w-(--radix-popover-trigger-width) p-0"
              align="start"
            >
              <Command>
                <CommandInput placeholder="Search VMs..." />
                <CommandList>
                  <CommandEmpty>No VMs available</CommandEmpty>
                  <CommandGroup>
                    {availableVMs.map((vm) => (
                      <CommandItem
                        key={vm.vmid}
                        value={`${String(vm.vmid)} ${vm.name}`}
                        onSelect={() => {
                          toggleVM(vm.vmid);
                        }}
                      >
                        <Check
                          className={cn(
                            "mr-2 h-4 w-4",
                            selected.includes(vm.vmid)
                              ? "opacity-100"
                              : "opacity-0",
                          )}
                        />
                        <span className="mr-2 font-mono text-xs text-muted-foreground">
                          {vm.vmid}
                        </span>
                        <span>{vm.name}</span>
                        <span className="ml-auto flex items-center gap-2">
                          {vm.pool && (
                            <span className="text-xs text-muted-foreground">
                              Current pool: {vm.pool}
                            </span>
                          )}
                          <Badge variant="outline">{vm.type}</Badge>
                        </span>
                      </CommandItem>
                    ))}
                  </CommandGroup>
                </CommandList>
              </Command>
            </PopoverContent>
          </Popover>

          {selected.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {selected.map((vmid) => {
                const vm = availableVMs.find((v) => v.vmid === vmid);
                return (
                  <Badge key={vmid} variant="secondary" className="gap-1">
                    {vm ? `${vm.name} (${String(vmid)})` : String(vmid)}
                    <button
                      aria-label={`Remove ${vm ? `${vm.name} (${String(vmid)})` : String(vmid)}`}
                      type="button"
                      onClick={() => {
                        toggleVM(vmid);
                      }}
                      className="ml-1 hover:text-destructive"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </Badge>
                );
              })}
            </div>
          )}

          {isPVEAtLeast(release, PVE_FEATURES.POOL_MOVE) && (
            <p className="text-xs text-muted-foreground">
              Selected guests who are already part of a pool will be removed
              from it first.
            </p>
          )}

          <div className="flex gap-2">
            <Button
              onClick={handleAdd}
              disabled={selected.length === 0 || updatePool.isPending}
            >
              {updatePool.isPending
                ? "Adding..."
                : `Add ${selected.length > 0 ? String(selected.length) : ""} VM${selected.length !== 1 ? "s" : ""}`}
            </Button>
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false);
              }}
            >
              Cancel
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

// --- Add Storage Dialog ---

function AddStorageDialog({
  clusterId,
  poolId,
  memberStorageNames,
}: {
  clusterId: string;
  poolId: string;
  memberStorageNames: Set<string>;
}) {
  const storageQuery = useClusterStorage(clusterId);
  const updatePool = useUpdatePool(clusterId);
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);

  const availableStorage = useMemo(() => {
    const seen = new Set<string>();
    return (storageQuery.data ?? []).filter((s) => {
      if (memberStorageNames.has(s.storage) || seen.has(s.storage))
        return false;
      seen.add(s.storage);
      return true;
    });
  }, [storageQuery.data, memberStorageNames]);

  const toggleStorage = (name: string) => {
    setSelected((prev) =>
      prev.includes(name) ? prev.filter((n) => n !== name) : [...prev, name],
    );
  };

  const handleAdd = () => {
    if (selected.length === 0) return;
    updatePool.mutate(
      { poolid: poolId, storage: selected.join(",") },
      {
        onSuccess: () => {
          setOpen(false);
          setSelected([]);
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (!v) {
          setSelected([]);
          setPickerOpen(false);
        }
      }}
    >
      <DialogTrigger asChild>
        <Button size="sm" variant="outline">
          <Database className="mr-2 h-4 w-4" />
          Add storage
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Add storage to {poolId}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <Popover open={pickerOpen} onOpenChange={setPickerOpen}>
            <PopoverTrigger asChild>
              <Button
                variant="outline"
                role="combobox"
                className="w-full justify-between font-normal"
              >
                {selected.length > 0
                  ? `${String(selected.length)} storage${selected.length > 1 ? "s" : ""} selected`
                  : "Select storage..."}
                <ChevronsUpDown className="ml-2 h-4 w-4 shrink-0 opacity-50" />
              </Button>
            </PopoverTrigger>
            <PopoverContent
              className="w-(--radix-popover-trigger-width) p-0"
              align="start"
            >
              <Command>
                <CommandInput placeholder="Search storage..." />
                <CommandList>
                  <CommandEmpty>No storage available</CommandEmpty>
                  <CommandGroup>
                    {availableStorage.map((s) => (
                      <CommandItem
                        key={s.storage}
                        value={s.storage}
                        onSelect={() => {
                          toggleStorage(s.storage);
                        }}
                      >
                        <Check
                          className={cn(
                            "mr-2 h-4 w-4",
                            selected.includes(s.storage)
                              ? "opacity-100"
                              : "opacity-0",
                          )}
                        />
                        <span>{s.storage}</span>
                        <Badge variant="outline" className="ml-auto">
                          {s.type}
                        </Badge>
                      </CommandItem>
                    ))}
                  </CommandGroup>
                </CommandList>
              </Command>
            </PopoverContent>
          </Popover>

          {selected.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {selected.map((name) => (
                <Badge key={name} variant="secondary" className="gap-1">
                  {name}
                  <button
                    aria-label={`Remove ${name}`}
                    type="button"
                    onClick={() => {
                      toggleStorage(name);
                    }}
                    className="ml-1 hover:text-destructive"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </Badge>
              ))}
            </div>
          )}

          <div className="flex gap-2">
            <Button
              onClick={handleAdd}
              disabled={selected.length === 0 || updatePool.isPending}
            >
              {updatePool.isPending
                ? "Adding..."
                : `Add ${selected.length > 0 ? String(selected.length) : ""} Storage`}
            </Button>
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false);
              }}
            >
              Cancel
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

// --- Pool Members (expandable row with add/remove) ---

function PoolMembers(props: {
  clusterId: string;
  poolId: string;
  canManage: boolean;
}) {
  // A pool Nexara cannot address shows why instead of its members: reading
  // them needs the same path, which apiPath refuses to build or the route
  // refuses to take (poolHint).
  const hint = poolHint(props.poolId);
  if (hint !== null) {
    return <p className="py-2 text-xs text-muted-foreground">{hint}</p>;
  }
  return <AddressablePoolMembers {...props} />;
}

function AddressablePoolMembers({
  clusterId,
  poolId,
  canManage,
}: {
  clusterId: string;
  poolId: string;
  canManage: boolean;
}) {
  const poolQuery = useResourcePool(clusterId, poolId);
  const updatePool = useUpdatePool(clusterId);
  const [pendingRemove, setPendingRemove] = useState<PoolMember | null>(null);
  // Where focus goes after a confirmed removal: the Remove button that opened
  // the dialog is disabled by then (see below), so ConfirmDeleteDialog's
  // return of focus to its opener would not take and focus would fall to
  // <body>. A cancelled dialog leaves ConfirmDeleteDialog to return focus to
  // that button. confirmedRef marks the one close that follows a confirm.
  const listRef = useRef<HTMLDivElement>(null);
  const confirmedRef = useRef(false);

  const memberVMIDs = useMemo(() => {
    const ids = new Set<number>();
    for (const m of poolQuery.data?.members ?? []) {
      if (m.vmid != null) ids.add(m.vmid);
    }
    return ids;
  }, [poolQuery.data?.members]);

  const memberStorageNames = useMemo(() => {
    const names = new Set<string>();
    for (const m of poolQuery.data?.members ?? []) {
      if (m.type === "storage" && m.storage) names.add(m.storage);
    }
    return names;
  }, [poolQuery.data?.members]);

  const handleRemove = (member: PoolMember) => {
    confirmedRef.current = true;
    updatePool.mutate({ poolid: poolId, ...memberRemoval(member) });
  };

  if (poolQuery.isLoading) return <Skeleton className="h-10 w-full" />;

  const members = poolQuery.data?.members ?? [];

  return (
    <div
      ref={listRef}
      tabIndex={-1}
      role="group"
      aria-label={`Members of pool ${poolId}`}
      className="space-y-3 py-2 outline-none"
    >
      {/* Action buttons */}
      {canManage && (
        <div className="flex gap-2">
          <AddVMDialog
            clusterId={clusterId}
            poolId={poolId}
            memberVMIDs={memberVMIDs}
          />
          <AddStorageDialog
            clusterId={clusterId}
            poolId={poolId}
            memberStorageNames={memberStorageNames}
          />
        </div>
      )}

      {/* Members table */}
      {members.length > 0 ? (
        <>
          <p className="text-[12.5px] font-medium">
            Members ({members.length})
          </p>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>ID</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>Name</TableHead>
                <TableHead>Node</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Memory</TableHead>
                {canManage && <TableHead className="w-10"></TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {members.map((m) => (
                <TableRow key={m.id}>
                  <TableCell className="font-mono text-xs">{m.id}</TableCell>
                  <TableCell>
                    <Badge variant="outline">{m.type}</Badge>
                  </TableCell>
                  <TableCell>{m.name ?? m.storage ?? m.text ?? "—"}</TableCell>
                  <TableCell>{m.node}</TableCell>
                  <TableCell>
                    <Badge
                      variant={m.status === "running" ? "healthy" : "secondary"}
                    >
                      {m.status ?? "—"}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    {m["maxmem"] != null
                      ? formatBytes(Number(m["maxmem"]))
                      : "—"}
                  </TableCell>
                  {canManage && (
                    <TableCell>
                      <Button
                        aria-label={`Remove ${m.name ?? m.storage ?? m.text ?? m.id}`}
                        variant="ghost"
                        size="sm"
                        className="text-muted-foreground hover:text-destructive"
                        // One removal at a time: while one is in flight no
                        // Remove button opens the confirmation, so neither a
                        // second click nor a second confirm can send another
                        // PUT. A failure is toasted once, with the server's
                        // message, by the mutation-error net in
                        // lib/query-client.ts (useUpdatePool has no onError of
                        // its own; adding a per-call one here would not
                        // silence that net, so it would toast twice). The
                        // member then stays listed. On success useUpdatePool
                        // stays pending until the pool is re-read, so the
                        // buttons come back only once the member is gone.
                        disabled={updatePool.isPending}
                        onClick={() => {
                          setPendingRemove(m);
                        }}
                      >
                        <X className="h-3.5 w-3.5" />
                      </Button>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </>
      ) : (
        <p className="text-xs text-muted-foreground">
          No members in this pool.
        </p>
      )}
      {/*
        pve-manager PVE/API2/Pool.pm "update_pool" with delete=1 only drops
        the vmid or storage id from the pool in user.cfg. What that takes
        away is in pve-access-control PVE/RPCEnvironment.pm: roles granted on
        /pool/<pool> are applied to /vms/<vmid> and /storage/<id> of the
        pool's members only, so a member that leaves loses them.
      */}
      <ConfirmDeleteDialog
        target={pendingRemove}
        onClose={() => {
          setPendingRemove(null);
        }}
        onConfirm={handleRemove}
        onCloseAutoFocus={(e) => {
          if (!confirmedRef.current) return;
          confirmedRef.current = false;
          e.preventDefault();
          listRef.current?.focus();
        }}
        title={(m) => `Remove ${memberLabel(m)} from pool ${poolId}?`}
        description={(m) =>
          `Proxmox takes ${memberLabel(m)} out of the pool as soon as you confirm. The ${memberKind(m)} itself is not changed, but a permission granted on pool ${poolId} no longer applies to it: a user or token that reaches it only through this pool loses that access. To undo, add it to the pool again.`
        }
        confirmLabel="Remove"
      />
    </div>
  );
}

/** How the confirmation names a member: its name, else its id. */
function memberLabel(m: PoolMember): string {
  if (m.type === "storage") return `storage ${m.storage ?? m.id}`;
  if (m.type === "network") return `VNet ${m.text ?? m.network ?? m.id}`;
  const vmid = m.vmid != null ? String(m.vmid) : m.id;
  return m.name ? `${m.name} (${vmid})` : vmid;
}

function memberKind(m: PoolMember): string {
  if (m.type === "storage") return "storage";
  if (m.type === "network") return "VNet";
  return "guest";
}

/**
 * The update that takes a member out: each kind leaves by its own list, and a
 * VNet (Proxmox VE 9.3) by `network`, as Proxmox lists it.
 */
function memberRemoval(m: PoolMember): {
  vms?: string;
  storage?: string;
  network?: string;
  delete: "1";
} {
  if (m.type === "storage") return { storage: m.storage ?? m.id, delete: "1" };
  if (m.type === "network")
    return {
      network: m.network ?? m.id.replace(/^network\//, ""),
      delete: "1",
    };
  return { vms: String(m.vmid ?? m.id), delete: "1" };
}
