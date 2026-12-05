import {
  use,
  useCallback,
  useEffect,
  useLayoutEffect,
  useState,
  useMemo,
  useRef,
} from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  Cpu,
  Loader2,
  Plus,
  Trash2,
  Network,
  HardDrive,
  FolderOpen,
  Unplug,
} from "lucide-react";
import { formatBytes } from "@/lib/format";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { Panel } from "@/components/page/Panel";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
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
  containerConfigKey,
  useContainerConfig,
  useContainerPending,
  useRevertContainerConfig,
  useSetResourceConfig,
  useResizeContainerDisk,
  useMoveContainerVolume,
} from "../api/vm-queries";
import {
  useClusterNodes,
  useNodeBridges,
} from "@/features/clusters/api/cluster-queries";
import { useClusterStorage } from "@/features/storage/api/storage-queries";
import { DiskMoveOptions } from "@/features/storage/components/DiskMoveOptions";
import { parseBwlimit } from "@/features/storage/lib/disk-move";
import { useTaskLogStore } from "@/stores/task-log-store";
import { ReassignDialog } from "./ReassignDialog";
import {
  parseKVString,
  parseStartup,
  buildStartup,
  type ParsedStartup,
} from "../lib/vm-config-parsers";
import {
  buildMountPoint,
  freeMountPointKeys,
  idmapRefused,
  isBackedUp,
  isNewVolume,
  mountPathProblem,
  mountPointOffers,
  newMountBase,
  newMountValue,
  newVolumeSizeRefused,
  parseMountPoint,
  readMountPointEdit,
  type CTMountPoint,
  type MountPointEdit,
  type MountPointOffers,
  type NewMount,
} from "../lib/ct-mountpoint";
import { filterStorageByContent } from "../lib/storage-filter";
import {
  ContainerMountPointFields,
  NewMountFields,
  RemoveMountButton,
} from "./ContainerMountPointFields";
import {
  parseCTNet,
  buildCTNet,
  emptyCTNet,
  liveAddresses,
  nicProblem,
  offersHostManaged,
  type LiveAddress,
} from "../lib/ct-net";
import { checkMacAddress } from "@/lib/field-checks";
import { useContainerInterfaces } from "../api/container-interfaces-queries";
import type { CTNetEdit } from "../lib/ct-net";
import { parseFeatures, buildFeatures } from "../lib/ct-features";
import type { CTFeatures } from "../lib/ct-features";
import {
  buildEnv,
  envProblem,
  isMaskedEnv,
  parseEnv,
  sameVariables,
  type EnvVariable,
} from "../lib/ct-env";
import type { VMConfig } from "../types/vm";
import {
  Check,
  Checks,
  DeviceList,
  DeviceRow,
  Field,
  FieldGrid,
  Group,
  GroupList,
  IconAction,
  PendingBadge,
  SaveBar,
} from "./hardware/HardwareRows";
import { RowsReadOnlyContext } from "./hardware/read-only";
import { PendingNote } from "./hardware/PendingChange";
import {
  pendingChanges,
  changesAmong,
  type PendingChange,
} from "../lib/pending-config";
import { TaskProgressBanner } from "./TaskProgressBanner";
import { useTaskLog } from "@/features/tasks/api/tasks-queries";
import { usePermissions } from "@/hooks/usePermissions";
import {
  clearSaveBarClass,
  fieldInputClass,
  fieldSelectClass,
} from "./hardware/field-classes";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTranslation, Trans } from "react-i18next";
import i18n from "@/lib/i18n";

interface ContainerResourcesPanelProps {
  clusterId: string;
  ctId: string;
  ctStatus: string;
  nodeName: string;
}

function str(val: unknown): string {
  if (val == null) return "";
  if (typeof val === "string") return val;
  if (typeof val === "number" || typeof val === "boolean") return String(val);
  return JSON.stringify(val);
}

function num(val: unknown): number {
  if (val == null) return 0;
  const n = Number(val);
  return Number.isNaN(n) ? 0 : n;
}

/** The stored console, a Proxmox boolean, as "1" or "0"; "" when unset. */
function storedConsole(config: VMConfig): string {
  const val = config["console"];
  if (val == null) return "";
  return num(val) === 1 ? "1" : "0";
}

// The config once a write of `fields` has succeeded, close enough to stand in
// until a fetch completed after the write brings Proxmox's own copy, which is
// then shown whatever it holds: each key in the delete list gone, every other
// field as sent. (That copy can differ from this one: Proxmox normalises some
// values, even back to what it had, and gives a new NIC its MAC.) It has no
// digest: the write changed the file, and its new digest comes with that copy,
// so a Save built on this one is sent without a digest, not with a stale one.
function applyConfigWrite(
  config: VMConfig,
  fields: Record<string, string>,
): VMConfig {
  const deleted = new Set((fields["delete"] ?? "").split(","));
  const next: VMConfig = Object.fromEntries(
    Object.entries(config).filter(
      ([key]) => !deleted.has(key) && key !== "digest",
    ),
  );
  for (const [key, value] of Object.entries(fields)) {
    if (key !== "delete" && key !== "digest") next[key] = value;
  }
  // As Proxmox does on every write (write_pct_config): an unusedN whose
  // volume a mount point now uses, as an Attach makes it, is dropped.
  const mounted = new Set(
    Object.entries(next)
      .filter(([key]) => key === "rootfs" || MP_KEY_RE.test(key))
      .map(([, value]) => parseMountPoint(str(value)).volume),
  );
  return Object.fromEntries(
    Object.entries(next).filter(
      ([key, value]) => !(UNUSED_KEY_RE.test(key) && mounted.has(str(value))),
    ),
  );
}

// Proxmox's refusal of a write whose digest no longer matches the file
// (pve-common's assert_if_modified), as the config route passes it on.
const STALE_DIGEST = /detected modified configuration/i;

// An unused volume a Save would destroy: its config key and the volume that
// key holds.
interface VolumeToDelete {
  key: string;
  volume: string;
}

// Whether two lists name the same volumes under the same keys. Both come
// sorted by key, so equal lists match entry by entry.
function sameVolumes(
  a: readonly VolumeToDelete[],
  b: readonly VolumeToDelete[],
): boolean {
  return (
    a.length === b.length &&
    a.every((entry, i) => {
      const other = b[i];
      return (
        other !== undefined &&
        entry.key === other.key &&
        entry.volume === other.volume
      );
    })
  );
}

// ---------------------------------------------------------------------------
// Move Volume Dialog
// ---------------------------------------------------------------------------

