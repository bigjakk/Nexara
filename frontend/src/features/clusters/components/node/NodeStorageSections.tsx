import { Fragment, useState, type ReactNode } from "react";
import { Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Panel } from "@/components/page/Panel";
import { UsageBar } from "@/components/UsageBar";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { describeError } from "@/lib/api-error";
import { formatBytes } from "@/lib/format";
import { checkInteger } from "@/lib/field-checks";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useNodeZFSPools,
  useNodeLVM,
  useNodeLVMThin,
  type ZFSPoolResponse,
  type LVMVolumeGroupResponse,
  type LVMThinPoolResponse,
  type DirectoryEntryResponse,
  type LiveDiskResponse,
  useUnusedDisks,
  useCreateZFSPool,
  useDeleteZFSPool,
  useCreateLVM,
  useDeleteLVM,
  useCreateLVMThin,
  useDeleteLVMThin,
  useNodeDirectories,
  useCreateDirectory,
  useDeleteDirectory,
} from "../../api/cluster-queries";
import { zfsHealthTone } from "@/lib/zfs-health";
import { NoValue, StateText } from "./StateText";
import { ZFSPoolDetailDialog } from "./ZFSPoolDetailDialog";

const SELECT_CLASS =
  "h-8 w-full rounded-md border border-input bg-background px-2 text-sm";

/**
 * What the four create forms show where their disk picker would be. An empty
 * picker is the same picture whether the node has no spare disks or Nexara
 * could not ask it, so the distinction has to come from the query.
 */
function UnusedDisksNotice({
  query,
  className,
}: {
  query: Parameters<typeof QueryStateNotice>[0]["query"];
  className?: string;
}) {
  return (
    <QueryStateNotice
      query={query}
      subject="this node's disks"
      empty="No unused disks available."
      skeletonClassName={className ?? "h-8 w-full"}
    />
  );
}

function diskLabel(d: LiveDiskResponse): string {
  const size = formatBytes(d.size);
  const model = d.model ? ` - ${d.model}` : "";
  const used = d.used ? ` [${d.used}]` : " [unused]";
  return `${d.dev_path} (${size}${model})${used}`;
}

/** "3 pools", or nothing to say when there are none (or none read yet). */
function countOf(
  items: readonly unknown[] | undefined,
  one: string,
  many: string,
): string | undefined {
  const n = items?.length ?? 0;
  return n === 0 ? undefined : `${String(n)} ${n === 1 ? one : many}`;
}

/**
 * One kind of local storage as a panel: its Create button in the title row,
 * the create form under it while open, then the table or what stands in for
 * one.
 */
function StoragePanel({
  title,
  count,
  createLabel,
  canCreate,
  showCreate,
  onToggleCreate,
  form,
  children,
}: {
  title: string;
  /** How many there are, in words, once known and above zero. */
  count: string | undefined;
  createLabel: string;
  /** Whether the Create button is offered: creating takes manage:node. */
  canCreate: boolean;
  showCreate: boolean;
  onToggleCreate: () => void;
  form: ReactNode;
  children: ReactNode;
}) {
  return (
    <Panel
      flush
      title={title}
      aside={count}
      actions={
        canCreate ? (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            aria-expanded={showCreate}
            onClick={onToggleCreate}
          >
            <Plus className="h-4 w-4" />
            {createLabel}
          </Button>
        ) : undefined
      }
    >
      {showCreate && (
        <div className="mb-3 space-y-3 border-y bg-foreground/[0.025] px-[18px] py-4">
          {form}
        </div>
      )}
      {children}
    </Panel>
  );
}

/** A storage panel's body when it has no table to show. */
function Gutter({ children }: { children: ReactNode }) {
  return <div className="px-[18px] pb-1">{children}</div>;
}

function FormActions({
  onCancel,
  onCreate,
  disabled,
}: {
  onCancel: () => void;
  onCreate: () => void;
  disabled: boolean;
}) {
  return (
    <div className="flex justify-end gap-2">
      <Button variant="outline" size="sm" onClick={onCancel}>
        Cancel
      </Button>
      <Button size="sm" onClick={onCreate} disabled={disabled}>
        Create
      </Button>
    </div>
  );
}

/** The two things a destroy can also clean up, as its dialog offers them. */
function CleanupOptions({
  disks,
  onDisksChange,
  config,
  onConfigChange,
}: {
  disks: boolean;
  onDisksChange: (checked: boolean) => void;
  config: boolean;
  onConfigChange: (checked: boolean) => void;
}) {
  return (
    <div className="space-y-2 py-2">
      <label className="flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={disks}
          onChange={(e) => {
            onDisksChange(e.target.checked);
          }}
          className="rounded border"
        />
        Clean up disks
      </label>
      <p className="ml-6 text-xs text-muted-foreground">
        Wipe partition tables of member disks
      </p>
      <label className="flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={config}
          onChange={(e) => {
            onConfigChange(e.target.checked);
          }}
          className="rounded border"
        />
        Clean up storage configuration
      </label>
      <p className="ml-6 text-xs text-muted-foreground">
        Remove associated storage from Proxmox configuration
      </p>
    </div>
  );
}

/** The trash button that opens a row's destroy dialog. */
function DestroyTrigger({ label }: { label: string }) {
  return (
    <AlertDialogTrigger asChild>
      <Button
        aria-label={label}
        variant="ghost"
        size="icon"
        className="h-7 w-7 text-muted-foreground hover:text-destructive"
      >
        <Trash2 className="h-3.5 w-3.5" />
      </Button>
    </AlertDialogTrigger>
  );
}

/**
 * The end of a row's Destroy dialog, over its section's one destroy mutation:
 * the failure of the destroy this dialog sent while it is still the one open
 * (settle toasts one that lands later, so each is told once; the dialog clears
 * it as it sends again, and closes once one goes through), and a Destroy
 * button that reads Destroying… only in the row whose destroy is out. While
 * another row's is, it waits, saying so: a section destroys one at a time.
 */
function DestroyFooter({
  row,
  pendingFor,
  error,
  onDestroy,
}: {
  row: string;
  /** The row whose destroy is out; undefined while none is. */
  pendingFor: string | undefined;
  error: string;
  onDestroy: () => void;
}) {
  const { t } = useTranslation(["clusters", "common"]);
  return (
    <>
      {error !== "" && <p className="text-sm text-destructive">{error}</p>}
      {pendingFor !== undefined && pendingFor !== row && (
        <p className="text-sm text-muted-foreground">
          {t("nodeStorageSections.otherDestroyRunning", { name: pendingFor })}
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel>{t("common:cancel")}</AlertDialogCancel>
        <AlertDialogAction
          className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
          disabled={pendingFor !== undefined}
          onClick={(e) => {
            e.preventDefault();
            onDestroy();
          }}
        >
          {pendingFor === row
            ? t("nodeStorageSections.destroying")
            : t("nodeStorageSections.destroy")}
        </AlertDialogAction>
      </AlertDialogFooter>
    </>
  );
}

/**
 * Proxmox's Create ZFS name check (node/ZFS.js, after libzfs's
 * zpool_name_valid): a letter first, and not a name zpool reserves.
 */
function zfsPoolNameAllowed(name: string): boolean {
  return (
    !/^(mirror|raidz|draid|spare)/.test(name) &&
    name !== "log" &&
    /^[a-zA-Z][a-zA-Z0-9\-_.]*$/.test(name)
  );
}

export function ZFSPoolsSection({
  clusterId,
  nodeName,
  canEdit,
}: {
  clusterId: string;
  nodeName: string;
  /** Whether Create and Destroy are offered: both take manage:node. */
  canEdit: boolean;
}) {
  const { t } = useTranslation("clusters");
  const { t: tz } = useTranslation("pbs-disks");
  const poolsQuery = useNodeZFSPools(clusterId, nodeName);
  const [detailPool, setDetailPool] = useState<string | null>(null);
  const pools = poolsQuery.data;
  const liveDisksQuery = useUnusedDisks(clusterId, nodeName);
  const liveDisks = liveDisksQuery.data;
  const [showCreate, setShowCreate] = useState(false);
  const [zfsName, setZfsName] = useState("");
  const [zfsRaid, setZfsRaid] = useState("single");
  const [zfsSelectedDisks, setZfsSelectedDisks] = useState<string[]>([]);
  const [zfsCompression, setZfsCompression] = useState("on");
  // Proxmox's dialog defaults: ashift 12, the pool added as a storage.
  const [zfsAshift, setZfsAshift] = useState("12");
  const [zfsAddStorage, setZfsAddStorage] = useState(true);
  const [draidData, setDraidData] = useState("");
  const [draidSpares, setDraidSpares] = useState("");
  const createZFS = useCreateZFSPool(clusterId, nodeName);
  const deleteZFS = useDeleteZFSPool(clusterId, nodeName);
  // Which row's Destroy dialog is open: each row has its own, over one
  // mutation, so a failure that lands after it closed is toasted instead.
  const [destroying, setDestroying] = useState<string | null>(null);
  const settle = useSaveOutcome(destroying);
  const [deleteError, setDeleteError] = useState("");
  const pendingFor = deleteZFS.isPending
    ? deleteZFS.variables.poolName
    : undefined;
  // A row gone with its dialog open forgets it: a row made again under its name
  // must not open its Destroy dialog by itself. So in each section.
  if (
    destroying !== null &&
    !(pools ?? []).some((p) => p.name === destroying)
  ) {
    setDestroying(null);
  }
  const [cleanupDisks, setCleanupDisks] = useState(true);
  const [cleanupConfig, setCleanupConfig] = useState(true);

  const unusedDisks = liveDisks ?? [];

  const toggleDisk = (devPath: string) => {
    setZfsSelectedDisks((prev) =>
      prev.includes(devPath)
        ? prev.filter((p) => p !== devPath)
        : [...prev, devPath],
    );
  };

  const isDraid = zfsRaid.startsWith("draid");
  const ashift = checkInteger(zfsAshift, 9, 16);
  const data = checkInteger(draidData, 1, Infinity);
  const spares = checkInteger(draidSpares, 0, Infinity);
  // As in Proxmox's dialog, a dRAID level needs both of its numbers.
  const draidReady =
    !isDraid ||
    (data.ok && data.value !== null && spares.ok && spares.value !== null);

  const handleCreate = () => {
    createZFS.mutate(
      {
        name: zfsName,
        raidlevel: zfsRaid,
        devices: zfsSelectedDisks.join(","),
        compression: zfsCompression,
        ...(ashift.ok && ashift.value !== null && { ashift: ashift.value }),
        ...(isDraid &&
          data.ok &&
          spares.ok && {
            "draid-config": `data=${String(data.value)},spares=${String(spares.value)}`,
          }),
        add_storage: zfsAddStorage,
      },
      {
        onSuccess: () => {
          setShowCreate(false);
          setZfsName("");
          setZfsSelectedDisks([]);
        },
      },
    );
  };

  return (
    <StoragePanel
      title="ZFS pools"
      count={countOf(pools, "pool", "pools")}
      createLabel="Create ZFS"
      canCreate={canEdit}
      showCreate={showCreate}
      onToggleCreate={() => {
        setShowCreate(!showCreate);
      }}
      form={
        <>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="space-y-1">
              <Label className="text-xs">Pool name</Label>
              <Input
                className="h-8 text-sm"
                value={zfsName}
                onChange={(e) => {
                  setZfsName(e.target.value);
                }}
                placeholder="e.g. mypool"
              />
            </div>
            <div className="space-y-1">
              <Label className="text-xs">RAID level</Label>
              <select
                className={SELECT_CLASS}
                value={zfsRaid}
                onChange={(e) => {
                  setZfsRaid(e.target.value);
                }}
              >
                <option value="single">Single disk</option>
                <option value="mirror">Mirror</option>
                <option value="raid10">RAID10</option>
                <option value="raidz">RAIDZ</option>
                <option value="raidz2">RAIDZ2</option>
                <option value="raidz3">RAIDZ3</option>
                <option value="draid">dRAID</option>
                <option value="draid2">dRAID2</option>
                <option value="draid3">dRAID3</option>
              </select>
            </div>
            {isDraid && (
              <>
                <div className="space-y-1">
                  <Label htmlFor="zfs-draid-data" className="text-xs">
                    {t("nodeStorageSections.draidData")}
                  </Label>
                  <Input
                    id="zfs-draid-data"
                    inputMode="numeric"
                    className="h-8 text-sm"
                    value={draidData}
                    onChange={(e) => {
                      setDraidData(e.target.value);
                    }}
                  />
                  {!data.ok && (
                    <p className="text-xs text-destructive">{data.error}</p>
                  )}
                </div>
                <div className="space-y-1">
                  <Label htmlFor="zfs-draid-spares" className="text-xs">
                    {t("nodeStorageSections.draidSpares")}
                  </Label>
                  <Input
                    id="zfs-draid-spares"
                    inputMode="numeric"
                    className="h-8 text-sm"
                    value={draidSpares}
                    onChange={(e) => {
                      setDraidSpares(e.target.value);
                    }}
                  />
                  {!spares.ok && (
                    <p className="text-xs text-destructive">{spares.error}</p>
                  )}
                </div>
              </>
            )}
            <div className="space-y-1 sm:col-span-2">
              <Label className="text-xs">
                Select disks ({zfsSelectedDisks.length} selected)
              </Label>
              {unusedDisks.length === 0 ? (
                <UnusedDisksNotice query={liveDisksQuery} />
              ) : (
                <div className="max-h-40 space-y-1 overflow-auto rounded-md border border-input p-2">
                  {unusedDisks.map((d) => (
                    <label
                      key={d.dev_path}
                      className="flex cursor-pointer items-center gap-2 rounded px-1 py-0.5 text-xs hover:bg-foreground/[0.05]"
                    >
                      <input
                        type="checkbox"
                        checked={zfsSelectedDisks.includes(d.dev_path)}
                        onChange={() => {
                          toggleDisk(d.dev_path);
                        }}
                        className="rounded border"
                      />
                      <span className="font-mono">{d.dev_path}</span>
                      <span className="text-muted-foreground">
                        {formatBytes(d.size)}
                      </span>
                      <span className="text-muted-foreground">
                        {d.model || ""}
                      </span>
                      <span className="text-muted-foreground">
                        {d.disk_type.toUpperCase()}
                      </span>
                    </label>
                  ))}
                </div>
              )}
            </div>
            <div className="space-y-1">
              <Label className="text-xs">Compression</Label>
              <select
                className={SELECT_CLASS}
                value={zfsCompression}
                onChange={(e) => {
                  setZfsCompression(e.target.value);
                }}
              >
                <option value="on">On (LZ4)</option>
                <option value="off">Off</option>
                <option value="gzip">GZIP</option>
                <option value="lz4">LZ4</option>
                <option value="lzjb">LZJB</option>
                <option value="zle">ZLE</option>
                <option value="zstd">ZSTD</option>
              </select>
            </div>
            <div className="space-y-1">
              <Label htmlFor="zfs-ashift" className="text-xs">
                ashift
              </Label>
              <Input
                id="zfs-ashift"
                inputMode="numeric"
                className="h-8 text-sm"
                value={zfsAshift}
                onChange={(e) => {
                  setZfsAshift(e.target.value);
                }}
              />
              {!ashift.ok && (
                <p className="text-xs text-destructive">{ashift.error}</p>
              )}
            </div>
          </div>
          <AddStorageCheckbox
            id="zfs-add-storage"
            checked={zfsAddStorage}
            onChange={setZfsAddStorage}
          />
          <p className="text-xs text-muted-foreground">
            {t("nodeStorageSections.zfsRules")}
          </p>
          <FormActions
            onCancel={() => {
              setShowCreate(false);
            }}
            onCreate={handleCreate}
            disabled={
              !zfsPoolNameAllowed(zfsName) ||
              zfsSelectedDisks.length === 0 ||
              !ashift.ok ||
              !draidReady ||
              createZFS.isPending
            }
          />
        </>
      }
    >
      {!pools || pools.length === 0 ? (
        <Gutter>
          <QueryStateNotice
            query={poolsQuery}
            subject="this node's ZFS pools"
            empty="No ZFS pools found."
          />
        </Gutter>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Size</TableHead>
              <TableHead>Allocated</TableHead>
              <TableHead>Free</TableHead>
              <TableHead className="hidden md:table-cell">
                Fragmentation
              </TableHead>
              <TableHead>Health</TableHead>
              {canEdit && <TableHead className="w-12" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {pools.map((p: ZFSPoolResponse) => (
              <TableRow key={p.name}>
                <TableCell>
                  <button
                    type="button"
                    aria-label={tz("zfs.detailOf", { name: p.name })}
                    className="font-mono text-[13px] text-primary underline-offset-4 hover:underline"
                    onClick={() => {
                      setDetailPool(p.name);
                    }}
                  >
                    {p.name}
                  </button>
                </TableCell>
                <TableCell className="tabular-nums">
                  {formatBytes(p.size)}
                </TableCell>
                <TableCell className="tabular-nums">
                  {formatBytes(p.alloc)}
                </TableCell>
                <TableCell className="tabular-nums">
                  {formatBytes(p.free)}
                </TableCell>
                <TableCell className="hidden tabular-nums md:table-cell">
                  {p.frag}%
                </TableCell>
                <TableCell>
                  <StateText tone={zfsHealthTone(p.health)}>
                    {p.health}
                  </StateText>
                </TableCell>
                {canEdit && (
                  <TableCell className="text-right">
                    <AlertDialog
                      open={destroying === p.name}
                      onOpenChange={(open) => {
                        setDestroying(open ? p.name : null);
                        setDeleteError("");
                      }}
                    >
                      <DestroyTrigger label={`Destroy pool ${p.name}`} />
                      <AlertDialogContent>
                        <AlertDialogHeader>
                          <AlertDialogTitle>Destroy ZFS pool</AlertDialogTitle>
                          <AlertDialogDescription>
                            Are you sure you want to destroy{" "}
                            <span className="font-mono font-semibold">
                              {p.name}
                            </span>
                            ? This will permanently delete the pool and all data
                            on it. This action cannot be undone.
                          </AlertDialogDescription>
                        </AlertDialogHeader>
                        <CleanupOptions
                          disks={cleanupDisks}
                          onDisksChange={setCleanupDisks}
                          config={cleanupConfig}
                          onConfigChange={setCleanupConfig}
                        />
                        <DestroyFooter
                          row={p.name}
                          pendingFor={pendingFor}
                          error={deleteError}
                          onDestroy={() => {
                            setDeleteError("");
                            settle(
                              deleteZFS.mutateAsync({
                                poolName: p.name,
                                cleanupDisks,
                                cleanupConfig,
                              }),
                              {
                                action: t(
                                  "nodeStorageSectionsActions.destroyingZFSPoolName",
                                  { name: p.name },
                                ),
                                onSuccess: () => {
                                  setDestroying(null);
                                },
                                // Its row's dialog opened again meanwhile: closed too.
                                onLateSuccess: () => {
                                  setDestroying((open) =>
                                    open === p.name ? null : open,
                                  );
                                },
                                onError: (e) => {
                                  setDeleteError(
                                    describeError(e) ||
                                      t("nodeStorageSections.destroyFailed"),
                                  );
                                },
                              },
                            );
                          }}
                        />
                      </AlertDialogContent>
                    </AlertDialog>
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <ZFSPoolDetailDialog
        clusterId={clusterId}
        nodeName={nodeName}
        pool={detailPool}
        onClose={() => {
          setDetailPool(null);
        }}
      />
    </StoragePanel>
  );
}

/** The name, disk and "add as storage" fields the three single-disk forms share. */
function SingleDiskFields({
  nameLabel,
  namePlaceholder,
  name,
  onNameChange,
  device,
  onDeviceChange,
  unusedDisks,
  liveDisksQuery,
  children,
}: {
  nameLabel: string;
  namePlaceholder: string;
  name: string;
  onNameChange: (value: string) => void;
  device: string;
  onDeviceChange: (value: string) => void;
  unusedDisks: LiveDiskResponse[];
  liveDisksQuery: Parameters<typeof QueryStateNotice>[0]["query"];
  /** Further fields of the same grid. */
  children?: ReactNode;
}) {
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <div className="space-y-1">
        <Label className="text-xs">{nameLabel}</Label>
        <Input
          className="h-8 text-sm"
          value={name}
          onChange={(e) => {
            onNameChange(e.target.value);
          }}
          placeholder={namePlaceholder}
        />
      </div>
      <div className="space-y-1">
        <Label className="text-xs">Disk</Label>
        <select
          className={SELECT_CLASS}
          value={device}
          onChange={(e) => {
            onDeviceChange(e.target.value);
          }}
        >
          <option value="">Select a disk...</option>
          {unusedDisks.map((d) => (
            <option key={d.dev_path} value={d.dev_path}>
              {diskLabel(d)}
            </option>
          ))}
        </select>
        {unusedDisks.length === 0 && (
          <UnusedDisksNotice query={liveDisksQuery} className="h-4 w-40" />
        )}
      </div>
      {children}
    </div>
  );
}

/**
 * Proxmox's "Assigned to LVs" (node/LVM.js): the share of a volume group or
 * physical volume that logical volumes hold, (size - free) / size.
 */
function AssignedToLVs({ size, free }: { size: number; free: number }) {
  const percent = size > 0 ? ((size - free) / size) * 100 : null;
  return (
    <div className="flex items-center gap-1.5">
      <UsageBar percent={percent} className="w-16 shrink-0" />
      <span className="text-[12.5px] tabular-nums text-muted-foreground">
        {percent === null ? <NoValue /> : `${String(Math.round(percent))}%`}
      </span>
    </div>
  );
}

function AddStorageCheckbox({
  id,
  checked,
  onChange,
}: {
  id: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <div className="flex items-center gap-2">
      <input
        type="checkbox"
        id={id}
        checked={checked}
        onChange={(e) => {
          onChange(e.target.checked);
        }}
        className="rounded border"
      />
      <Label htmlFor={id} className="text-xs">
        Add as Proxmox storage
      </Label>
    </div>
  );
}

export function LVMSection({
  clusterId,
  nodeName,
  canEdit,
}: {
  clusterId: string;
  nodeName: string;
  /** Whether Create and Destroy are offered: both take manage:node. */
  canEdit: boolean;
}) {
  const { t } = useTranslation("clusters");
  const vgsQuery = useNodeLVM(clusterId, nodeName);
  const vgs = vgsQuery.data;
  const liveDisksQuery = useUnusedDisks(clusterId, nodeName);
  const liveDisks = liveDisksQuery.data;
  const [showCreate, setShowCreate] = useState(false);
  const [lvmName, setLvmName] = useState("");
  const [lvmDevice, setLvmDevice] = useState("");
  const [lvmAddStorage, setLvmAddStorage] = useState(true);
  const createLVM = useCreateLVM(clusterId, nodeName);
  const deleteLVM = useDeleteLVM(clusterId, nodeName);
  // Which row's Destroy dialog is open: each row has its own, over one
  // mutation, so a failure that lands after it closed is toasted instead.
  const [destroying, setDestroying] = useState<string | null>(null);
  const settle = useSaveOutcome(destroying);
  const [deleteError, setDeleteError] = useState("");
  const pendingFor = deleteLVM.isPending ? deleteLVM.variables.name : undefined;
  if (destroying !== null && !(vgs ?? []).some((v) => v.name === destroying)) {
    setDestroying(null);
  }
  const [lvmCleanupDisks, setLvmCleanupDisks] = useState(true);
  const [lvmCleanupConfig, setLvmCleanupConfig] = useState(true);
  const unusedDisks = liveDisks ?? [];

  const handleCreate = () => {
    createLVM.mutate(
      { name: lvmName, device: lvmDevice, add_storage: lvmAddStorage },
      {
        onSuccess: () => {
          setShowCreate(false);
          setLvmName("");
          setLvmDevice("");
        },
      },
    );
  };

  return (
    <StoragePanel
      title="LVM volume groups"
      count={countOf(vgs, "volume group", "volume groups")}
      createLabel="Create LVM"
      canCreate={canEdit}
      showCreate={showCreate}
      onToggleCreate={() => {
        setShowCreate(!showCreate);
      }}
      form={
        <>
          <SingleDiskFields
            nameLabel="Volume group name"
            namePlaceholder="e.g. myvg"
            name={lvmName}
            onNameChange={setLvmName}
            device={lvmDevice}
            onDeviceChange={setLvmDevice}
            unusedDisks={unusedDisks}
            liveDisksQuery={liveDisksQuery}
          />
          <AddStorageCheckbox
            id="lvm-add-storage"
            checked={lvmAddStorage}
            onChange={setLvmAddStorage}
          />
          <FormActions
            onCancel={() => {
              setShowCreate(false);
            }}
            onCreate={handleCreate}
            disabled={!lvmName || !lvmDevice || createLVM.isPending}
          />
        </>
      }
    >
      {!vgs || vgs.length === 0 ? (
        <Gutter>
          <QueryStateNotice
            query={vgsQuery}
            subject="this node's LVM volume groups"
            empty="No LVM volume groups found."
          />
        </Gutter>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>{t("nodeStorageSections.lvCount")}</TableHead>
              <TableHead>{t("nodeStorageSections.assignedToLVs")}</TableHead>
              <TableHead>Size</TableHead>
              <TableHead>Free</TableHead>
              {canEdit && <TableHead className="w-12" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {vgs.map((vg: LVMVolumeGroupResponse) => (
              <Fragment key={vg.name}>
                <TableRow>
                  <TableCell className="font-mono text-[13px]">
                    {vg.name}
                  </TableCell>
                  <TableCell className="tabular-nums">{vg.lv_count}</TableCell>
                  <TableCell>
                    <AssignedToLVs size={vg.size} free={vg.free} />
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(vg.size)}
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(vg.free)}
                  </TableCell>
                  {canEdit && (
                    <TableCell className="text-right">
                      <AlertDialog
                        open={destroying === vg.name}
                        onOpenChange={(open) => {
                          setDestroying(open ? vg.name : null);
                          setDeleteError("");
                        }}
                      >
                        <DestroyTrigger
                          label={`Destroy volume group ${vg.name}`}
                        />
                        <AlertDialogContent>
                          <AlertDialogHeader>
                            <AlertDialogTitle>
                              Destroy LVM volume group
                            </AlertDialogTitle>
                            <AlertDialogDescription>
                              Are you sure you want to destroy{" "}
                              <span className="font-mono font-semibold">
                                {vg.name}
                              </span>
                              ? This will permanently delete the volume group
                              and all data on it. This action cannot be undone.
                            </AlertDialogDescription>
                          </AlertDialogHeader>
                          <CleanupOptions
                            disks={lvmCleanupDisks}
                            onDisksChange={setLvmCleanupDisks}
                            config={lvmCleanupConfig}
                            onConfigChange={setLvmCleanupConfig}
                          />
                          <DestroyFooter
                            row={vg.name}
                            pendingFor={pendingFor}
                            error={deleteError}
                            onDestroy={() => {
                              setDeleteError("");
                              settle(
                                deleteLVM.mutateAsync({
                                  name: vg.name,
                                  cleanupDisks: lvmCleanupDisks,
                                  cleanupConfig: lvmCleanupConfig,
                                }),
                                {
                                  action: t(
                                    "nodeStorageSectionsActions.destroyingVolumeGroupName",
                                    { name: vg.name },
                                  ),
                                  onSuccess: () => {
                                    setDestroying(null);
                                  },
                                  // Its row's dialog opened again meanwhile: closed too.
                                  onLateSuccess: () => {
                                    setDestroying((open) =>
                                      open === vg.name ? null : open,
                                    );
                                  },
                                  onError: (e) => {
                                    setDeleteError(
                                      describeError(e) ||
                                        t("nodeStorageSections.destroyFailed"),
                                    );
                                  },
                                },
                              );
                            }}
                          />
                        </AlertDialogContent>
                      </AlertDialog>
                    </TableCell>
                  )}
                </TableRow>
                {vg.pvs.map((pv) => (
                  <TableRow key={`${vg.name}/${pv.name}`}>
                    <TableCell className="pl-8 font-mono text-[13px]">
                      {pv.name}
                    </TableCell>
                    <TableCell />
                    <TableCell>
                      <AssignedToLVs size={pv.size} free={pv.free} />
                    </TableCell>
                    <TableCell className="tabular-nums">
                      {formatBytes(pv.size)}
                    </TableCell>
                    <TableCell className="tabular-nums">
                      {formatBytes(pv.free)}
                    </TableCell>
                    {canEdit && <TableCell />}
                  </TableRow>
                ))}
              </Fragment>
            ))}
          </TableBody>
        </Table>
      )}
    </StoragePanel>
  );
}

export function LVMThinSection({
  clusterId,
  nodeName,
  canEdit,
}: {
  clusterId: string;
  nodeName: string;
  /** Whether Create and Destroy are offered: both take manage:node. */
  canEdit: boolean;
}) {
  const { t } = useTranslation("clusters");
  const poolsQuery = useNodeLVMThin(clusterId, nodeName);
  const pools = poolsQuery.data;
  const liveDisksQuery = useUnusedDisks(clusterId, nodeName);
  const liveDisks = liveDisksQuery.data;
  const [showCreate, setShowCreate] = useState(false);
  const [thinName, setThinName] = useState("");
  const [thinDevice, setThinDevice] = useState("");
  const [thinAddStorage, setThinAddStorage] = useState(true);
  const createThin = useCreateLVMThin(clusterId, nodeName);
  const deleteThin = useDeleteLVMThin(clusterId, nodeName);
  // Which row's Destroy dialog is open: each row has its own, over one
  // mutation, so a failure that lands after it closed is toasted instead.
  const [destroying, setDestroying] = useState<string | null>(null);
  const settle = useSaveOutcome(destroying);
  const [thinDeleteError, setThinDeleteError] = useState("");
  const pendingFor = deleteThin.isPending
    ? `${deleteThin.variables.vg}/${deleteThin.variables.lv}`
    : undefined;
  if (
    destroying !== null &&
    !(pools ?? []).some((p) => `${p.vg}/${p.lv}` === destroying)
  ) {
    setDestroying(null);
  }
  const [thinCleanupDisks, setThinCleanupDisks] = useState(true);
  const [thinCleanupConfig, setThinCleanupConfig] = useState(true);
  const unusedDisks = liveDisks ?? [];

  const handleCreate = () => {
    createThin.mutate(
      { name: thinName, device: thinDevice, add_storage: thinAddStorage },
      {
        onSuccess: () => {
          setShowCreate(false);
          setThinName("");
          setThinDevice("");
        },
      },
    );
  };

  return (
    <StoragePanel
      title="LVM-thin pools"
      count={countOf(pools, "pool", "pools")}
      createLabel="Create LVM-thin"
      canCreate={canEdit}
      showCreate={showCreate}
      onToggleCreate={() => {
        setShowCreate(!showCreate);
      }}
      form={
        <>
          <SingleDiskFields
            nameLabel="Thin pool name"
            namePlaceholder="e.g. mythinpool"
            name={thinName}
            onNameChange={setThinName}
            device={thinDevice}
            onDeviceChange={setThinDevice}
            unusedDisks={unusedDisks}
            liveDisksQuery={liveDisksQuery}
          />
          <AddStorageCheckbox
            id="thin-add-storage"
            checked={thinAddStorage}
            onChange={setThinAddStorage}
          />
          <FormActions
            onCancel={() => {
              setShowCreate(false);
            }}
            onCreate={handleCreate}
            disabled={!thinName || !thinDevice || createThin.isPending}
          />
        </>
      }
    >
      {!pools || pools.length === 0 ? (
        <Gutter>
          <QueryStateNotice
            query={poolsQuery}
            subject="this node's LVM thin pools"
            empty="No LVM thin pools found."
          />
        </Gutter>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>Logical volume</TableHead>
              <TableHead>Volume group</TableHead>
              <TableHead>Size</TableHead>
              <TableHead>Used</TableHead>
              <TableHead>Data</TableHead>
              {canEdit && <TableHead className="w-12" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {pools.map((p: LVMThinPoolResponse) => (
              <TableRow key={`${p.vg}-${p.lv}`}>
                <TableCell className="font-mono text-[13px]">{p.lv}</TableCell>
                <TableCell className="font-mono text-[13px]">{p.vg}</TableCell>
                <TableCell className="tabular-nums">
                  {formatBytes(p.lv_size)}
                </TableCell>
                <TableCell className="tabular-nums">
                  {formatBytes(p.used)}
                </TableCell>
                <TableCell className="tabular-nums">
                  {p.data_percent.toFixed(1)}%
                </TableCell>
                {canEdit && (
                  <TableCell className="text-right">
                    <AlertDialog
                      open={destroying === `${p.vg}/${p.lv}`}
                      onOpenChange={(open) => {
                        setDestroying(open ? `${p.vg}/${p.lv}` : null);
                        setThinDeleteError("");
                      }}
                    >
                      <DestroyTrigger
                        label={`Destroy thin pool ${p.vg}/${p.lv}`}
                      />
                      <AlertDialogContent>
                        <AlertDialogHeader>
                          <AlertDialogTitle>
                            Destroy LVM-thin pool
                          </AlertDialogTitle>
                          <AlertDialogDescription>
                            Are you sure you want to destroy{" "}
                            <span className="font-mono font-semibold">
                              {p.vg}/{p.lv}
                            </span>
                            ? This will permanently delete the thin pool and all
                            data on it. This action cannot be undone.
                          </AlertDialogDescription>
                        </AlertDialogHeader>
                        <CleanupOptions
                          disks={thinCleanupDisks}
                          onDisksChange={setThinCleanupDisks}
                          config={thinCleanupConfig}
                          onConfigChange={setThinCleanupConfig}
                        />
                        <DestroyFooter
                          row={`${p.vg}/${p.lv}`}
                          pendingFor={pendingFor}
                          error={thinDeleteError}
                          onDestroy={() => {
                            setThinDeleteError("");
                            settle(
                              deleteThin.mutateAsync({
                                lv: p.lv,
                                vg: p.vg,
                                cleanupDisks: thinCleanupDisks,
                                cleanupConfig: thinCleanupConfig,
                              }),
                              {
                                action: t(
                                  "nodeStorageSectionsActions.destroyingThinPoolVgLv",
                                  { vg: p.vg, lv: p.lv },
                                ),
                                onSuccess: () => {
                                  setDestroying(null);
                                },
                                // Its row's dialog opened again meanwhile: closed too.
                                onLateSuccess: () => {
                                  setDestroying((open) =>
                                    open === `${p.vg}/${p.lv}` ? null : open,
                                  );
                                },
                                onError: (e) => {
                                  setThinDeleteError(
                                    describeError(e) ||
                                      t("nodeStorageSections.destroyFailed"),
                                  );
                                },
                              },
                            );
                          }}
                        />
                      </AlertDialogContent>
                    </AlertDialog>
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </StoragePanel>
  );
}

export function DirectorySection({
  clusterId,
  nodeName,
  canEdit,
}: {
  clusterId: string;
  nodeName: string;
  /** Whether Create and Destroy are offered: both take manage:node. */
  canEdit: boolean;
}) {
  const { t } = useTranslation("clusters");
  const dirsQuery = useNodeDirectories(clusterId, nodeName);
  const dirs = dirsQuery.data;
  const liveDisksQuery = useUnusedDisks(clusterId, nodeName);
  const liveDisks = liveDisksQuery.data;
  const [showCreate, setShowCreate] = useState(false);
  const [dirName, setDirName] = useState("");
  const [dirDevice, setDirDevice] = useState("");
  const [dirFs, setDirFs] = useState("ext4");
  const [dirAddStorage, setDirAddStorage] = useState(true);
  const createDir = useCreateDirectory(clusterId, nodeName);
  const deleteDir = useDeleteDirectory(clusterId, nodeName);
  // Which row's Destroy dialog is open: each row has its own, over one
  // mutation, so a failure that lands after it closed is toasted instead.
  const [destroying, setDestroying] = useState<string | null>(null);
  const settle = useSaveOutcome(destroying);
  const [deleteError, setDeleteError] = useState("");
  const pendingFor = deleteDir.isPending ? deleteDir.variables.name : undefined;
  if (
    destroying !== null &&
    !(dirs ?? []).some(
      (d) => d.path.replace(/^\/mnt\/pve\//, "") === destroying,
    )
  ) {
    setDestroying(null);
  }
  const [dirCleanupDisks, setDirCleanupDisks] = useState(true);
  const [dirCleanupConfig, setDirCleanupConfig] = useState(true);
  const unusedDisks = liveDisks ?? [];

  const handleCreate = () => {
    createDir.mutate(
      {
        name: dirName,
        device: dirDevice,
        filesystem: dirFs,
        add_storage: dirAddStorage,
      },
      {
        onSuccess: () => {
          setShowCreate(false);
          setDirName("");
          setDirDevice("");
        },
      },
    );
  };

  return (
    <StoragePanel
      title="Directory storage"
      count={countOf(dirs, "entry", "entries")}
      createLabel="Create directory"
      canCreate={canEdit}
      showCreate={showCreate}
      onToggleCreate={() => {
        setShowCreate(!showCreate);
      }}
      form={
        <>
          <SingleDiskFields
            nameLabel="Name"
            namePlaceholder="e.g. mydir"
            name={dirName}
            onNameChange={setDirName}
            device={dirDevice}
            onDeviceChange={setDirDevice}
            unusedDisks={unusedDisks}
            liveDisksQuery={liveDisksQuery}
          >
            <div className="space-y-1">
              <Label className="text-xs">Filesystem</Label>
              <select
                className={SELECT_CLASS}
                value={dirFs}
                onChange={(e) => {
                  setDirFs(e.target.value);
                }}
              >
                <option value="ext4">ext4</option>
                <option value="xfs">XFS</option>
              </select>
            </div>
          </SingleDiskFields>
          <AddStorageCheckbox
            id="dir-add-storage"
            checked={dirAddStorage}
            onChange={setDirAddStorage}
          />
          <FormActions
            onCancel={() => {
              setShowCreate(false);
            }}
            onCreate={handleCreate}
            disabled={!dirName || !dirDevice || createDir.isPending}
          />
        </>
      }
    >
      {!dirs || dirs.length === 0 ? (
        <Gutter>
          <QueryStateNotice
            query={dirsQuery}
            subject="this node's directory storage entries"
            empty="No directory storage entries found."
          />
        </Gutter>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>Path</TableHead>
              <TableHead>Device</TableHead>
              <TableHead>Type</TableHead>
              <TableHead>Options</TableHead>
              {canEdit && <TableHead className="w-12" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {dirs.map((d: DirectoryEntryResponse) => {
              // Proxmox lists only its own /mnt/pve/<name> mounts and
              // destroys one by that name.
              const name = d.path.replace(/^\/mnt\/pve\//, "");
              return (
                <TableRow key={d.path}>
                  <TableCell className="font-mono text-[13px]">
                    {d.path}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {d.device}
                  </TableCell>
                  <TableCell>{d.type}</TableCell>
                  <TableCell className="text-muted-foreground">
                    {d.options || <NoValue />}
                  </TableCell>
                  {canEdit && (
                    <TableCell className="text-right">
                      <AlertDialog
                        open={destroying === name}
                        onOpenChange={(open) => {
                          setDestroying(open ? name : null);
                          setDeleteError("");
                        }}
                      >
                        <DestroyTrigger label={`Destroy directory ${name}`} />
                        <AlertDialogContent>
                          <AlertDialogHeader>
                            <AlertDialogTitle>
                              Destroy directory storage
                            </AlertDialogTitle>
                            <AlertDialogDescription>
                              {t("nodeStorageSections.destroyDirectory", {
                                path: d.path,
                                device: d.device,
                              })}
                            </AlertDialogDescription>
                          </AlertDialogHeader>
                          <CleanupOptions
                            disks={dirCleanupDisks}
                            onDisksChange={setDirCleanupDisks}
                            config={dirCleanupConfig}
                            onConfigChange={setDirCleanupConfig}
                          />
                          <DestroyFooter
                            row={name}
                            pendingFor={pendingFor}
                            error={deleteError}
                            onDestroy={() => {
                              setDeleteError("");
                              settle(
                                deleteDir.mutateAsync({
                                  name,
                                  cleanupDisks: dirCleanupDisks,
                                  cleanupConfig: dirCleanupConfig,
                                }),
                                {
                                  action: t(
                                    "nodeStorageSectionsActions.destroyingDirectoryName",
                                    { name },
                                  ),
                                  onSuccess: () => {
                                    setDestroying(null);
                                  },
                                  // Its row's dialog opened again meanwhile: closed too.
                                  onLateSuccess: () => {
                                    setDestroying((open) =>
                                      open === name ? null : open,
                                    );
                                  },
                                  onError: (e) => {
                                    setDeleteError(
                                      describeError(e) ||
                                        t("nodeStorageSections.destroyFailed"),
                                    );
                                  },
                                },
                              );
                            }}
                          />
                        </AlertDialogContent>
                      </AlertDialog>
                    </TableCell>
                  )}
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </StoragePanel>
  );
}