function MoveVolumeDialog({
  clusterId,
  ctId,
  volumeKey,
  currentStorage,
  storageOptions,
}: {
  clusterId: string;
  ctId: string;
  volumeKey: string;
  currentStorage: string;
  storageOptions: string[];
}) {
  const { t } = useTranslation("vms");
  const [open, setOpen] = useState(false);
  const [targetStorage, setTargetStorage] = useState("");
  // Off by default, matching Proxmox: the source volume is kept as an unused
  // entry on the container so the move can be undone by hand.
  const [deleteOriginal, setDeleteOriginal] = useState(false);
  const [bwlimit, setBwlimit] = useState("");
  const moveMutation = useMoveContainerVolume();
  const settle = useSaveOutcome(open);
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);

  const filteredOptions = storageOptions.filter((s) => s !== currentStorage);
  const { value: bwlimitKib, invalid: bwlimitInvalid } = parseBwlimit(bwlimit);

  function handleMove() {
    if (!targetStorage || bwlimitInvalid) return;
    const focus = (data: { upid: string }) => {
      if (data.upid) {
        setFocusedTask({
          clusterId,
          upid: data.upid,
          description: t("containerResourcesPanel.moveVolumeKeyTargetStorage", {
            volumeKey,
            targetStorage,
          }),
        });
      }
    };
    const reset = () => {
      setTargetStorage("");
      setDeleteOriginal(false);
      setBwlimit("");
    };
    settle(
      moveMutation.mutateAsync({
        clusterId,
        ctId,
        volume: volumeKey,
        storage: targetStorage,
        deleteOriginal,
        bwlimitKib,
      }),
      {
        action: t("containerResourcesPanel.movingVolumeKeyToTargetStorage", {
          volumeKey,
          targetStorage,
        }),
        onSuccess: (data) => {
          focus(data);
          setOpen(false);
          reset();
        },
        // The dialog stays mounted while closed: follow the task and put the
        // form away as onSuccess would have.
        onLateSuccess: (data, now) => {
          focus(data);
          if (!now.open) reset();
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <Button
        size="sm"
        variant="outline"
        aria-label={t("containerResourcesPanel.moveVolumeKeyToAnotherStorage", {
          volumeKey,
        })}
        onClick={() => {
          setOpen(true);
        }}
      >
        {t("containerResourcesPanel.move")}
      </Button>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {t("containerResourcesPanel.moveVolumeVolumeKey", { volumeKey })}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          {currentStorage && (
            <p className="text-sm text-muted-foreground">
              <Trans
                t={t}
                i18nKey="containerResourcesPanel.currentStorageSpanCurrentStorageSpan"
                components={{
                  storage: (
                    <span className="font-mono font-medium">
                      {currentStorage}
                    </span>
                  ),
                }}
              />
            </p>
          )}
          <div className="space-y-2">
            <Label htmlFor="ct-target-storage">
              {t("containerResourcesPanel.targetStorage")}
            </Label>
            <select
              id="ct-target-storage"
              className="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring"
              value={targetStorage}
              onChange={(e) => {
                setTargetStorage(e.target.value);
              }}
            >
              <option value="">
                {t("containerResourcesPanel.selectStorage")}
              </option>
              {filteredOptions.map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </select>
          </div>
          {/* Containers have no image-format choice, so the format field is
              hidden; everything else matches the VM move dialog. */}
          <DiskMoveOptions
            idPrefix="ct-move"
            hideFormat
            bwlimit={bwlimit}
            onBwlimitChange={setBwlimit}
            deleteSource={deleteOriginal}
            onDeleteSourceChange={setDeleteOriginal}
            keptHint={t("containerResourcesPanel.theSourceVolumeIsKept")}
          />
          <Button
            onClick={handleMove}
            disabled={
              !targetStorage || bwlimitInvalid || moveMutation.isPending
            }
            className="w-full"
          >
            {moveMutation.isPending
              ? t("containerResourcesPanel.moving")
              : t("containerResourcesPanel.moveVolume")}
          </Button>
          {moveMutation.isError && (
            <p className="text-sm text-destructive">
              {moveMutation.error.message}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// Volume rows: the root disk and the mount points
// ---------------------------------------------------------------------------

/**
 * A volume's resize: the size typed, the request and the task Proxmox runs it
 * as, held by the volume's row so all outlive its fields being shut. Unlike the
 * tab's other edits it is not staged for Save: Resize sends it at once.
 */
function useVolumeResize(clusterId: string, ctId: string, disk: string) {
  const { t } = useTranslation("vms");
  const queryClient = useQueryClient();
  const [resizeSize, setResizeSize] = useState("");
  // The resize task while it runs, and after it failed, for Proxmox's error.
  const [upid, setUpid] = useState<string | null>(null);
  const [resized, setResized] = useState(false);
  // The UPID of a resize that ended well: its log is read for warnings.
  const [warnedUpid, setWarnedUpid] = useState<string | null>(null);
  const resizeMutation = useResizeContainerDisk();
  const settle = useSaveOutcome();
  return {
    size: resizeSize,
    setSize: setResizeSize,
    isPending: resizeMutation.isPending,
    resized,
    warned: warnedUpid === null ? null : { clusterId, upid: warnedUpid },
    error: resizeMutation.isError ? resizeMutation.error.message : null,
    task:
      upid === null
        ? null
        : {
            clusterId,
            upid,
            // The config holds the new size once the task has ended.
            onEnd: (ok: boolean) => {
              void queryClient.invalidateQueries({
                queryKey: containerConfigKey(clusterId, ctId),
              });
              if (ok) {
                // pve-container's resize2fs failure is a bare `warn`: the task
                // still ends OK, so the log is read after every good end.
                setWarnedUpid(upid);
                setUpid(null);
              }
            },
          },
    send: () => {
      setUpid(null);
      setResized(false);
      setWarnedUpid(null);
      settle(
        resizeMutation.mutateAsync({
          clusterId,
          ctId,
          disk,
          size: resizeSize.trim(),
        }),
        {
          action: t("containerResourcesPanel.resizingDisk", { disk }),
          onSuccess: (data) => {
            setResizeSize("");
            if (data.upid) setUpid(data.upid);
            else setResized(true);
          },
          onError: () => undefined, // shown below from the mutation's state
        },
      );
    },
  };
}

type VolumeResize = ReturnType<typeof useVolumeResize>;

/**
 * The volume move takes execute:container where the tab's edits take manage,
 * so it is offered on a read-only tab too.
 */
function useCanMoveVolume(): boolean {
  return usePermissions().hasPermission("execute", "container");
}

/** The reassign writes the target container's config too: manage, not execute. */
function useCanReassignVolume(): boolean {
  return usePermissions().hasPermission("manage", "container");
}

/** A resize that ended well: Resized, or the warnings its log holds. */
function ResizeWarnings({
  clusterId,
  upid,
}: {
  clusterId: string;
  upid: string;
}) {
  const { t } = useTranslation("vms");
  const log = useTaskLog(clusterId, upid, true);
  const warnings = (log.data ?? [])
    .map((l) => l.t)
    .filter((line) =>
      /^(WARN: )?Failed to update the container's filesystem|^WARN: /.test(
        line,
      ),
    );
  if (log.isPending) return null;
  if (warnings.length === 0) {
    return (
      <span className="text-[12.5px] text-muted-foreground">
        {t("containerResourcesPanel.resized")}
      </span>
    );
  }
  return (
    <div className="order-last basis-full text-[12.5px] text-amber-600 dark:text-amber-400">
      <p>{t("containerResourcesPanel.resizedWithWarning")}</p>
      {warnings.map((line, i) => (
        <p key={i} className="font-mono">
          {line}
        </p>
      ))}
    </div>
  );
}

/**
 * How the last resize went, on the row itself: it shows with the fields shut.
 * Its task's banner, on a line of its own under the row, says it runs and, if
 * it fails, Proxmox's error; "Resized" once it ended well.
 */
function ResizeResult({ resize }: { resize: VolumeResize }) {
  const { t } = useTranslation("vms");
  if (resize.error !== null) {
    return (
      <span className="text-[12.5px] text-destructive">{resize.error}</span>
    );
  }
  if (resize.task !== null) {
    return (
      <div className="order-last basis-full">
        <TaskProgressBanner
          clusterId={resize.task.clusterId}
          upid={resize.task.upid}
          onComplete={resize.task.onEnd}
        />
      </div>
    );
  }
  if (resize.warned !== null) {
    return (
      <ResizeWarnings
        clusterId={resize.warned.clusterId}
        upid={resize.warned.upid}
      />
    );
  }
  if (resize.resized) {
    return (
      <span className="text-[12.5px] text-muted-foreground">
        {t("containerResourcesPanel.resized")}
      </span>
    );
  }
  return null;
}

/** The resize fields, under the volume's row. */
function ResizeEditor({
  resize,
  placeholder,
  held,
}: {
  resize: VolumeResize;
  placeholder: string;
  /**
   * Other changes are staged: the config read again after a resize would
   * repopulate the tab and drop them.
   */
  held: boolean;
}) {
  const { t } = useTranslation("vms");
  return (
    <div className="flex flex-wrap items-end gap-2">
      <Field label={t("containerResourcesPanel.resizeTo")} className="w-36">
        <Input
          placeholder={placeholder}
          value={resize.size}
          onChange={(e) => {
            resize.setSize(e.target.value);
          }}
          className={fieldInputClass}
        />
      </Field>
      <Button
        size="sm"
        variant="outline"
        className="gap-1.5"
        disabled={held || !resize.size.trim() || resize.isPending}
        onClick={resize.send}
      >
        {resize.isPending && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
        {t("containerResourcesPanel.resize")}
      </Button>
      {held && (
        <p className="basis-full text-[12.5px] text-amber-700 dark:text-amber-400">
          {t("containerResourcesPanel.saveOrUndoFirst")}
        </p>
      )}
      <p className="basis-full text-[12.5px] text-muted-foreground">
        {t("containerResourcesPanel.appliesAtOnceNotOn")}
      </p>
    </div>
  );
}

/** A root disk's or mount point's Edit fields, staged in the panel. */
interface MountRowState {
  edit: MountPointEdit;
  onChange: (edit: MountPointEdit) => void;
  /** What a Save would send differs from what is stored. */
  edited: boolean;
  offers: MountPointOffers;
  quotaAllowed: boolean;
  /** Protection is on, and Proxmox refuses any change to a volume. */
  locked: boolean;
  /** The container has no ID map, so Proxmox ignores a mount point's. */
  privileged: boolean;
}

function MountFields({
  deviceKey,
  mount,
}: {
  deviceKey: string;
  mount: MountRowState;
}) {
  return (
    <ContainerMountPointFields
      deviceKey={deviceKey}
      edit={mount.edit}
      onChange={mount.onChange}
      offers={mount.offers}
      quotaAllowed={mount.quotaAllowed}
      privileged={mount.privileged}
      disabled={mount.locked}
    />
  );
}

function EditedBadge({ edited }: { edited: boolean }) {
  const { t } = useTranslation("vms");
  return edited ? (
    <PendingBadge>{t("containerResourcesPanel.edited")}</PendingBadge>
  ) : null;
}

function RootFSRow({
  config,
  clusterId,
  ctId,
  storageOptions,
  mount,
  resizeHeld,
}: {
  config: VMConfig;
  clusterId: string;
  ctId: string;
  storageOptions: string[];
  mount: MountRowState;
  resizeHeld: boolean;
}) {
  const { t } = useTranslation("vms");
  const readOnly = use(RowsReadOnlyContext);
  const raw = str(config["rootfs"]);
  const kv = parseKVString(raw);
  const volume = raw.split(",")[0] ?? "";
  const currentStorage = volume.split(":")[0] ?? "";
  const currentSize = kv.get("size") ?? "";
  const [open, setOpen] = useState(false);
  const resize = useVolumeResize(clusterId, ctId, "rootfs");
  const canMove = useCanMoveVolume();

  return (
    <DeviceRow
      name="rootfs"
      icon={HardDrive}
      title={t("containerResourcesPanel.rootDisk")}
      marker={
        <>
          <EditedBadge edited={mount.edited} />
          <ResizeResult resize={resize} />
        </>
      }
      summary={
        <>
          <span>{currentSize || "--"}</span>
          {currentStorage && (
            <span>
              {t("containerResourcesPanel.onCurrentStorage", {
                currentStorage,
              })}
            </span>
          )}
          <span className="break-all font-mono">{volume || "--"}</span>
        </>
      }
      open={open}
      onToggle={() => {
        setOpen((was) => !was);
      }}
      ownActions={
        // move_volume refuses a protected container's volumes.
        canMove && !mount.locked ? (
          <MoveVolumeDialog
            clusterId={clusterId}
            ctId={ctId}
            volumeKey="rootfs"
            currentStorage={currentStorage}
            storageOptions={storageOptions}
          />
        ) : undefined
      }
      editor={
        <>
          <MountFields deviceKey="rootfs" mount={mount} />
          {!readOnly && (
            <ResizeEditor
              resize={resize}
              placeholder="e.g. 32G"
              held={resizeHeld}
            />
          )}
        </>
      }
    />
  );
}

function MountPointRow({
  deviceKey,
  mp,
  clusterId,
  ctId,
  storageOptions,
  mount,
  detached,
  onDetach,
  onUndoDetach,
  digest,
  running,
  resizeHeld,
}: {
  deviceKey: string;
  mp: CTMountPoint;
  clusterId: string;
  ctId: string;
  storageOptions: string[];
  mount: MountRowState;
  /** Staged to come off on Save: a volume detached, any other removed. */
  detached: boolean;
  onDetach: () => void;
  onUndoDetach: () => void;
  /** The digest of the config the rows were drawn from. */
  digest: string;
  running: boolean;
  resizeHeld: boolean;
}) {
  const { t } = useTranslation("vms");
  const readOnly = use(RowsReadOnlyContext);
  const currentStorage = mp.volume.split(":")[0] ?? "";
  const [open, setOpen] = useState(false);
  // Only a volume with a size can be resized: a bind or device mount has none.
  const resizable = mp.size !== "";
  const resize = useVolumeResize(clusterId, ctId, deviceKey);
  const canMove = useCanMoveVolume();
  const canReassign = useCanReassignVolume();
  // check_ct_modify_config_perm (src/PVE/LXC.pm) lets only root@pam set a
  // bind or device mount, and Nexara connects with an API token.
  const isVolume = mp.type === "volume";
  // A new volume a Save sent, "store01:8", until Proxmox's copy names the
  // one it allocated: sent again, it would allocate another.
  const waiting = isVolume && isNewVolume(mp.volume);
  const editable = isVolume && !waiting;

  if (detached) {
    return (
      <DeviceRow
        name={deviceKey}
        icon={FolderOpen}
        title={t("containerResourcesPanel.mountPoint")}
        struck
        marker={
          <PendingBadge>
            {isVolume
              ? t("containerResourcesPanel.detachedOnSave")
              : t("containerResourcesPanel.markedForRemoval")}
          </PendingBadge>
        }
        summary={
          isVolume ? (
            <>
              <span>{t("containerResourcesPanel.itsVolumeStaysUnused")}</span>
              {running && (
                <span>{t("containerResourcesPanel.detachesOnNextStart")}</span>
              )}
            </>
          ) : undefined
        }
        actions={
          <Button
            variant="ghost"
            size="sm"
            className="h-7 px-2"
            onClick={onUndoDetach}
          >
            {t("containerResourcesPanel.undo")}
          </Button>
        }
      />
    );
  }

  return (
    <DeviceRow
      name={deviceKey}
      icon={FolderOpen}
      title={t("containerResourcesPanel.mountPoint")}
      marker={
        <>
          <EditedBadge edited={mount.edited} />
          <ResizeResult resize={resize} />
        </>
      }
      summary={
        <>
          <span className="break-all font-mono">{mp.path}</span>
          <span>{mp.size || "--"}</span>
          <span className="break-all font-mono">{mp.volume}</span>
          {isBackedUp(deviceKey, mp) && (
            <span>{t("containerResourcesPanel.inBackups")}</span>
          )}
          {mp.ro && <span>{t("containerResourcesPanel.readOnly")}</span>}
          {mp.quota && <span>{t("containerResourcesPanel.quota")}</span>}
          {!isVolume && (
            <span>{t("containerResourcesPanel.onlyRootPamCanChangeIt")}</span>
          )}
          {waiting && (
            <span>{t("containerResourcesPanel.waitingForTheVolume")}</span>
          )}
        </>
      }
      open={open}
      onToggle={
        editable
          ? () => {
              setOpen((was) => !was);
            }
          : undefined
      }
      actions={
        mount.locked || waiting ? undefined : isVolume ? (
          <IconAction
            label={t("containerResourcesPanel.detachDeviceKey", { deviceKey })}
            icon={Unplug}
            onClick={onDetach}
          />
        ) : (
          <RemoveMountButton deviceKey={deviceKey} onRemove={onDetach} />
        )
      }
      ownActions={
        editable && !mount.locked && (canMove || canReassign) ? (
          <>
            {canMove && (
              <MoveVolumeDialog
                clusterId={clusterId}
                ctId={ctId}
                volumeKey={deviceKey}
                currentStorage={currentStorage}
                storageOptions={storageOptions}
              />
            )}
            {canReassign && (
              <ReassignDialog
                kind="ct"
                clusterId={clusterId}
                guestId={ctId}
                diskKey={deviceKey}
                digest={digest}
              />
            )}
          </>
        ) : undefined
      }
      editor={
        editable ? (
          <>
            <MountFields deviceKey={deviceKey} mount={mount} />
            {resizable && !readOnly && (
              <ResizeEditor
                resize={resize}
                placeholder="e.g. 16G"
                held={resizeHeld}
              />
            )}
          </>
        ) : undefined
      }
    />
  );
}

// ---------------------------------------------------------------------------
// NIC rows
// ---------------------------------------------------------------------------

/**
 * A NIC in a few words, as its row reads while the fields are closed. While
 * the container runs, `live` holds the addresses it has, in place of the
 * configured ones, as Proxmox's Network tab shows them.
 */
function NICSummary({
  nic,
  live,
}: {
  nic: CTNetEdit;
  live?: LiveAddress[] | undefined;
}) {
  const { t } = useTranslation("vms");
  return (
    <>
      <span>{nic.name || t("containerResourcesPanel.noName")}</span>
      <span>
        {nic.bridge
          ? t("containerResourcesPanel.onBridge", { bridge: nic.bridge })
          : t("containerResourcesPanel.noBridge")}
      </span>
      {live?.map(({ cidr, dynamic }) => (
        <span key={cidr} className="break-all font-mono">
          {dynamic
            ? t("containerResourcesPanel.addressDynamic", { address: cidr })
            : cidr}
        </span>
      ))}
      {live === undefined && nic.ip && (
        <span>
          {nic.ip === "dhcp" ? t("containerResourcesPanel.dhcp") : nic.ip}
        </span>
      )}
      {live === undefined && nic.ip6 && (
        <span>{t("containerResourcesPanel.iPv6Ip6", { ip6: nic.ip6 })}</span>
      )}
      {nic.tag && (
        <span>{t("containerResourcesPanel.vlanTag", { tag: nic.tag })}</span>
      )}
      {nic.hwaddr && <span className="font-mono">{nic.hwaddr}</span>}
      {nic.firewall && <span>{t("containerResourcesPanel.firewallOn")}</span>}
    </>
  );
}

function NICFields({
  nic,
  onChange,
  bridges,
  macPending = false,
  hostManagedOffered,
}: {
  nic: CTNetEdit;
  onChange: (updated: CTNetEdit) => void;
  bridges: string[];
  /** Whether to show Host-managed (offersHostManaged). */
  hostManagedOffered: boolean;
  /**
   * A NIC that a Save just created, or rewrote, without a MAC, shown from
   * what that Save sent until Proxmox's own copy arrives with the MAC it gave
   * it. It is read only until then: pve-container's parse_lxc_network
   * (src/PVE/LXC/Config.pm) gives a value with no hwaddr a new random one,
   * so sent again without it the NIC would change its MAC.
   */
  macPending?: boolean;
}) {
  const { t } = useTranslation("vms");
  const mac = checkMacAddress(nic.hwaddr);
  // Saved without one, a NIC gets a new random MAC (parse_lxc_network).
  const macCleared = nic.order.includes("hwaddr") && nic.hwaddr === "";
  return (
    <fieldset disabled={macPending} className="min-w-0 space-y-3">
      <FieldGrid>
        <Field label={t("containerResourcesPanel.name")}>
          <Input
            value={nic.name}
            onChange={(e) => {
              onChange({ ...nic, name: e.target.value });
            }}
            placeholder="eth0"
            className={fieldInputClass}
          />
        </Field>
        <Field
          label={t("containerResourcesPanel.macAddress")}
          note={
            !mac.ok ? (
              <p className="mt-1 text-[12.5px] text-destructive">{mac.error}</p>
            ) : (
              macCleared && (
                <p className="mt-1 text-[12.5px] text-amber-700 dark:text-amber-400">
                  {t("containerResourcesPanel.proxmoxAssignsANewMAC")}
                </p>
              )
            )
          }
        >
          <Input
            value={nic.hwaddr}
            onChange={(e) => {
              onChange({ ...nic, hwaddr: e.target.value.trim() });
            }}
            placeholder="auto"
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.bridge")}>
          <select
            className={fieldSelectClass}
            value={nic.bridge}
            onChange={(e) => {
              onChange({ ...nic, bridge: e.target.value });
            }}
          >
            <option value="">—</option>
            {bridges.map((b) => (
              <option key={b} value={b}>
                {b}
              </option>
            ))}
            {nic.bridge && !bridges.includes(nic.bridge) && (
              <option value={nic.bridge}>{nic.bridge}</option>
            )}
          </select>
        </Field>
        <Field label={t("containerResourcesPanel.iPv4CIDROrDHCP")}>
          <Input
            value={nic.ip}
            onChange={(e) => {
              onChange({ ...nic, ip: e.target.value });
            }}
            placeholder={t("containerResourcesPanel.dhcpOr19202")}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.iPv4Gateway")}>
          <Input
            value={nic.gw}
            onChange={(e) => {
              onChange({ ...nic, gw: e.target.value });
            }}
            placeholder="192.0.2.1"
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.iPv6CIDROrDHCP")}>
          <Input
            value={nic.ip6}
            onChange={(e) => {
              onChange({ ...nic, ip6: e.target.value });
            }}
            placeholder={t("containerResourcesPanel.autoDhcpOr2001Db8")}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.iPv6Gateway")}>
          <Input
            value={nic.gw6}
            onChange={(e) => {
              onChange({ ...nic, gw6: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.vlanTag2")}>
          <Input
            type="number"
            min={1}
            max={4094}
            value={nic.tag}
            onChange={(e) => {
              onChange({ ...nic, tag: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.rateLimitMBS")}>
          <Input
            type="number"
            min={0}
            step={0.1}
            value={nic.rate}
            onChange={(e) => {
              onChange({ ...nic, rate: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.mtu")}>
          <Input
            type="number"
            min={68}
            max={65535}
            value={nic.mtu}
            onChange={(e) => {
              onChange({ ...nic, mtu: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
      </FieldGrid>
      <Checks>
        <Check
          label={t("containerResourcesPanel.firewall")}
          checked={nic.firewall}
          onCheckedChange={(v) => {
            onChange({ ...nic, firewall: v === true });
          }}
        />
        <Check
          label={t("containerResourcesPanel.disconnect")}
          checked={nic.linkDown}
          onCheckedChange={(v) => {
            onChange({ ...nic, linkDown: v === true });
          }}
        />
        {hostManagedOffered && (
          <Check
            label={t("containerResourcesPanel.hostManaged")}
            checked={nic.hostManaged}
            onCheckedChange={(v) => {
              onChange({ ...nic, hostManaged: v === true });
            }}
          />
        )}
      </Checks>
      {nicProblem(nic) === "slaac" && (
        <p className="text-[12.5px] text-destructive">
          {t("containerResourcesPanel.hostManagedSlaacRefused")}
        </p>
      )}
    </fieldset>
  );
}

// ---------------------------------------------------------------------------
// Main panel
// ---------------------------------------------------------------------------

const NET_KEY_RE = /^net(\d+)$/;
const MP_KEY_RE = /^mp(\d+)$/;
// Volumes still owned by the container but not mounted anywhere — what a
// move-volume without "delete source" leaves behind.
const UNUSED_KEY_RE = /^unused(\d+)$/;
// Host devices passed through (pve-container's devN), which only root@pam may
// set: shown, never sent.
const DEV_KEY_RE = /^dev(\d+)$/;

// The fields a Save deletes when they are cleared. pve-container refuses an
// empty value for most (a type or format check: integer, number, boolean,
// enum, dns-name, pve-startup-order, entrypoint's pattern), and the whole
// write with it; features, nameserver, searchdomain and tags it takes empty
// (verify_nameserver_list, verify_searchdomain_list and get_unique_tags join
// an empty list to ""), but stores as sent and reads back as " ". Absent, each
// reads as unset (src/PVE/LXC.pm, src/PVE/LXC/Config.pm): all of the host's
// cores, no CPU limit, the cgroup's default CPU weight, no swap
// (`$conf->{swap} // 0`; deleting it hotplugs 0), the hostname CT<vmid>, no
// startup order, no features, the host's DNS settings, no tags, /dev/console
// attached, 2 TTYs, console mode tty, /sbin/init as init, no environment
// (EnvEdit.js sends delete=env). Memory is not one: update_pct_config refuses
// to delete it, so a Save waits until it has a value.
const DELETED_WHEN_CLEARED = new Set([
  "cores",
  "cpulimit",
  "cpuunits",
  "swap",
  "hostname",
  "nameserver",
  "searchdomain",
  "startup",
  "features",
  "tags",
  "console",
  "tty",
  "cmode",
  "entrypoint",
  "env",
]);

/**
 * Whether to offer a container's entrypoint and environment, as Proxmox's
 * Options do from pve-manager 9.0.16 on the node
 * (PVE_NODE_FEATURES.CT_ENTRYPOINT_ENV): when the node has it, when its
 * version is not known, or when either key is stored.
 */
function offersOnNode(nodePveVersion: string, stored: boolean): boolean {
  const version = nodePVEVersion(nodePveVersion);
  return (
    stored ||
    !isPVEVersionKnown(version) ||
    isPVEAtLeast(version, PVE_NODE_FEATURES.CT_ENTRYPOINT_ENV)
  );
}

/** A setting Proxmox's Options show without an editor: read, never sent. */
function ReadOnlyField({
  label,
  value,
  rootOnly = false,
  className,
}: {
  label: string;
  value: string;
  /** Hookscript and devN: check_ct_modify_config_perm refuses a token. */
  rootOnly?: boolean;
  className?: string;
}) {
  const { t } = useTranslation("vms");
  return (
    <Field
      label={label}
      className={className ?? ""}
      note={
        rootOnly && (
          <p className="mt-1 text-[12.5px] text-muted-foreground">
            {t("containerResourcesPanel.onlyRootPamCanChangeIt")}
          </p>
        )
      }
    >
      <Input readOnly value={value} className={fieldInputClass} />
    </Field>
  );
}

// Proxmox's Console mode, whose Default deletes the key (lxc/Options.js).
const consoleModes = [
  {
    value: "",
    get label() {
      return i18n.t("vms:containerResourcesPanel.consoleModeDefault");
    },
  },
  {
    value: "tty",
    get label() {
      return i18n.t("vms:containerResourcesPanel.tty");
    },
  },
  {
    value: "console",
    get label() {
      return i18n.t("vms:containerResourcesPanel.console");
    },
  },
  {
    value: "shell",
    get label() {
      return i18n.t("vms:containerResourcesPanel.shell");
    },
  },
] as const;

/** One variable of the environment editor, with the id its row is keyed on. */
interface EnvRow extends EnvVariable {
  id: number;
}

// A successful Save's result, laid over the fetched copy it was built on; the
// component says when it stands.
interface AfterSave {
  over: VMConfig;
  config: VMConfig;
  at: number;
}

// The config the panel stands on: an afterSave while it still stands, else
// the fetched copy, which was fetched at `updatedAt`.
function currentConfig(
  fetched: VMConfig | undefined,
  updatedAt: number,
  afterSave: AfterSave | null,
): VMConfig | undefined {
  return afterSave !== null &&
    afterSave.over === fetched &&
    updatedAt <= afterSave.at
    ? afterSave.config
    : fetched;
}

// What a config write of `fields` would destroy: the unusedN keys in its
// delete list, each with the volume it holds in `config`, sorted by key as the
// Unused Volumes section is. Read from the request itself, not from
// deleteVolumes or unusedVolumes, so it cannot differ from what is sent.
function volumesIn(
  fields: Record<string, string>,
  config: VMConfig | undefined,
): VolumeToDelete[] {
  return (fields["delete"] ?? "")
    .split(",")
    .filter((key) => UNUSED_KEY_RE.test(key))
    .sort((a, b) => a.localeCompare(b))
    .map((key) => ({ key, volume: str(config?.[key]) }));
}

// Every other key a config write of `fields` sets or deletes: all but the
// unusedN deletes, which volumesIn has.
function keysBesidesVolumes(fields: Record<string, string>): string[] {
  return [
    ...Object.keys(fields).filter((key) => key !== "delete"),
    ...(fields["delete"] ?? "")
      .split(",")
      .filter((key) => key !== "" && !UNUSED_KEY_RE.test(key)),
  ];
}

/**
 * A role without manage:container, which the config route takes, sees the tab
 * read-only.
 */
export function ContainerResourcesPanel(props: ContainerResourcesPanelProps) {
  const { hasPermission } = usePermissions();
  return (
    <RowsReadOnlyContext value={!hasPermission("manage", "container")}>
      <ContainerResourcesPanelBody {...props} />
    </RowsReadOnlyContext>
  );
}

function ContainerResourcesPanelBody({
  clusterId,
  ctId,
  ctStatus,
  nodeName,
}: ContainerResourcesPanelProps) {
  const { t } = useTranslation("vms");
  const readOnly = use(RowsReadOnlyContext);
  const {
    data: fetchedConfig,
    dataUpdatedAt,
    isLoading,
    error,
  } = useContainerConfig(clusterId, ctId);

  // After a successful Save: the config as it now stands, laid over the
  // fetched copy that Save was built on until a fetch completes after the
  // write. Without it, until the refetch lands everything sent stays staged
  // behind an enabled Save, and a deleted volume is still listed, and Save
  // would offer to delete it again, when its key may by then name another
  // volume (pve-guest-common's add_unused_volume reuses the lowest free
  // unusedN). Nothing is written to the query cache, so a fetch that lands
  // first is never overwritten.
  //
  // Either of two things drops it. A fetch bringing other data is a new
  // object, so `over` no longer matches. A fetch bringing the same data keeps
  // the object (TanStack's structural sharing), as it does when Proxmox
  // normalises a sent value back to what it stored (pve-guest-common's
  // get_unique_tags sorts and lowercases tags), so its dataUpdatedAt, later
  // than `at`, is the only sign it landed. A fetch that completed before
  // `at`, while the Save was out, may predate the write and leaves it in
  // place. One completing in the same millisecond as `at` counts as before
  // it: holding the overlay too long only shows the values as sent, where
  // dropping it too soon could list a deleted volume again.
  const [afterSave, setAfterSave] = useState<AfterSave | null>(null);
  const config = currentConfig(fetchedConfig, dataUpdatedAt, afterSave);
  const canReassign = useCanReassignVolume();
  const setConfigMutation = useSetResourceConfig(true);
  const settle = useSaveOutcome();
  const settleRevert = useSaveOutcome();
  const queryClient = useQueryClient();
  // What Proxmox has queued for the container's next start. The config read,
  // with the queue applied, stays what the fields edit; the notes mark it.
  const { data: queuedRows } = useContainerPending(
    clusterId,
    ctId,
    str(fetchedConfig?.["digest"]),
    fetchedConfig !== undefined,
  );
  const queued = useMemo(() => pendingChanges(queuedRows), [queuedRows]);
  const revertMutation = useRevertContainerConfig();
  const [revertAsked, setRevertAsked] = useState<
    readonly PendingChange[] | null
  >(null);
  // useContainerConfig's key, so saveChanges can read the newest copy at the
  // moment it checks.
  const configKey = containerConfigKey(clusterId, ctId);
  const { data: bridges } = useNodeBridges(clusterId, nodeName);
  const interfaces = useContainerInterfaces(
    clusterId,
    ctId,
    ctStatus.toLowerCase() === "running",
  );
  const { data: storageList } = useClusterStorage(clusterId);
  const { data: nodes } = useClusterNodes(clusterId);
  // Where a container volume may go, for Move and Add mount point: a store
  // with rootdir content this node can use. Proxmox refuses one without it
  // ("does not allow content type 'rootdir'").
  const storageOptions = useMemo(
    () =>
      filterStorageByContent(storageList, "ct-vol", nodes, nodeName).map(
        (s) => s.storage,
      ),
    [storageList, nodes, nodeName],
  );
  const bridgeList = useMemo(
    () => (bridges ?? []).map((b) => b.iface).sort(),
    [bridges],
  );

  // --- Local form state ---
  const [cores, setCores] = useState("1");
  const [cpulimit, setCpulimit] = useState("");
  const [cpuunits, setCpuunits] = useState("1024");
  const [memory, setMemory] = useState("512");
  const [swap, setSwap] = useState("512");
  const [hostname, setHostname] = useState("");
  const [nameserver, setNameserver] = useState("");
  const [searchdomain, setSearchdomain] = useState("");
  const [onboot, setOnboot] = useState(false);
  const [protection, setProtection] = useState(false);
  // Unset, as Proxmox runs them: /dev/console attached, and ("") 2 TTYs, tty
  // mode and /sbin/init.
  const [consoleOn, setConsoleOn] = useState(true);
  const [tty, setTty] = useState("");
  const [cmode, setCmode] = useState("");
  const [entrypoint, setEntrypoint] = useState("");
  // The environment's variables, each with an id for its row; none while the
  // read masks it (envHidden), which is never parsed into them.
  const [envRows, setEnvRows] = useState<EnvRow[]>([]);
  const [envHidden, setEnvHidden] = useState(false);
  const envRowId = useRef(0);
  const [startup, setStartup] = useState<ParsedStartup>({
    order: "",
    up: "",
    down: "",
  });
  const [features, setFeatures] = useState<CTFeatures>({
    nesting: false,
    fuse: false,
    keyctl: false,
    mknod: false,
    mount: "",
  });
  const [description, setDescription] = useState("");
  const [tags, setTags] = useState("");

  // Multi-NIC state
  const [nics, setNics] = useState<Map<string, CTNetEdit>>(new Map());

  // Pending new NICs to add
  const [pendingNics, setPendingNics] = useState<Map<string, CTNetEdit>>(
    new Map(),
  );

  // NICs to delete
  const [deleteNics, setDeleteNics] = useState<Set<string>>(new Set());

  // Unused volumes to delete
  const [deleteVolumes, setDeleteVolumes] = useState<Set<string>>(new Set());

  // The root disk's and each mount point's Edit fields, and the mount points
  // staged to come off: a volume detached (Proxmox keeps it as an unusedN),
  // a bind or device mount removed.
  const [mountEdits, setMountEdits] = useState<Map<string, MountPointEdit>>(
    new Map(),
  );
  const [detachMounts, setDetachMounts] = useState<Set<string>>(new Set());
  // Mount points a Save adds: new volumes, and unused volumes attached.
  const [newMounts, setNewMounts] = useState<NewMount[]>([]);
  const newMountId = useRef(0);

  // A Save that would delete them, waiting on its confirmation: whether that
  // is open, the volumes it lists, whether it is asking again because they
  // changed, and whether it refused to save because the configuration
  // changed under it. The list is a snapshot of what the Save would destroy,
  // taken when it opened, and it is what Delete and Save confirms. It is
  // kept while the dialog animates closed.
  const [confirmation, setConfirmation] = useState<{
    open: boolean;
    volumes: readonly VolumeToDelete[];
    changed: boolean;
    blocked: boolean;
  }>({ open: false, volumes: [], changed: false, blocked: false });

  // Said beside Save when a Save sent nothing and there was no dialog left
  // to say it in.
  const [saveNotice, setSaveNotice] = useState<string | null>(null);

  // Which NIC rows have their fields open. Display only: closing a row keeps
  // what was typed.
  const [openRows, setOpenRows] = useState<Set<string>>(new Set());

  // Where focus goes when that confirmation closes and Save, which opened it,
  // cannot take it back: after a successful Save it is disabled, having
  // nothing left to send. The bar says "Saved", or why not.
  const saveBarRef = useRef<HTMLDivElement>(null);

  // The notice a Delete and Save that sent nothing leaves in the dialog, and
  // the number of such stops. Each stop moves focus to the notice, not to a
  // button, so a held Enter neither confirms a list that has only just
  // appeared nor cancels, which reloads the panel. It goes by the count, not
  // by whether the notice is shown: a second stop finds it shown already,
  // with focus perhaps back on Delete and Save. The count is also its key,
  // so each stop mounts it afresh and a screen reader announces it again,
  // even in the same words.
  const noticeRef = useRef<HTMLParagraphElement>(null);
  const noticeShown = confirmation.changed || confirmation.blocked;
  const [stops, setStops] = useState(0);
  useLayoutEffect(() => {
    if (stops > 0) noticeRef.current?.focus();
  }, [stops]);

  // Saves sent, and saves a render has seen settle. While they differ a Save
  // is in flight and saveChanges sends nothing. isPending cannot stand in for
  // this: a render sees it only after TanStack's notification tick, so a
  // second call before then would still read it false and send again. Nor
  // can a Save's own settling end it: the render TanStack then gives
  // re-enables Save and Delete and Save while the afterSave it set waits for
  // the next render, so the staging and edits just sent are still there to
  // send again. So settling (on the mutation's own promise, see saveChanges)
  // bumps savesSettled, and the effect copies it once a render has it. React
  // also runs the effect when a hidden panel (<Activity>) shows again, which
  // copies only what has settled, so a Save still out stays in flight.
  const savesSent = useRef(0);
  const savesSeenSettled = useRef(0);
  const [savesSettled, setSavesSettled] = useState(0);
  useEffect(() => {
    savesSeenSettled.current = savesSettled;
  }, [savesSettled]);

  // Track original values for change detection
  const [origFields, setOrigFields] = useState<Record<string, string>>({});

  // The config the fields and the staging were last populated from, and the
  // one this render's fields were: the populate effect below moves the ref
  // after the render that brings a new config, so for that render the two
  // differ.
  const populatedFrom = useRef<VMConfig | undefined>(undefined);
  const populatedAtRender = populatedFrom.current;
  // A config that arrived while the confirmation is open, waiting on it.
  // Cancel then reloads the panel, so the dialog says so.
  const configChangedUnder = confirmation.open && config !== populatedAtRender;

  // Populate form from fetched config. One that arrives while the
  // confirmation is open waits until it closes, so the staging it confirms
  // stays put. Everything the Save sends is still built on the config it was
  // populated from, though, so saveChanges checks each key the request
  // writes or deletes against the newest config before it sends.
  useEffect(() => {
    if (!config || confirmation.open || config === populatedFrom.current) {
      return;
    }
    populatedFrom.current = config;

    // Absent, each reads as Proxmox runs it (DELETED_WHEN_CLEARED): no number
    // for cores or cpuunits, 512 MiB of memory (`|| 512`) and no swap.
    setCores(str(config["cores"]));
    setCpulimit(str(config["cpulimit"]));
    setCpuunits(str(config["cpuunits"]));
    setMemory(str(config["memory"]) || "512");
    setSwap(str(config["swap"]) || "0");
    setHostname(str(config["hostname"]));
    setNameserver(str(config["nameserver"]));
    setSearchdomain(str(config["searchdomain"]));
    setOnboot(num(config["onboot"]) === 1);
    setProtection(num(config["protection"]) === 1);
    setConsoleOn(storedConsole(config) !== "0");
    setTty(str(config["tty"]));
    setCmode(str(config["cmode"]));
    setEntrypoint(str(config["entrypoint"]));
    const env = str(config["env"]);
    const hidden = isMaskedEnv(env);
    setEnvHidden(hidden);
    setEnvRows(
      hidden
        ? []
        : parseEnv(env).map((v) => ({ ...v, id: ++envRowId.current })),
    );
    setStartup(parseStartup(str(config["startup"])));
    setFeatures(parseFeatures(str(config["features"])));
    setDescription(str(config["description"]));
    setTags(str(config["tags"]));

    // Parse NICs
    const nicMap = new Map<string, CTNetEdit>();
    for (const key of Object.keys(config)) {
      if (NET_KEY_RE.test(key)) {
        nicMap.set(key, parseCTNet(str(config[key])));
      }
    }
    setNics(nicMap);
    setPendingNics(new Map());
    setDeleteNics(new Set());
    setDeleteVolumes(new Set());
    const mountMap = new Map<string, MountPointEdit>();
    for (const key of Object.keys(config)) {
      if (key === "rootfs" || MP_KEY_RE.test(key)) {
        mountMap.set(key, readMountPointEdit(str(config[key])));
      }
    }
    setMountEdits(mountMap);
    setDetachMounts(new Set());
    setNewMounts([]);

    // Build original field snapshot
    const orig: Record<string, string> = {};
    orig["cores"] = str(config["cores"]);
    orig["cpulimit"] = str(config["cpulimit"]);
    orig["cpuunits"] = str(config["cpuunits"]);
    orig["memory"] = str(config["memory"]) || "512";
    orig["swap"] = str(config["swap"]) || "0";
    orig["hostname"] = str(config["hostname"]);
    orig["nameserver"] = str(config["nameserver"]);
    orig["searchdomain"] = str(config["searchdomain"]);
    orig["onboot"] = num(config["onboot"]) === 1 ? "1" : "0";
    orig["protection"] = num(config["protection"]) === 1 ? "1" : "0";
    orig["console"] = storedConsole(config);
    orig["tty"] = str(config["tty"]);
    orig["cmode"] = str(config["cmode"]);
    orig["entrypoint"] = str(config["entrypoint"]);
    // Masked, it is no value to compare or send.
    if (!hidden) orig["env"] = env;
    orig["startup"] = str(config["startup"]);
    orig["features"] = str(config["features"]);
    orig["description"] = str(config["description"]);
    orig["tags"] = str(config["tags"]);
    for (const key of Object.keys(config)) {
      if (NET_KEY_RE.test(key) || key === "rootfs" || MP_KEY_RE.test(key)) {
        orig[key] = str(config[key]);
      }
    }
    setOrigFields(orig);
  }, [config, confirmation.open]);

  // Where Proxmox's editor turns quota off (MPEdit.js): on ZFS, in an
  // unprivileged container and on a bind mount. The box resets there and is
  // not sent, so the mount point that editor saves loses a quota set some
  // other way. Only that one: one a Save leaves alone keeps what is stored.
  const quotaOff = useCallback(
    (volume: string) => {
      const type =
        storageList?.find((s) => s.storage === volume.split(":")[0])?.type ??
        "";
      return (
        num(config?.["unprivileged"]) === 1 ||
        parseMountPoint(volume).type === "bind" ||
        type === "zfs" ||
        type === "zfspool"
      );
    },
    [config, storageList],
  );
  const withQuotaReset = useCallback(
    (edit: MountPointEdit, volume: string): MountPointEdit =>
      edit.quota && quotaOff(volume) ? { ...edit, quota: false } : edit,
    [quotaOff],
  );

  // Build current fields for diff
  const currentFields = useMemo(() => {
    const f: Record<string, string> = {};
    f["cores"] = cores;
    f["cpulimit"] = cpulimit;
    f["cpuunits"] = cpuunits;
    f["memory"] = memory;
    f["swap"] = swap;
    f["hostname"] = hostname;
    f["nameserver"] = nameserver;
    f["searchdomain"] = searchdomain;
    f["onboot"] = onboot ? "1" : "0";
    f["protection"] = protection ? "1" : "0";
    // As Proxmox's checkbox sends it (deleteDefaultValue): unticked writes 0,
    // and ticked deletes a stored 0 and leaves any other value as it is.
    const storedConsoleValue = origFields["console"] ?? "";
    f["console"] = consoleOn
      ? storedConsoleValue === "0"
        ? ""
        : storedConsoleValue
      : "0";
    f["tty"] = tty;
    f["cmode"] = cmode;
    f["entrypoint"] = entrypoint;
    if (!envHidden) {
      // Untouched, the stored string, which buildEnv may spell otherwise.
      const storedEnv = origFields["env"] ?? "";
      const builtEnv = buildEnv(envRows);
      f["env"] =
        builtEnv === buildEnv(parseEnv(storedEnv)) ? storedEnv : builtEnv;
    }
    // Rebuilt on the value it was read from, as features is: a bare order
    // stays, and an untouched startup is the stored string.
    f["startup"] = buildStartup(startup, origFields["startup"] ?? "");
    // Rebuilt on the value it was read from, so an untouched one is the
    // stored string, in its order, keys this form has no field for included.
    f["features"] = buildFeatures(features, origFields["features"] ?? "");
    f["description"] = description;
    f["tags"] = tags;
    for (const [key, nic] of nics) {
      if (!deleteNics.has(key)) {
        f[key] = buildCTNet(nic);
      }
    }
    for (const [key, nic] of pendingNics) {
      f[key] = buildCTNet(nic);
    }
    // Rebuilt on the value it was read from: an untouched one is the stored
    // string, and an edit changes only the keys its fields set.
    for (const [key, edit] of mountEdits) {
      if (!detachMounts.has(key)) {
        const base = origFields[key] ?? "";
        const volume = parseMountPoint(base).volume;
        f[key] =
          buildMountPoint(edit, base) === base
            ? base
            : buildMountPoint(withQuotaReset(edit, volume), base);
      }
    }
    for (const mount of newMounts) {
      const edit = withQuotaReset(mount.edit, newMountBase(mount));
      f[mount.key] = newMountValue({ ...mount, edit });
    }
    return f;
  }, [
    cores,
    cpulimit,
    cpuunits,
    memory,
    swap,
    hostname,
    nameserver,
    searchdomain,
    onboot,
    protection,
    consoleOn,
    tty,
    cmode,
    entrypoint,
    envRows,
    envHidden,
    startup,
    features,
    origFields,
    description,
    tags,
    nics,
    pendingNics,
    deleteNics,
    mountEdits,
    detachMounts,
    newMounts,
    withQuotaReset,
  ]);

  // Detect changes
  const changedFields = useMemo(() => {
    const diff: Record<string, string> = {};
    const deletes: string[] = [];
    for (const [key, val] of Object.entries(currentFields)) {
      if (val === (origFields[key] ?? "")) continue;
      if (val === "" && DELETED_WHEN_CLEARED.has(key)) deletes.push(key);
      else diff[key] = val;
    }
    // Handle deletions
    for (const key of deleteNics) {
      deletes.push(key);
    }
    for (const key of detachMounts) {
      deletes.push(key);
    }
    for (const key of deleteVolumes) {
      deletes.push(key);
    }
    if (deletes.length > 0) {
      diff["delete"] = deletes.join(",");
    }
    return diff;
  }, [currentFields, origFields, deleteNics, detachMounts, deleteVolumes]);

  const hasChanges = Object.keys(changedFields).length > 0;
  // Proxmox can neither take an empty memory nor delete it.
  const memoryMissing = memory === "";
  // A mount point the Save writes with a path or an idmap Proxmox would
  // refuse, or a new volume with no storage or a size its Add refuses.
  const mountHeld =
    Object.entries(changedFields).some(
      ([key, value]) =>
        (MP_KEY_RE.test(key) &&
          mountPathProblem(readMountPointEdit(value).path) !== null) ||
        ((key === "rootfs" || MP_KEY_RE.test(key)) &&
          idmapRefused(readMountPointEdit(value).idmap)),
    ) ||
    newMounts.some(
      ({ from }) =>
        "storage" in from &&
        (from.storage === "" || newVolumeSizeRefused(from.size)),
    );
  // A NIC the Save writes with a value Proxmox refuses (nicProblem).
  const nicHeld = Object.entries(changedFields).some(
    ([key, value]) =>
      NET_KEY_RE.test(key) && nicProblem(parseCTNet(value)) !== null,
  );
  // Variables edited into a form Proxmox refuses (envProblem). A stored
  // environment left as it is never holds a Save.
  const envProblemNow = envHidden ? null : envProblem(envRows);
  const envHeld =
    envProblemNow !== null &&
    !sameVariables(envRows, parseEnv(origFields["env"] ?? ""));
  const saveHeld = memoryMissing || mountHeld || nicHeld || envHeld;
  const isRunning = ctStatus.toLowerCase() === "running";

  // Mount points (read-only display + resize)
  const mountPoints = useMemo(() => {
    if (!config) return [];
    const mps: { key: string; mp: CTMountPoint }[] = [];
    for (const key of Object.keys(config)) {
      if (MP_KEY_RE.test(key)) {
        mps.push({ key, mp: parseMountPoint(str(config[key])) });
      }
    }
    return mps.sort((a, b) => a.key.localeCompare(b.key));
  }, [config]);

  // Unused volumes: still allocated and billed to the container, but not
  // mounted. Moving a volume without "delete source" produces one, so they
  // need a way out of the UI or the space is never reclaimed.
  const unusedVolumes = useMemo(() => {
    if (!config) return [];
    const vols: { key: string; volume: string }[] = [];
    for (const key of Object.keys(config)) {
      if (UNUSED_KEY_RE.test(key)) {
        vols.push({ key, volume: str(config[key]) });
      }
    }
    return vols.sort((a, b) => a.key.localeCompare(b.key));
  }, [config]);

  // Devices passed through, in Proxmox's order (Resources.js forEachLxcDev).
  const devices = useMemo(() => {
    if (!config) return [];
    return Object.keys(config)
      .filter((key) => DEV_KEY_RE.test(key))
      .sort((a, b) => a.localeCompare(b, undefined, { numeric: true }))
      .map((key) => ({ key, value: str(config[key]) }));
  }, [config]);

  // Find next available NIC index
  function nextNicKey(): string {
    const existing = new Set<number>();
    for (const key of nics.keys()) {
      const m = NET_KEY_RE.exec(key);
      if (m?.[1]) existing.add(parseInt(m[1], 10));
    }
    for (const key of pendingNics.keys()) {
      const m = NET_KEY_RE.exec(key);
      if (m?.[1]) existing.add(parseInt(m[1], 10));
    }
    for (let i = 0; i < 32; i++) {
      if (!existing.has(i)) return `net${String(i)}`;
    }
    return `net${String(existing.size)}`;
  }

  // Deleting an unusedN key destroys its volume. In pve-container,
  // update_pct_config (src/PVE/LXC/Config.pm) queues the delete. Then
  // vmconfig_apply_pending, or vmconfig_hotplug_pending on a running
  // container, passes the volume to PVE::LXC::delete_mountpoint_volume
  // (src/PVE/LXC.pm) unless is_volume_in_use finds a mount point, a snapshot
  // or a pending change still using it, and with_checked_volid skips that
  // call, with a warning, when the volume's storage no longer exists.
  // delete_mountpoint_volume frees a storage volume (not a bind or device
  // mount) with PVE::Storage::vdisk_free when this container owns it, and
  // only warns when another guest does.
  //
  // So this, the one place a Save is sent from, sends only what still stands
  // on the config it was built from. An unusedN delete goes only when its
  // caller passes the list the operator confirmed and that list still names
  // exactly what the request would destroy: the same keys, holding the same
  // volumes now. Otherwise it opens the confirmation on what it would destroy
  // now, or asks again on the new list, in place so the rest of the Save
  // stays staged. Every other key the request writes or deletes must still
  // hold what the fields were built from; if one has changed elsewhere,
  // nothing is sent and the dialog says so. A NIC removal frees no volume (on
  // an SDN vnet whose zone has IPAM and DHCP it releases the IP reserved for
  // its MAC, pve-network's del_ips_from_mac), so it is not asked about.
  function saveChanges({
    confirmed,
  }: {
    confirmed: readonly VolumeToDelete[] | null;
  }) {
    if (
      savesSent.current !== savesSeenSettled.current ||
      !hasChanges ||
      saveHeld
    ) {
      return;
    }
    // This render's fields are built on a config already replaced, whose
    // repopulating effect has not run yet. (While the confirmation is open
    // that effect waits on purpose, and the checks below cover it.)
    if (!confirmation.open && config !== populatedAtRender) return;
    // Each setter below is called only when it changes something: even a
    // same-value set can render this component, and a render taking in
    // isPending before TanStack's own tick would change what a second click
    // meets.
    if (saveNotice !== null) setSaveNotice(null);
    // The newest config the query has. That can be a tick ahead of this
    // render, as TanStack tells React on a timer, and a click landing in that
    // tick must not pass what has just changed.
    const newest = queryClient.getQueryState<VMConfig>(configKey);
    const newestConfig = currentConfig(
      newest?.data,
      newest?.dataUpdatedAt ?? 0,
      afterSave,
    );
    // What the request would destroy now: its unusedN keys with what they
    // hold.
    const live = volumesIn(changedFields, newestConfig);

    // A staged key that is gone was removed elsewhere, and its delete is not
    // sent: pve-guest-common's add_unused_volume refills the lowest free
    // unusedN, so by the time it arrived the key could hold another volume.
    // It comes off the staging, and nothing is sent this time. With none left
    // to ask about, the dialog closes, and the populate effect then reloads
    // the panel from the newer config, discarding the rest of this Save too,
    // so the notice beside Save says that as well.
    const gone = new Set(
      live
        .filter(({ key }) => newestConfig?.[key] === undefined)
        .map(({ key }) => key),
    );
    if (gone.size > 0) {
      setConfigMutation.reset();
      setDeleteVolumes(
        (staged) => new Set([...staged].filter((key) => !gone.has(key))),
      );
      const rest = live.filter(({ key }) => !gone.has(key));
      if (rest.length > 0) {
        setConfirmation({
          open: true,
          volumes: rest,
          changed: true,
          blocked: false,
        });
        setStops((count) => count + 1);
      } else {
        setConfirmation((current) => ({ ...current, open: false }));
        setSaveNotice(t("containerResourcesPanel.theVolumesMarkedForDeletion"));
      }
      return;
    }

    // Every other key the request writes or deletes must still hold what the
    // fields were built from. One changed elsewhere since would be overwritten,
    // or a NIC re-created under a staged key removed. Nothing is sent; with
    // the dialog open it says so, and Cancel reloads the panel. (Closed, the
    // newer config is a tick away from reloading the panel itself.)
    const moved = keysBesidesVolumes(changedFields).some(
      (key) => str(populatedAtRender?.[key]) !== str(newestConfig?.[key]),
    );
    if (moved) {
      if (confirmed !== null) {
        setConfigMutation.reset();
        setConfirmation((current) => ({ ...current, blocked: true }));
        setStops((count) => count + 1);
      }
      return;
    }

    const asks =
      confirmed === null ? live.length > 0 : !sameVolumes(confirmed, live);
    if (asks) {
      // A failure left over from an earlier Save belongs to that one, not to
      // the confirmation about to open.
      setConfigMutation.reset();
      setConfirmation({
        open: live.length > 0,
        volumes: live,
        changed: confirmed !== null,
        blocked: false,
      });
      if (confirmed !== null) setStops((count) => count + 1);
      return;
    }
    // Sending: "nothing was deleted" must not outlive the attempt it was
    // about, least of all into a failure, as Proxmox frees an unusedN volume
    // before it applies the rest of the write.
    if (confirmation.changed) {
      setConfirmation((current) => ({ ...current, changed: false }));
    }
    // With the digest of the config the fields were read from, as Proxmox's
    // own editors send the one they loaded: a write made since anywhere, in
    // Proxmox too, makes Proxmox refuse this one rather than lose it.
    const digest = str(populatedAtRender?.["digest"]);
    const fields = digest === "" ? changedFields : { ...changedFields, digest };
    // What this Save was built from (an earlier Save's afterSave, while the
    // fetch after that one is still out), and the fetched copy under it. The
    // next afterSave is built on the first, so it keeps that Save's changes.
    const shown = config;
    const fetched = fetchedConfig;
    savesSent.current += 1;
    // The mutation's own promise, not mutate()'s per-call callbacks: TanStack
    // runs those only while this panel's observer has listeners, and a parent
    // that keeps the panel alive while hiding it (<Activity>) takes them
    // away, which would leave the Save forever unsettled and Save dead.
    const save = setConfigMutation.mutateAsync({
      clusterId,
      resourceId: ctId,
      kind: "ct",
      fields,
    });
    const saved = () => {
      // Closed first, as the populate effect waits while it is open.
      // That then re-reads every field from the config as it now stands
      // and clears all that was staged, so nothing sent is sent or
      // offered again.
      setConfirmation((current) => ({ ...current, open: false }));
      if (shown !== undefined && fetched !== undefined) {
        setAfterSave({
          over: fetched,
          config: applyConfigWrite(shown, fields),
          at: Date.now(),
        });
      }
    };
    // Hidden under <Activity> counts as gone to useSaveOutcome, so a success
    // then is applied all the same.
    settle(save, {
      action: t("containerResourcesPanel.savingTheContainerSResources"),
      onSuccess: saved,
      onLateSuccess: saved,
      onError: () => undefined, // the dialog and the Save bar read the mutation's error
    });
    void save
      .catch(() => undefined)
      .finally(() => {
        setSavesSettled((settled) => settled + 1);
      });
  }

  // Proxmox refused a Save because the configuration changed since it was
  // read (STALE_DIGEST). Nothing refetches it on a failure, and a read stays
  // fresh for minutes, so sent again it is refused again. Reload reads it
  // again, closing the confirmation, as the populate effect waits on that.
  const staleSave =
    setConfigMutation.isError &&
    STALE_DIGEST.test(setConfigMutation.error.message);
  // The same for a Revert, which carries the same digest.
  const staleRevert =
    revertMutation.isError && STALE_DIGEST.test(revertMutation.error.message);
  function reload() {
    setConfigMutation.reset();
    revertMutation.reset();
    setConfirmation((current) => ({ ...current, open: false }));
    void queryClient.invalidateQueries({ queryKey: configKey });
  }

  if (isLoading) {
    return <Skeleton className="h-96 w-full" />;
  }

  if (error) {
    return (
      <Panel>
        <p className="text-sm text-destructive">
          {t("containerResourcesPanel.failedToLoadContainerConfig", {
            message: error.message,
          })}
        </p>
      </Panel>
    );
  }

  if (!config) return null;

  // check_ct_modify_config_perm (src/PVE/LXC.pm) reads this to decide who may
  // change a container's features; see the Features section.
  const unprivileged = num(config["unprivileged"]) === 1;
  // check_protection (pve-guest-common) refuses any change to rootfs, an mpN
  // or an unusedN while the stored config has protection on.
  const volumesLocked = num(config["protection"]) === 1;
  const nodeVersion =
    nodes?.find((n) => n.name === nodeName)?.pve_version ?? "";
  const initOffered = offersOnNode(
    nodeVersion,
    config["entrypoint"] !== undefined || config["env"] !== undefined,
  );
  const setEnvRow = (id: number, change: Partial<EnvVariable>) => {
    setEnvRows((rows) =>
      rows.map((row) => (row.id === id ? { ...row, ...change } : row)),
    );
  };
  // Whether the Save changes `key`. On a running container Proxmox applies
  // none of the console and init keys before its next start: they are not
  // hot-pluggable (vmconfig_hotplug_pending) and stay pending.
  const saveTouches = (key: string) =>
    key in changedFields ||
    (changedFields["delete"] ?? "").split(",").includes(key);
  const appliesAtNextStart = (keys: readonly string[]) =>
    isRunning && keys.some(saveTouches) ? (
      <p className="text-[12.5px] text-muted-foreground">
        {t("containerResourcesPanel.appliesAtNextStart")}
      </p>
    ) : null;
  // Revert as Proxmox's sends it: the keys, with the digest of the file the
  // queue was read from. Asked first while edits are unsaved, which the config
  // read after it re-reads every field over.
  const revertBusy = setConfigMutation.isPending || revertMutation.isPending;
  const sendRevert = (changes: readonly PendingChange[]) => {
    setRevertAsked(null);
    settleRevert(
      revertMutation.mutateAsync({
        clusterId,
        ctId,
        keys: changes.map((c) => c.key),
        digest: str(fetchedConfig?.["digest"]),
      }),
      {
        action: t("pendingChange.revertingKeys", {
          keys: changes.map((c) => c.key).join(", "),
        }),
        onError: () => undefined, // shown above the panels from the mutation
      },
    );
  };
  const askRevert = (changes: readonly PendingChange[]) => {
    revertMutation.reset();
    if (hasChanges) setRevertAsked(changes);
    else sendRevert(changes);
  };
  const queuedNote = (keys: readonly string[]) => {
    const changes = changesAmong(queued, keys);
    return changes.length === 0 ? null : (
      <div className="px-3 pt-3">
        <PendingNote
          changes={changes}
          disabled={revertBusy}
          onRevert={askRevert}
          perKey
        />
      </div>
    );
  };
  const keysMatching = (re: RegExp) =>
    [...queued.keys()].filter((key) => re.test(key));
  // Every queued key the other groups do not show, which the options hold.
  // meta is Proxmox's own: it refuses to revert it ("read-only option").
  const optionKeys = keysMatching(
    /^(?!(rootfs|mp\d+|unused\d+|net\d+|cores|cpulimit|cpuunits|memory|swap|meta)$)/,
  );
  // parse_id_maps (src/PVE/LXC.pm): a container has an ID map when it is
  // unprivileged or has lxc.idmap lines; without one, Proxmox ignores a mount
  // point's idmap with a warning.
  const lxcLines = config["lxc"];
  const idmapIgnored =
    !unprivileged &&
    !(
      Array.isArray(lxcLines) &&
      lxcLines.some(
        (line: unknown) => Array.isArray(line) && line[0] === "lxc.idmap",
      )
    );
  // MPEdit.js: no quota on ZFS, in an unprivileged container or on a bind
  // mount.
  const quotaAllowed = (volume: string) => {
    return !quotaOff(volume);
  };
  /** The staged Edit fields of `key`, and what its row needs to show them. */
  const mountState = (key: string): MountRowState => {
    const base = origFields[key] ?? str(config[key]);
    const stored = mountEdits.get(key) ?? readMountPointEdit(base);
    // The quota reset follows an edit of this mount point, as quotaOff says.
    const edited = buildMountPoint(stored, base) !== base;
    const edit = edited
      ? withQuotaReset(stored, parseMountPoint(base).volume)
      : stored;
    return {
      edit,
      onChange: (next) => {
        setMountEdits((prev) => new Map(prev).set(key, next));
      },
      edited,
      offers: mountPointOffers(nodeVersion, base),
      quotaAllowed: quotaAllowed(parseMountPoint(base).volume),
      locked: volumesLocked,
      privileged: idmapIgnored,
    };
  };
  // The mpN keys a new mount point may take: none the config or another new
  // one holds, nor one staged to come off, which is still in the config.
  const freeMountKeys = freeMountPointKeys(
    new Set([
      ...Object.keys(config).filter((key) => MP_KEY_RE.test(key)),
      ...newMounts.map((m) => m.key),
    ]),
  );
  const addMount = (from: NewMount["from"]) => {
    const key = freeMountKeys[0];
    if (key === undefined) return;
    newMountId.current += 1;
    const mount: NewMount = {
      id: newMountId.current,
      key,
      from,
      edit: { ...readMountPointEdit(""), backup: true },
    };
    setNewMounts((prev) => [...prev, mount]);
  };
  const setNewMount = (mount: NewMount) => {
    setNewMounts((prev) => prev.map((m) => (m.id === mount.id ? mount : m)));
  };

  function toggleRow(key: string) {
    setOpenRows((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  // For the tab's opening sentence and the panels' asides. Display only.
  const changeCount = Object.keys(changedFields).length;
  const memoryBytes = num(memory) * 1024 * 1024;
  const nicCount = nics.size + pendingNics.size;
  /** "1 core", "2 volumes": a count with its noun, from containerResourcesPanel.count. */
  const plural = (n: number, noun: string) =>
    t(`containerResourcesPanel.count.${noun}`, { count: n });
  const coresText =
    cores === ""
      ? t("containerResourcesPanel.allOfTheHostsCores")
      : plural(num(cores), "core");

  return (
    <div className={`space-y-4 ${clearSaveBarClass}`}>
      <p className="text-sm text-muted-foreground">
        {t(
          isRunning
            ? "containerResourcesPanel.summaryRunning"
            : "containerResourcesPanel.summary",
          {
            cores: coresText,
            memory: formatBytes(memoryBytes),
            volumes: plural(mountPoints.length + 1, "volume"),
            nics: plural(nicCount, "networkInterface"),
          },
        )}
      </p>

      {/* Held open while the Save is in flight: Cancel cannot un-send it, and
          closing would hide whether it worked. Its buttons are disabled
          meanwhile, so one confirmation sends one request; a closing dialog
          stays clickable for as long as its exit animation runs. Success
          closes it, and a failure stays on screen to retry or cancel, with
          the volumes still staged. A refetch while it is open, such as the
          vm_state_change and inventory_change events trigger for every
          container in the cluster, changes neither: the populate effect
          waits, and the list shown is the snapshot the operator confirms,
          which saveChanges checks against the volumes the keys hold now. */}
      <AlertDialog
        open={confirmation.open}
        onOpenChange={(open) => {
          if (!open && !setConfigMutation.isPending) {
            setConfirmation((current) => ({ ...current, open: false }));
          }
        }}
      >
        <AlertDialogContent fallbackFocus={() => saveBarRef.current}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("containerResourcesPanel.deleteUnusedVolumes", {
                count: confirmation.volumes.length,
              })}
            </AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="space-y-2">
                {noticeShown && (
                  <p
                    key={stops}
                    ref={noticeRef}
                    tabIndex={-1}
                    role="alert"
                    className="rounded-sm font-medium text-destructive focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring"
                  >
                    {confirmation.blocked
                      ? t(
                          "containerResourcesPanel.nothingWasSavedThisContainer",
                        )
                      : t(
                          "containerResourcesPanel.theseVolumesChangedAfterThe",
                        )}
                  </p>
                )}
                {configChangedUnder && !confirmation.blocked && (
                  <p
                    role="status"
                    className="text-amber-700 dark:text-amber-400"
                  >
                    {t(
                      "containerResourcesPanel.thisContainerSConfigurationChanged",
                    )}
                  </p>
                )}
                <p>
                  {t("containerResourcesPanel.savingWillPermanentlyDeleteEach")}
                </p>
                <ul className="space-y-1 rounded-md border border-destructive/30 bg-destructive/5 p-2">
                  {confirmation.volumes.map(({ key, volume }) => (
                    <li key={key}>
                      <span className="font-mono text-xs">{key}</span>{" "}
                      <span className="break-all font-mono font-semibold">
                        {volume}
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          {setConfigMutation.isError && (
            <p className="text-sm text-destructive">
              {setConfigMutation.error.message}
              {staleSave &&
                ` ${t("containerResourcesPanel.reloadAndSaveAgain")}`}
            </p>
          )}
          {staleSave && (
            <Button
              variant="outline"
              size="sm"
              className="w-fit"
              onClick={reload}
            >
              {t("containerResourcesPanel.reload")}
            </Button>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={setConfigMutation.isPending}>
              {t("containerResourcesPanel.cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              disabled={setConfigMutation.isPending || confirmation.blocked}
              onClick={(event) => {
                // Stays open until the outcome is known.
                event.preventDefault();
                // A double-click is one decision. Its second click would
                // otherwise confirm the list that the first asked again on,
                // before anyone could read it.
                if (event.detail > 1) return;
                saveChanges({ confirmed: confirmation.volumes });
              }}
            >
              {setConfigMutation.isPending
                ? t("containerResourcesPanel.saving")
                : t("containerResourcesPanel.deleteAndSave")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={revertAsked !== null}
        onOpenChange={(open) => {
          if (!open) setRevertAsked(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("pendingChange.revertTitle", {
                keys: (revertAsked ?? []).map((c) => c.key).join(", "),
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("pendingChange.unsavedEditsAreLost")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>
              {t("containerResourcesPanel.cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (revertAsked) sendRevert(revertAsked);
              }}
            >
              {t("pendingChange.revert")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {revertMutation.isError && (
        <div className="flex flex-wrap items-center gap-2">
          <p role="alert" className="text-[12.5px] text-destructive">
            {revertMutation.error.message}
            {staleRevert &&
              ` ${t("containerResourcesPanel.reloadAndSaveAgain")}`}
          </p>
          {staleRevert && (
            <Button
              variant="outline"
              size="sm"
              className="h-7"
              onClick={reload}
            >
              {t("containerResourcesPanel.reload")}
            </Button>
          )}
        </div>
      )}

      {/* Two columns that fold into one: what the container is made of on
          the left, how it starts and what it may do on the right. */}
      <div className="flex flex-wrap items-start gap-4">
        <div className="flex min-w-0 flex-[3_1_520px] flex-col gap-4">
          <Panel
            flush
            title={t("containerResourcesPanel.processorAndMemory")}
            aside={t("containerResourcesPanel.coresAndMemory", {
              cores:
                cores === ""
                  ? t("containerResourcesPanel.allCores")
                  : plural(num(cores), "core"),
              memory: formatBytes(memoryBytes),
            })}
          >
            {queuedNote(["cores", "cpulimit", "cpuunits", "memory", "swap"])}
            <GroupList>
              <Group
                title={t("containerResourcesPanel.processor")}
                summary={
                  cores === ""
                    ? t("containerResourcesPanel.everyCoreOfTheHost")
                    : undefined
                }
              >
                <FieldGrid>
                  <Field label={t("containerResourcesPanel.cores")}>
                    <Input
                      type="number"
                      min={1}
                      max={512}
                      value={cores}
                      onChange={(e) => {
                        setCores(e.target.value);
                      }}
                      placeholder="all"
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.cpuLimit")}>
                    <Input
                      type="number"
                      min={0}
                      max={128}
                      step={0.1}
                      value={cpulimit}
                      onChange={(e) => {
                        setCpulimit(e.target.value);
                      }}
                      placeholder={t("containerResourcesPanel.n0Unlimited")}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.cpuUnits")}>
                    <Input
                      type="number"
                      min={2}
                      max={500000}
                      value={cpuunits}
                      onChange={(e) => {
                        setCpuunits(e.target.value);
                      }}
                      placeholder={t("containerResourcesPanel.default")}
                      className={fieldInputClass}
                    />
                  </Field>
                </FieldGrid>
              </Group>

              <Group
                title={t("containerResourcesPanel.memory")}
                summary={formatBytes(memoryBytes)}
              >
                <FieldGrid>
                  <Field
                    label={t("containerResourcesPanel.memoryMiB")}
                    note={
                      memoryMissing && (
                        <p className="mt-1 text-[12.5px] text-destructive">
                          {t(
                            "containerResourcesPanel.proxmoxCannotUnsetAContainer",
                          )}
                        </p>
                      )
                    }
                  >
                    <Input
                      type="number"
                      min={16}
                      step={16}
                      value={memory}
                      onChange={(e) => {
                        setMemory(e.target.value);
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.swapMiB")}>
                    <Input
                      type="number"
                      min={0}
                      step={16}
                      value={swap}
                      onChange={(e) => {
                        setSwap(e.target.value);
                      }}
                      placeholder="0"
                      className={fieldInputClass}
                    />
                  </Field>
                </FieldGrid>
              </Group>
            </GroupList>
          </Panel>

          <Panel
            flush
            title={t("containerResourcesPanel.volumes")}
            actions={
              readOnly ? undefined : (
                <Button
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  disabled={volumesLocked || freeMountKeys.length === 0}
                  onClick={() => {
                    addMount({ storage: storageOptions[0] ?? "", size: "8" });
                  }}
                >
                  <Plus className="h-3.5 w-3.5" />{" "}
                  {t("containerResourcesPanel.addMountPoint")}
                </Button>
              )
            }
            aside={
              unusedVolumes.length > 0
                ? t("containerResourcesPanel.volumesMountedUnused", {
                    volumes: plural(mountPoints.length + 1, "volume"),
                    unused: String(unusedVolumes.length),
                  })
                : t("containerResourcesPanel.volumesMounted", {
                    volumes: plural(mountPoints.length + 1, "volume"),
                  })
            }
          >
            {queuedNote(keysMatching(/^(rootfs|mp\d+|unused\d+)$/))}
            <DeviceList>
              <RootFSRow
                config={config}
                clusterId={clusterId}
                ctId={ctId}
                storageOptions={storageOptions}
                mount={mountState("rootfs")}
                resizeHeld={hasChanges}
              />
              {mountPoints.map(({ key, mp }) => (
                <MountPointRow
                  key={key}
                  deviceKey={key}
                  mp={mp}
                  clusterId={clusterId}
                  ctId={ctId}
                  storageOptions={storageOptions}
                  mount={mountState(key)}
                  resizeHeld={hasChanges}
                  digest={str(config["digest"])}
                  detached={detachMounts.has(key)}
                  onDetach={() => {
                    setDetachMounts((prev) => new Set(prev).add(key));
                  }}
                  onUndoDetach={() => {
                    setDetachMounts((prev) => {
                      const next = new Set(prev);
                      next.delete(key);
                      return next;
                    });
                  }}
                  running={isRunning}
                />
              ))}
              {newMounts.map((mount) => (
                <DeviceRow
                  key={`new-${String(mount.id)}`}
                  name={mount.key}
                  icon={FolderOpen}
                  title={t("containerResourcesPanel.mountPoint")}
                  marker={
                    <PendingBadge>
                      {t("containerResourcesPanel.addedOnSave")}
                    </PendingBadge>
                  }
                  summary={
                    "volume" in mount.from ? (
                      <span className="break-all font-mono">
                        {mount.from.volume}
                      </span>
                    ) : undefined
                  }
                  actions={
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-7 px-2"
                      onClick={() => {
                        setNewMounts((prev) =>
                          prev.filter((m) => m.id !== mount.id),
                        );
                      }}
                    >
                      {t("containerResourcesPanel.cancel")}
                    </Button>
                  }
                  editor={
                    <NewMountFields
                      mount={{
                        ...mount,
                        edit: withQuotaReset(mount.edit, newMountBase(mount)),
                      }}
                      onChange={setNewMount}
                      keys={[mount.key, ...freeMountKeys]}
                      storages={storageOptions}
                      offers={mountPointOffers(nodeVersion, "")}
                      quotaAllowed={quotaAllowed(
                        "volume" in mount.from
                          ? mount.from.volume
                          : `${mount.from.storage}:`,
                      )}
                      privileged={idmapIgnored}
                    />
                  }
                />
              ))}
              {unusedVolumes.map(({ key, volume }) => {
                const attaching = newMounts.find(
                  ({ from }) => "unused" in from && from.unused === key,
                );
                return attaching ? (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={HardDrive}
                    title={t("containerResourcesPanel.detachedVolume")}
                    marker={
                      <PendingBadge>
                        {t("containerResourcesPanel.attachedAsKey", {
                          key: attaching.key,
                        })}
                      </PendingBadge>
                    }
                    summary={
                      <span className="break-all font-mono">{volume}</span>
                    }
                  />
                ) : deleteVolumes.has(key) ? (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={HardDrive}
                    title={t("containerResourcesPanel.detachedVolume")}
                    struck
                    marker={
                      <PendingBadge>
                        {t("containerResourcesPanel.markedForRemoval")}
                      </PendingBadge>
                    }
                    summary={
                      <span className="break-all font-mono">{volume}</span>
                    }
                    actions={
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2"
                        onClick={() => {
                          setDeleteVolumes((prev) => {
                            const next = new Set(prev);
                            next.delete(key);
                            return next;
                          });
                        }}
                      >
                        {t("containerResourcesPanel.undo")}
                      </Button>
                    }
                  />
                ) : (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={HardDrive}
                    title={t("containerResourcesPanel.detachedVolume")}
                    marker={
                      <Badge variant="warning">
                        {t("containerResourcesPanel.unused")}
                      </Badge>
                    }
                    summary={
                      <span className="break-all font-mono">{volume}</span>
                    }
                    actions={
                      <>
                        {canReassign && !volumesLocked && (
                          <ReassignDialog
                            kind="ct"
                            clusterId={clusterId}
                            guestId={ctId}
                            diskKey={key}
                            digest={str(config["digest"])}
                          />
                        )}
                        <Button
                          variant="ghost"
                          size="sm"
                          className="h-7 px-2"
                          disabled={volumesLocked || freeMountKeys.length === 0}
                          onClick={() => {
                            addMount({ unused: key, volume });
                          }}
                        >
                          {t("containerResourcesPanel.attach")}
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
                          disabled={volumesLocked}
                          onClick={() => {
                            setDeleteVolumes((prev) => new Set(prev).add(key));
                          }}
                          title={t("containerResourcesPanel.removeVolume")}
                        >
                          <Trash2 className="h-4 w-4" />
                          <span className="sr-only">
                            {t("containerResourcesPanel.remove")}
                          </span>
                        </Button>
                      </>
                    }
                  />
                );
              })}
            </DeviceList>
            {unusedVolumes.length > 0 && (
              <p className="border-t px-[18px] pt-2.5 text-[12.5px] text-muted-foreground">
                {t("containerResourcesPanel.anUnusedVolumeStillTakes")}
              </p>
            )}
            {volumesLocked && (
              <p className="border-t px-[18px] pt-2.5 text-[12.5px] text-muted-foreground">
                {t("containerResourcesPanel.protectionRefusesVolumeChanges")}
              </p>
            )}
          </Panel>

          <Panel
            flush
            title={t("containerResourcesPanel.network")}
            aside={plural(nicCount, "interface")}
            actions={
              readOnly ? undefined : (
                <Button
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  onClick={() => {
                    const key = nextNicKey();
                    setPendingNics((prev) => {
                      const next = new Map(prev);
                      next.set(
                        key,
                        emptyCTNet({
                          name: `eth${key.replace("net", "")}`,
                          bridge: bridgeList[0] ?? "vmbr0",
                          ip: "dhcp",
                          firewall: true,
                        }),
                      );
                      return next;
                    });
                  }}
                >
                  <Plus className="h-3.5 w-3.5" />{" "}
                  {t("containerResourcesPanel.addNetworkInterface")}
                </Button>
              )
            }
          >
            {nicCount === 0 && (
              <p className="border-t px-[18px] py-3 text-sm text-muted-foreground">
                {t("containerResourcesPanel.noNetworkInterfacesConfigured")}
              </p>
            )}
            {isRunning && interfaces.isError && (
              <p className="border-t px-[18px] py-3 text-[12.5px] text-destructive">
                {t("containerResourcesPanel.couldNotReadTheAddresses", {
                  message: interfaces.error.message,
                })}
              </p>
            )}
            {queuedNote(keysMatching(/^net\d+$/))}
            <DeviceList>
              {Array.from(nics.entries())
                .sort(([a], [b]) => a.localeCompare(b))
                .map(([key, nic]) => {
                  if (deleteNics.has(key)) {
                    return (
                      <DeviceRow
                        key={key}
                        name={key}
                        icon={Network}
                        title={t("containerResourcesPanel.networkInterface")}
                        struck
                        marker={
                          <PendingBadge>
                            {t("containerResourcesPanel.markedForRemoval")}
                          </PendingBadge>
                        }
                        actions={
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2"
                            onClick={() => {
                              setDeleteNics((prev) => {
                                const next = new Set(prev);
                                next.delete(key);
                                return next;
                              });
                            }}
                          >
                            {t("containerResourcesPanel.undo")}
                          </Button>
                        }
                      />
                    );
                  }
                  // Shown from what the last Save sent, which created or
                  // rewrote it with no MAC, and not yet from Proxmox's copy,
                  // which names the one it gave: config is that Save's
                  // result until the copy lands.
                  const macPending =
                    nic.hwaddr === "" &&
                    str(config[key]) !== str(fetchedConfig?.[key]);
                  const edited =
                    origFields[key] !== undefined &&
                    buildCTNet(nic) !== origFields[key];
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={Network}
                      title={t("containerResourcesPanel.networkInterface")}
                      marker={
                        edited ? (
                          <PendingBadge>
                            {t("containerResourcesPanel.edited")}
                          </PendingBadge>
                        ) : null
                      }
                      summary={
                        <>
                          <NICSummary
                            nic={nic}
                            live={
                              isRunning
                                ? liveAddresses(nic, interfaces.data)
                                : undefined
                            }
                          />
                          {macPending && (
                            <span>
                              {t(
                                "containerResourcesPanel.waitingForTheMACAddress",
                              )}
                            </span>
                          )}
                        </>
                      }
                      open={openRows.has(key)}
                      onToggle={() => {
                        toggleRow(key);
                      }}
                      actions={
                        <Button
                          variant="ghost"
                          size="sm"
                          className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
                          onClick={() => {
                            setDeleteNics((prev) => new Set(prev).add(key));
                          }}
                          title={t("containerResourcesPanel.removeNIC")}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      }
                      editor={
                        <NICFields
                          nic={nic}
                          onChange={(updated) => {
                            setNics((prev) => {
                              const next = new Map(prev);
                              next.set(key, updated);
                              return next;
                            });
                          }}
                          bridges={bridgeList}
                          macPending={macPending}
                          hostManagedOffered={offersHostManaged(
                            nodeVersion,
                            nic,
                          )}
                        />
                      }
                    />
                  );
                })}

              {/* Pending new NICs: open, as each still has to be filled in. */}
              {Array.from(pendingNics.entries())
                .sort(([a], [b]) => a.localeCompare(b))
                .map(([key, nic]) => (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={Network}
                    title={t("containerResourcesPanel.networkInterface")}
                    marker={
                      <PendingBadge>
                        {t("containerResourcesPanel.addedOnSave")}
                      </PendingBadge>
                    }
                    summary={<NICSummary nic={nic} />}
                    actions={
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2"
                        onClick={() => {
                          setPendingNics((prev) => {
                            const next = new Map(prev);
                            next.delete(key);
                            return next;
                          });
                        }}
                      >
                        {t("containerResourcesPanel.cancel")}
                      </Button>
                    }
                    editor={
                      <NICFields
                        nic={nic}
                        onChange={(updated) => {
                          setPendingNics((prev) => {
                            const next = new Map(prev);
                            next.set(key, updated);
                            return next;
                          });
                        }}
                        bridges={bridgeList}
                        hostManagedOffered={offersHostManaged(nodeVersion, nic)}
                      />
                    }
                  />
                ))}
            </DeviceList>
          </Panel>

          {/* Resources.js's Device rows: only root@pam may set or edit one
              (check_ct_modify_config_perm), so they are shown, never sent. */}
          {devices.length > 0 && (
            <Panel
              flush
              title={t("containerResourcesPanel.devices")}
              aside={plural(devices.length, "device")}
            >
              <DeviceList>
                {devices.map(({ key, value }) => (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={Cpu}
                    title={t("containerResourcesPanel.device")}
                    summary={
                      <>
                        <span className="break-all font-mono">{value}</span>
                        <span>
                          {t("containerResourcesPanel.onlyRootPamCanChangeIt")}
                        </span>
                      </>
                    }
                  />
                ))}
              </DeviceList>
            </Panel>
          )}
        </div>

        <div className="flex min-w-0 flex-[2_1_340px] flex-col gap-4">
          <Panel flush title={t("containerResourcesPanel.options")}>
            {queuedNote(optionKeys)}
            <GroupList>
              <Group title={t("containerResourcesPanel.identity")}>
                <FieldGrid>
                  <Field
                    label={t("containerResourcesPanel.hostname")}
                    className="col-span-2"
                  >
                    <Input
                      value={hostname}
                      onChange={(e) => {
                        setHostname(e.target.value);
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  {/* Set when the container is created; Proxmox's Options
                      show them with no editor. */}
                  <ReadOnlyField
                    label={t("containerResourcesPanel.osType")}
                    value={
                      str(config["ostype"]) ||
                      t("containerResourcesPanel.unknownValue")
                    }
                  />
                  <ReadOnlyField
                    label={t("containerResourcesPanel.architecture")}
                    value={
                      str(config["arch"]) ||
                      t("containerResourcesPanel.unknownValue")
                    }
                  />
                </FieldGrid>
              </Group>

              <Group title={t("containerResourcesPanel.consoleGroup")}>
                <Checks>
                  <Check
                    label="/dev/console"
                    checked={consoleOn}
                    onCheckedChange={(v) => {
                      setConsoleOn(v === true);
                    }}
                  />
                </Checks>
                <FieldGrid>
                  <Field label={t("containerResourcesPanel.ttyCount")}>
                    <Input
                      type="number"
                      min={0}
                      max={6}
                      value={tty}
                      onChange={(e) => {
                        setTty(e.target.value);
                      }}
                      placeholder={t("containerResourcesPanel.ttyDefault")}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.consoleMode")}>
                    <select
                      className={fieldSelectClass}
                      value={cmode}
                      onChange={(e) => {
                        setCmode(e.target.value);
                      }}
                    >
                      {consoleModes.map((m) => (
                        <option key={m.value} value={m.value}>
                          {m.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                </FieldGrid>
                {appliesAtNextStart(["console", "tty", "cmode"])}
              </Group>

              <Group
                title={t("containerResourcesPanel.startup")}
                summary={
                  onboot
                    ? t("containerResourcesPanel.startsWithTheNode")
                    : t("containerResourcesPanel.startedByHand")
                }
              >
                <Checks>
                  <Check
                    label={t("containerResourcesPanel.startAtBoot")}
                    checked={onboot}
                    onCheckedChange={(v) => {
                      setOnboot(v === true);
                    }}
                  />
                  <Check
                    label={t("containerResourcesPanel.protection")}
                    checked={protection}
                    onCheckedChange={(v) => {
                      setProtection(v === true);
                    }}
                  />
                </Checks>
                <FieldGrid>
                  <Field label={t("containerResourcesPanel.startupOrder")}>
                    <Input
                      type="number"
                      min={0}
                      value={startup.order}
                      onChange={(e) => {
                        setStartup((s) => ({ ...s, order: e.target.value }));
                      }}
                      placeholder="—"
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.upDelayS")}>
                    <Input
                      type="number"
                      min={0}
                      value={startup.up}
                      onChange={(e) => {
                        setStartup((s) => ({ ...s, up: e.target.value }));
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.downDelayS")}>
                    <Input
                      type="number"
                      min={0}
                      value={startup.down}
                      onChange={(e) => {
                        setStartup((s) => ({ ...s, down: e.target.value }));
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  {str(config["hookscript"]) !== "" && (
                    <ReadOnlyField
                      label={t("containerResourcesPanel.hookscript")}
                      value={str(config["hookscript"])}
                      rootOnly
                      className="col-span-full"
                    />
                  )}
                </FieldGrid>
              </Group>

              <Group title={t("containerResourcesPanel.dns")}>
                <FieldGrid>
                  <Field label={t("containerResourcesPanel.nameserver")}>
                    <Input
                      value={nameserver}
                      onChange={(e) => {
                        setNameserver(e.target.value);
                      }}
                      placeholder={t("containerResourcesPanel.hostDefault")}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("containerResourcesPanel.searchDomain")}>
                    <Input
                      value={searchdomain}
                      onChange={(e) => {
                        setSearchdomain(e.target.value);
                      }}
                      placeholder={t("containerResourcesPanel.hostDefault")}
                      className={fieldInputClass}
                    />
                  </Field>
                </FieldGrid>
              </Group>

              {initOffered && (
                <Group title={t("containerResourcesPanel.initProcess")}>
                  <FieldGrid>
                    <Field
                      label={t("containerResourcesPanel.entrypoint")}
                      className="col-span-full"
                      note={
                        saveTouches("entrypoint") && (
                          <p className="mt-1 text-[12.5px] text-amber-700 dark:text-amber-400">
                            {t("containerResourcesPanel.entrypointWarning")}
                          </p>
                        )
                      }
                    >
                      <Input
                        value={entrypoint}
                        onChange={(e) => {
                          setEntrypoint(e.target.value);
                        }}
                        placeholder="/sbin/init"
                        className={fieldInputClass}
                      />
                    </Field>
                  </FieldGrid>
                  {/* EnvEdit.js: a Name = Value row per variable. Masked for a
                      caller who may not read it, the environment offers no
                      editor and a Save sends nothing for it. */}
                  <div className="space-y-2">
                    <p className="text-[12.5px] text-muted-foreground">
                      {t("containerResourcesPanel.environment")}
                    </p>
                    {envHidden ? (
                      <p className="text-sm">
                        {t("containerResourcesPanel.envHidden")}
                      </p>
                    ) : (
                      <fieldset
                        disabled={readOnly}
                        className="min-w-0 space-y-2"
                      >
                        {envRows.length === 0 && (
                          <p className="text-sm text-muted-foreground">
                            {t("containerResourcesPanel.envNone")}
                          </p>
                        )}
                        {envRows.map((row) => (
                          <div key={row.id} className="flex items-center gap-2">
                            <Input
                              aria-label={t("containerResourcesPanel.envName")}
                              placeholder={t(
                                "containerResourcesPanel.envNamePlaceholder",
                              )}
                              value={row.name}
                              onChange={(e) => {
                                setEnvRow(row.id, { name: e.target.value });
                              }}
                              className={`${fieldInputClass} min-w-0 flex-[2]`}
                            />
                            <span
                              aria-hidden="true"
                              className="text-muted-foreground"
                            >
                              =
                            </span>
                            <Input
                              aria-label={t("containerResourcesPanel.envValue")}
                              placeholder={t(
                                "containerResourcesPanel.envValuePlaceholder",
                              )}
                              value={row.value}
                              onChange={(e) => {
                                setEnvRow(row.id, { value: e.target.value });
                              }}
                              className={`${fieldInputClass} min-w-0 flex-[3]`}
                            />
                            {!readOnly && (
                              <IconAction
                                label={t(
                                  "containerResourcesPanel.removeVariable",
                                )}
                                icon={Trash2}
                                destructive
                                onClick={() => {
                                  setEnvRows((rows) =>
                                    rows.filter((r) => r.id !== row.id),
                                  );
                                }}
                              />
                            )}
                          </div>
                        ))}
                        {!readOnly && (
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            className="gap-1.5"
                            onClick={() => {
                              envRowId.current += 1;
                              const id = envRowId.current;
                              setEnvRows((rows) => [
                                ...rows,
                                { id, name: "", value: "" },
                              ]);
                            }}
                          >
                            <Plus className="h-3.5 w-3.5" />{" "}
                            {t("containerResourcesPanel.addVariable")}
                          </Button>
                        )}
                        {envProblemNow !== null && (
                          <p className="text-[12.5px] text-destructive">
                            {t(
                              `containerResourcesPanel.envProblem.${envProblemNow}`,
                            )}
                          </p>
                        )}
                      </fieldset>
                    )}
                  </div>
                  {appliesAtNextStart(["entrypoint", "env"])}
                </Group>
              )}
            </GroupList>
          </Panel>

          {/* Features. check_ct_modify_config_perm (pve-container
              src/PVE/LXC.pm) lets nobody but root@pam change a privileged
              container's features, or any but nesting on an unprivileged one,
              and Nexara connects with an API token, which never is root@pam. So
              those show what is set and say why they are locked: a change to
              one would fail the whole Save. */}
          <Panel
            title={t("containerResourcesPanel.features")}
            aside={
              unprivileged
                ? t("containerResourcesPanel.unprivileged")
                : t("containerResourcesPanel.privileged")
            }
          >
            <div className="space-y-3">
              <Checks>
                <Check
                  id="ct-feature-nesting"
                  label={t("containerResourcesPanel.nesting")}
                  checked={features.nesting}
                  disabled={!unprivileged}
                  onCheckedChange={(v) => {
                    setFeatures((f) => ({ ...f, nesting: v === true }));
                  }}
                />
                <Check
                  id="ct-feature-fuse"
                  label={t("containerResourcesPanel.fuse")}
                  checked={features.fuse}
                  disabled
                />
                <Check
                  id="ct-feature-keyctl"
                  label={t("containerResourcesPanel.keyctl")}
                  checked={features.keyctl}
                  disabled
                />
                <Check
                  id="ct-feature-mknod"
                  label={t("containerResourcesPanel.mknod")}
                  checked={features.mknod}
                  disabled
                />
              </Checks>
              <div className="space-y-1">
                <Label
                  htmlFor="ct-feature-mount"
                  className="block text-[12.5px] font-normal text-muted-foreground"
                >
                  {t("containerResourcesPanel.allowedMountTypes")}
                </Label>
                <Input
                  id="ct-feature-mount"
                  value={features.mount}
                  disabled
                  className={fieldInputClass}
                />
              </div>
              <p className="text-[12.5px] text-muted-foreground">
                {unprivileged
                  ? t("containerResourcesPanel.proxmoxLetsOnlyRootPam")
                  : t("containerResourcesPanel.onAPrivilegedContainerProxmox")}
              </p>
            </div>
          </Panel>

          <Panel title={t("containerResourcesPanel.descriptionAndTags")}>
            <div className="space-y-3">
              <Field label={t("containerResourcesPanel.description")}>
                <textarea
                  value={description}
                  onChange={(e) => {
                    setDescription(e.target.value);
                  }}
                  rows={3}
                  className="flex w-full rounded-md border border-input bg-transparent px-2.5 py-1.5 text-sm placeholder:text-muted-foreground focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
                />
              </Field>
              <Field label={t("containerResourcesPanel.tags")}>
                <Input
                  value={tags}
                  onChange={(e) => {
                    setTags(e.target.value);
                  }}
                  placeholder="tag1;tag2"
                  className={fieldInputClass}
                />
              </Field>
            </div>
          </Panel>
        </div>
      </div>

      <SaveBar
        ref={saveBarRef}
        dirty={hasChanges}
        dirtyLabel={t("containerResourcesPanel.changesToSave", {
          changes: plural(changeCount, "change"),
        })}
        saving={setConfigMutation.isPending}
        disabled={!hasChanges || saveHeld || setConfigMutation.isPending}
        onSave={() => {
          saveChanges({ confirmed: null });
        }}
        hideIdle={
          setConfigMutation.isSuccess ||
          setConfigMutation.isError ||
          saveNotice !== null
        }
      >
        {setConfigMutation.isSuccess && (
          <span className="text-muted-foreground">
            {t("containerResourcesPanel.saved")}
          </span>
        )}
        {setConfigMutation.isError && (
          <span className="text-destructive">
            {setConfigMutation.error.message}
            {staleSave && ` ${t("containerResourcesPanel.reloadAndSaveAgain")}`}
          </span>
        )}
        {staleSave && (
          <Button variant="outline" size="sm" className="h-7" onClick={reload}>
            {t("containerResourcesPanel.reload")}
          </Button>
        )}
        {saveNotice !== null && (
          <span role="status" className="text-amber-700 dark:text-amber-400">
            {saveNotice}
          </span>
        )}
        {/* Said here too: the Memory field may be a screen away from Save. */}
        {memoryMissing && (
          <span className="text-destructive">
            {t("containerResourcesPanel.memoryIsEmptySoSave")}
          </span>
        )}
        {mountHeld && (
          <span className="text-destructive">
            {t("containerResourcesPanel.mountHeld")}
          </span>
        )}
        {nicHeld && (
          <span className="text-destructive">
            {t("containerResourcesPanel.nicHeld")}
          </span>
        )}
        {envHeld && (
          <span className="text-destructive">
            {t("containerResourcesPanel.envHeld")}
          </span>
        )}
      </SaveBar>
    </div>
  );
}
