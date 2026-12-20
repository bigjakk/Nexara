import { Fragment, useRef, useState } from "react";
import { Pencil, Plus, Replace, Trash2, X } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  QueryFailureNote,
  QueryStateNotice,
} from "@/components/QueryStateNotice";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import {
  useNodeUSBDevices,
  type NodeUSBDevice,
} from "@/features/vms/api/vm-queries";
import {
  useClusterUSBMappings,
  useCreateUSBMapping,
  useDeleteUSBMapping,
  useUpdateUSBMapping,
  useUSBMappingsSettled,
  useUSBMappingUsage,
  type ClusterUSBMapping,
} from "../api/mapping-queries";
import { useMappingRowHolds } from "../hooks/useMappingRowHolds";
import { usePinnedMapping } from "../hooks/usePinnedMapping";
import {
  isConflict,
  replaceOffer,
  workLabel,
  type ReplaceOffer,
  type WorkKind,
} from "../lib/mapping-edits";
import {
  buildUSBMappingEntry,
  characterCount,
  cleanDeviceText,
  findReusableUSBMapping,
  MAPPING_ID_PATTERN,
  parseUSBMappingEntry,
  passthroughCandidates,
  pickedUSBDevice,
  sameUSBMappingEntry,
  suggestMappingName,
  USB_DEVICE_ID_HINT,
  USB_DEVICE_ID_PATTERN,
  usbDeviceId,
  usbMappingEntriesPerNode,
  usbMappingEntryDescription,
  type PickedUSBDevice,
  type USBPickMode,
} from "../lib/usb-mapping";
import { MappingDeleteDescription } from "./MappingDeleteDescription";
import { NodeCheckResult } from "./NodeCheckResult";
import { USBDevicePicker } from "./USBDevicePicker";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { useTranslation } from "react-i18next";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs transition-colors focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/** Proxmox's cap on a mapping's description (src/PVE/Mapping/USB.pm). */
const DESCRIPTION_MAX = 4096;

/**
 * Why a save or a removal came back 409. The digest covers the whole
 * usb.cfg, so the change that caused it may be to any USB mapping.
 */
const CONFLICT_NOTE =
  "The cluster's USB mappings changed since this was loaded — a change to any USB mapping counts, not only to this one.";

/** One node entry of a mapping, as a row shows it. */
interface ShownEntry {
  /** The entry exactly as Proxmox stores it: how an edit finds it again. */
  raw: string;
  node: string;
  id: string;
  path: string;
  description: string;
}

function shownEntries(map: readonly string[]): ShownEntry[] {
  return map
    .map((raw) => ({
      raw,
      ...parseUSBMappingEntry(raw),
      description: cleanDeviceText(usbMappingEntryDescription(raw)),
    }))
    .sort((a, b) => a.node.localeCompare(b.node));
}

/** The dialogs that write the mapping's entries with a PUT. */
type EditTarget =
  | { kind: "add-node"; mapping: ClusterUSBMapping }
  | { kind: "replace"; mapping: ClusterUSBMapping; entry: ShownEntry }
  | { kind: "description"; mapping: ClusterUSBMapping };

interface RemoveTarget {
  mapping: ClusterUSBMapping;
  entry: ShownEntry;
}

interface DeleteTarget {
  mapping: ClusterUSBMapping;
  /** Opened as Remove on the mapping's last entry. */
  lastEntry: boolean;
}

/**
 * The cluster's USB resource mappings, each with its node entries and what
 * Proxmox reports checking each on its own node, and — with manage:cluster —
 * the actions that change them.
 *
 * Every edit is a compare-and-swap against the digest of the listing the
 * operator was looking at: the dialog or confirmation pins the mapping, entries
 * and digest from the same read when it opens, and never refetches under
 * them. The digest covers every USB mapping, so a change to any of them makes
 * the save answer 409; the dialog then re-reads the mappings, shows them, and
 * pins the new read — the one thing allowed to move a pin is a conflict the
 * operator was shown.
 */
export function USBMappingsCard({ clusterId }: { clusterId: string }) {
  const { canManage } = usePermissions();
  const canEdit = canManage("cluster");
  const listQuery = useClusterUSBMappings(clusterId);
  const nodesQuery = useClusterNodes(clusterId);
  const removeEntry = useUpdateUSBMapping(clusterId);
  const deleteMapping = useDeleteUSBMapping(clusterId);
  const settled = useUSBMappingsSettled(clusterId);
  // Where focus goes after a confirmed Remove or Delete — the row's button
  // that opened the confirmation is held (disabled) by then, and focus
  // returned to it would fall to the page — and after an edit or a new
  // mapping whose opener cannot take it back: held after a save, or gone
  // after a conflict's re-read. The card's content, not the table: deleting
  // the last mapping takes the table away.
  const regionRef = useRef<HTMLDivElement>(null);
  const focusFallback = () => regionRef.current;
  const confirmed = useRef(false);

  const [creating, setCreating] = useState(false);
  // The edit dialog is unmounted on every close and mounted on every open, so
  // a pin, the form and a conflict re-read in flight all belong to one
  // opening: a re-read that lands after a Cancel reaches an unmounted dialog,
  // never the next one.
  const [edit, setEdit] = useState<EditTarget | null>(null);
  // Every row held while a write — a Remove, Delete or save — and the re-read
  // behind it are in flight.
  const { holdRow, workFor } = useMappingRowHolds(settled);
  const [removeTarget, setRemoveTarget] = useState<RemoveTarget | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);
  const [actionError, setActionError] = useState("");
  const usage = useUSBMappingUsage(clusterId, deleteTarget?.mapping.id ?? null);

  const mappings = [...(listQuery.data ?? [])].sort((a, b) =>
    a.id.localeCompare(b.id),
  );
  const clusterNodes = (nodesQuery.data ?? [])
    .map((n) => n.name)
    .sort((a, b) => a.localeCompare(b));
  const replaceOn = (name: string): ReplaceOffer =>
    replaceOffer(
      nodesQuery.data === undefined ? undefined : clusterNodes,
      name,
    );

  const openEdit = (target: EditTarget) => {
    setActionError("");
    setEdit(target);
  };

  const focusAfterConfirm = (event: Event) => {
    if (!confirmed.current) return;
    confirmed.current = false;
    event.preventDefault();
    regionRef.current?.focus();
  };

  const openRemove = (mapping: ClusterUSBMapping, entry: ShownEntry) => {
    setActionError("");
    if (mapping.map.length === 1) {
      // Proxmox's own UI deletes a mapping rather than empty it: an update
      // that leaves no entry corrupts usb.cfg, and the server refuses one.
      setDeleteTarget({ mapping, lastEntry: true });
    } else {
      setRemoveTarget({ mapping, entry });
    }
  };

  const confirmRemove = ({ mapping, entry }: RemoveTarget) => {
    const index = mapping.map.indexOf(entry.raw);
    if (index < 0) return;
    // The whole list goes back, minus this entry, with the digest of the read
    // the confirmation showed.
    confirmed.current = true;
    holdRow(
      mapping.id,
      "removing",
      removeEntry
        .mutateAsync({
          id: mapping.id,
          map: mapping.map.filter((_, i) => i !== index),
          digest: mapping.digest,
        })
        .catch((err: unknown) => {
          setActionError(
            isConflict(err)
              ? `Nothing was removed from ${mapping.id}. ${CONFLICT_NOTE} The mappings have been reloaded; check the entry and remove it again.`
              : `Could not remove the entry from ${mapping.id}: ${describeError(err) || "the request failed."}`,
          );
        }),
    );
  };

  const confirmDelete = ({ mapping }: DeleteTarget) => {
    // With the digest of the read the confirmation showed: the entries it
    // listed — "the mapping's only entry", say — are what gets deleted, or
    // nothing is.
    confirmed.current = true;
    holdRow(
      mapping.id,
      "deleting",
      deleteMapping
        .mutateAsync({ id: mapping.id, digest: mapping.digest })
        .catch((err: unknown) => {
          setActionError(
            isConflict(err)
              ? `Nothing was deleted. ${CONFLICT_NOTE} The mappings have been reloaded; check ${mapping.id} and delete it again.`
              : `Could not delete ${mapping.id}: ${describeError(err) || "the request failed."}`,
          );
        }),
    );
  };

  return (
    <Panel
      flush
      title="USB devices"
      aside={
        mappings.length === 0
          ? undefined
          : `${String(mappings.length)} ${mappings.length === 1 ? "mapping" : "mappings"}`
      }
      actions={
        canEdit ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setActionError("");
              setCreating(true);
            }}
          >
            <Plus className="h-4 w-4" />
            New mapping
          </Button>
        ) : undefined
      }
    >
      <div className="max-w-[80ch] space-y-1 px-[18px] pb-3 text-sm text-muted-foreground">
        <p>
          A VM passes a host USB device through as usbN: mapping=&lt;name&gt;.
          Each node needs its own entry — a VM will not start on a node the
          mapping has none for. Proxmox lists only the mappings Nexara&apos;s
          API token may see.
        </p>
        {!canEdit && (
          <p className="text-[12.5px]">
            Viewing only: changing mappings needs the Manage Cluster permission.
          </p>
        )}
      </div>
      <div
        ref={regionRef}
        role="region"
        aria-label="USB mappings"
        tabIndex={-1}
        className="space-y-3 outline-none"
      >
        {actionError !== "" && (
          <div
            role="alert"
            className="mx-[18px] flex items-start gap-2 rounded-[8px] bg-destructive/[0.08] px-3.5 py-2.5 text-sm"
          >
            <p className="min-w-0 flex-1 [overflow-wrap:anywhere]">
              {actionError}
            </p>
            <button
              type="button"
              aria-label="Dismiss"
              className="shrink-0 opacity-70 hover:opacity-100"
              onClick={() => {
                setActionError("");
              }}
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        )}
        {mappings.length > 0 ? (
          <>
            <QueryFailureNote
              query={listQuery}
              subject="the USB mappings"
              className="px-[18px]"
            />
            {/* Only for a user Replace is offered to: the node list needs
                view:node, which a role with view:cluster may not have. */}
            {canEdit && nodesQuery.data === undefined && (
              <QueryFailureNote
                query={nodesQuery}
                subject="the cluster's nodes, which Replace device needs"
                className="px-[18px]"
              />
            )}
            <div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Node</TableHead>
                    <TableHead>Device</TableHead>
                    <TableHead>Port</TableHead>
                    <TableHead>Status</TableHead>
                    {canEdit && (
                      <TableHead className="w-0">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    )}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {mappings.map((m) => (
                    <MappingRows
                      key={m.id}
                      clusterId={clusterId}
                      mapping={m}
                      canEdit={canEdit}
                      clusterNodes={clusterNodes}
                      replaceOn={replaceOn}
                      working={workFor(m.id)}
                      onAddNode={() => {
                        openEdit({ kind: "add-node", mapping: m });
                      }}
                      onEditDescription={() => {
                        openEdit({ kind: "description", mapping: m });
                      }}
                      onDelete={() => {
                        setActionError("");
                        setDeleteTarget({ mapping: m, lastEntry: false });
                      }}
                      onReplace={(entry) => {
                        openEdit({ kind: "replace", mapping: m, entry });
                      }}
                      onRemove={(entry) => {
                        openRemove(m, entry);
                      }}
                    />
                  ))}
                </TableBody>
              </Table>
            </div>
          </>
        ) : (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={listQuery}
              subject="the USB mappings"
              empty={
                canEdit
                  ? "This cluster has no USB mappings yet. Create one here, or add a host USB device to a VM."
                  : "This cluster has no USB mappings yet."
              }
            />
          </div>
        )}
      </div>

      {creating && (
        <NewMappingDialog
          clusterId={clusterId}
          mappings={listQuery.data ?? []}
          clusterNodes={clusterNodes}
          onClose={() => {
            setCreating(false);
          }}
          fallbackFocus={focusFallback}
        />
      )}
      {edit !== null && (
        <EditMappingDialog
          clusterId={clusterId}
          target={edit}
          clusterNodes={clusterNodes}
          onSaved={(id, write) => {
            holdRow(id, "saving", write);
          }}
          onClose={() => {
            setEdit(null);
          }}
          fallbackFocus={focusFallback}
        />
      )}

      <ConfirmDeleteDialog
        target={removeTarget}
        onClose={() => {
          setRemoveTarget(null);
        }}
        onConfirm={confirmRemove}
        title={({ mapping, entry }) =>
          entry.node === ""
            ? `Remove this entry from ${mapping.id}?`
            : `Remove ${entry.node}'s entry from ${mapping.id}?`
        }
        description={({ mapping, entry }) =>
          entry.node === ""
            ? `The entry names no node, so no VM can use it anywhere. The mapping's other entries stay.`
            : `A VM using ${mapping.id} will not start on ${entry.node} until the mapping has an entry for it again. The mapping's other entries stay.`
        }
        confirmLabel="Remove entry"
        onCloseAutoFocus={focusAfterConfirm}
      />
      <ConfirmDeleteDialog
        target={deleteTarget}
        onClose={() => {
          setDeleteTarget(null);
        }}
        onConfirm={confirmDelete}
        title={({ mapping }) => `Delete USB mapping ${mapping.id}?`}
        description={({ mapping, lastEntry }) => (
          <MappingDeleteDescription
            kind="USB"
            mappingId={mapping.id}
            entries={mapping.map.length}
            note={
              lastEntry
                ? "This is the mapping's only entry, so removing it deletes the mapping."
                : undefined
            }
            usage={usage}
          />
        )}
        // Held until this opening's usage check has answered, one way or the
        // other: the operator sees which VMs use the mapping — or that they
        // could not be checked — before the delete is on offer. isFetching
        // too, so an answer cached from an earlier opening cannot stand in
        // while the new one is read.
        confirmDisabled={
          usage.isFetching || !(usage.isSuccess || usage.isError)
        }
        confirmLabel="Delete mapping"
        onCloseAutoFocus={focusAfterConfirm}
      />
    </Panel>
  );
}

// ---------------------------------------------------------------------------
// Rows
// ---------------------------------------------------------------------------

interface MappingRowsProps {
  clusterId: string;
  mapping: ClusterUSBMapping;
  canEdit: boolean;
  clusterNodes: string[];
  replaceOn: (node: string) => ReplaceOffer;
  /** A write of this mapping, or of another, in flight or being read back. */
  working: WorkKind | undefined;
  onAddNode: () => void;
  onEditDescription: () => void;
  onDelete: () => void;
  onReplace: (entry: ShownEntry) => void;
  onRemove: (entry: ShownEntry) => void;
}

function MappingRows({
  clusterId,
  mapping,
  canEdit,
  clusterNodes,
  replaceOn,
  working,
  onAddNode,
  onEditDescription,
  onDelete,
  onReplace,
  onRemove,
}: MappingRowsProps) {
  const entries = shownEntries(mapping.map);
  const perNode = usbMappingEntriesPerNode(mapping.map);
  const description = cleanDeviceText(mapping.description);
  // Proxmox states no maximum for an id; Nexara's routes address up to 128
  // characters, the ceiling its create shares.
  const addressable = MAPPING_ID_PATTERN.test(mapping.id);
  const actions = canEdit && addressable;
  // Offered while the cluster has a node without an entry, or while the node
  // list is not known — the dialog says so then.
  const nodeFree =
    clusterNodes.length === 0 || clusterNodes.some((n) => !perNode.has(n));
  const busy = working !== undefined;

  return (
    <Fragment>
      <TableRow className="bg-foreground/[0.03] hover:bg-foreground/[0.03]">
        <TableCell colSpan={4}>
          <span className="font-mono font-medium">{mapping.id}</span>
          {addressable && (
            <ClusterHistoryButton
              history={clusterHistories.usbMapping(clusterId, mapping.id)}
              title={mapping.id}
            />
          )}
          {description !== "" && (
            <span className="ml-2 text-muted-foreground">{description}</span>
          )}
          {working !== undefined && (
            <span className="ml-2 text-xs text-muted-foreground">
              {workLabel[working]}
            </span>
          )}
          {!addressable && (
            <span className="block text-xs text-amber-700 dark:text-amber-400">
              Nexara manages mapping names of up to 128 characters. Change this
              one in the Proxmox web UI.
            </span>
          )}
        </TableCell>
        {canEdit && (
          <TableCell className="text-right whitespace-nowrap">
            {actions && (
              <div className="flex justify-end gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={!nodeFree || busy}
                  onClick={onAddNode}
                >
                  <Plus className="h-3.5 w-3.5" />
                  Add node
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  onClick={onEditDescription}
                >
                  <Pencil className="h-3.5 w-3.5" />
                  Edit description
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  className="text-muted-foreground hover:text-destructive"
                  disabled={busy}
                  onClick={onDelete}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  {working === "deleting" ? "Deleting…" : "Delete"}
                </Button>
              </div>
            )}
          </TableCell>
        )}
      </TableRow>
      {entries.length === 0 && (
        <TableRow>
          <TableCell
            colSpan={canEdit ? 5 : 4}
            className="pl-9 text-[12.5px] text-muted-foreground"
          >
            No node entries: no VM can use this mapping anywhere.
          </TableCell>
        </TableRow>
      )}
      {entries.map((e, i) => (
        // The raw entry is not unique on its own — a mapping can hold one
        // twice — so its position among the shown rows keys it.
        <TableRow key={`${e.raw}#${String(i)}`}>
          <TableCell className="pl-9">{e.node || "—"}</TableCell>
          <TableCell>
            <span className="font-mono">{e.id || "—"}</span>
            {e.description !== "" && (
              <span className="block text-xs text-muted-foreground">
                {e.description}
              </span>
            )}
          </TableCell>
          <TableCell>
            {e.path !== "" ? (
              <span className="font-mono">{e.path}</span>
            ) : (
              <span className="text-muted-foreground">Any port</span>
            )}
          </TableCell>
          <TableCell>
            <EntryStatus
              mapping={mapping}
              entry={e}
              entriesForNode={perNode.get(e.node) ?? 0}
            />
          </TableCell>
          {canEdit && (
            <TableCell className="text-right whitespace-nowrap">
              {actions && (
                <div className="flex justify-end gap-1">
                  {e.node !== "" && replaceOn(e.node) !== "none" && (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={busy || replaceOn(e.node) === "held"}
                      onClick={() => {
                        onReplace(e);
                      }}
                    >
                      <Replace className="h-3.5 w-3.5" />
                      Replace device
                    </Button>
                  )}
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-muted-foreground hover:text-destructive"
                    disabled={busy}
                    onClick={() => {
                      onRemove(e);
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    Remove
                  </Button>
                </div>
              )}
            </TableCell>
          )}
        </TableRow>
      ))}
    </Fragment>
  );
}

/**
 * What is known about an entry on its node: OK, the problems Proxmox reported
 * checking it there, or why it was not checked. A node that was not checked is
 * never shown as OK.
 */
function EntryStatus({
  mapping,
  entry,
  entriesForNode,
}: {
  mapping: ClusterUSBMapping;
  entry: ShownEntry;
  entriesForNode: number;
}) {
  if (entry.node === "") {
    return (
      <p className="text-xs text-destructive">
        This entry names no node, so no VM can use it.
      </p>
    );
  }
  const duplicate = entriesForNode > 1;
  return (
    <div className="space-y-0.5">
      {duplicate && (
        <p className="text-xs text-destructive">
          {entry.node} has {entriesForNode} entries: Proxmox refuses to start a
          VM using this mapping there. Remove all but one.
        </p>
      )}
      <NodeCheckResult
        node={entry.node}
        unchecked={mapping.unchecked}
        checks={mapping.node_checks}
        showOK={!duplicate}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Picking a device on a node
// ---------------------------------------------------------------------------

/**
 * The by-id / by-port choice and the picker for one node's devices, with the
 * refusal for a typed id. Shared by New mapping, Add node and Replace device.
 */
function DevicePickFields({
  idPrefix,
  mode,
  onModeChange,
  devices,
  devicesFailed,
  deviceId,
  onDeviceIdChange,
  port,
  onPortChange,
  disabled,
}: {
  idPrefix: string;
  mode: USBPickMode;
  onModeChange: (mode: USBPickMode) => void;
  devices: NodeUSBDevice[] | undefined;
  devicesFailed: string;
  deviceId: string;
  onDeviceIdChange: (value: string) => void;
  port: string;
  onPortChange: (value: string) => void;
  disabled: boolean;
}) {
  const hasDeviceList = passthroughCandidates(devices).length > 0;
  const typedIdError =
    mode === "device" &&
    !hasDeviceList &&
    deviceId !== "" &&
    !USB_DEVICE_ID_PATTERN.test(deviceId)
      ? USB_DEVICE_ID_HINT
      : "";
  return (
    <>
      <fieldset className="grid gap-1.5" disabled={disabled}>
        <legend className="sr-only">Pass through</legend>
        {(
          [
            ["device", "Host device", "This device, on any port"],
            ["port", "Host USB port", "This device, on this port"],
          ] as const
        ).map(([value, label, hint]) => (
          <label key={value} className="flex items-baseline gap-2 text-sm">
            <input
              type="radio"
              name={`${idPrefix}-mode`}
              value={value}
              checked={mode === value}
              onChange={() => {
                onModeChange(value);
              }}
              className="h-4 w-4 translate-y-0.5 accent-primary"
            />
            <span>
              {label}
              <span className="ml-1.5 text-xs text-muted-foreground">
                {hint}
              </span>
            </span>
          </label>
        ))}
      </fieldset>
      <div className="space-y-1">
        <Label htmlFor={`${idPrefix}-${mode}`} className="text-xs">
          {mode === "device" ? "Device" : "Port"}
        </Label>
        <USBDevicePicker
          id={`${idPrefix}-${mode}`}
          mode={mode}
          devices={devices}
          value={mode === "device" ? deviceId : port}
          onChange={mode === "device" ? onDeviceIdChange : onPortChange}
          disabled={disabled}
          invalid={typedIdError !== ""}
        />
        {typedIdError && (
          <p className="text-xs text-destructive">{typedIdError}</p>
        )}
        {devicesFailed && (
          <p className="text-xs text-muted-foreground">{devicesFailed}</p>
        )}
      </div>
    </>
  );
}

/** Why a node's devices are not listed, for the note under the picker. */
function devicesFailure(query: { isError: boolean; error: unknown }): string {
  if (!query.isError) return "";
  const why = describeError(query.error);
  return `Could not list the node's USB devices${why ? `: ${why}` : "."}`;
}

// ---------------------------------------------------------------------------
// New mapping
// ---------------------------------------------------------------------------

function NewMappingDialog({
  clusterId,
  mappings,
  clusterNodes,
  onClose,
  fallbackFocus,
}: {
  clusterId: string;
  mappings: readonly ClusterUSBMapping[];
  clusterNodes: string[];
  onClose: () => void;
  /** Where focus goes on close if New mapping cannot take it back. */
  fallbackFocus: () => HTMLElement | null;
}) {
  const { t } = useTranslation("mappings");
  const create = useCreateUSBMapping(clusterId);
  // A create that fails after the dialog has gone is toasted instead.
  const settle = useSaveOutcome();
  const busy = create.isPending;
  const [node, setNode] = useState("");
  const [mode, setMode] = useState<USBPickMode>("device");
  const [deviceId, setDeviceId] = useState("");
  const [port, setPort] = useState("");
  // null until typed, so each follows the pick.
  const [nameInput, setNameInput] = useState<string | null>(null);
  const [descriptionInput, setDescriptionInput] = useState<string | null>(null);
  const devicesQuery = useNodeUSBDevices(clusterId, node);
  const candidates = passthroughCandidates(devicesQuery.data);
  const picked = node
    ? pickedUSBDevice(mode, deviceId, port, candidates)
    : null;

  const taken = new Set(mappings.map((m) => m.id));
  const name =
    nameInput ?? (picked ? suggestMappingName(picked.label, taken) : "");
  const description = descriptionInput ?? picked?.label ?? "";
  let nameError = "";
  if (name !== "" && !MAPPING_ID_PATTERN.test(name)) {
    nameError =
      "Start with a letter; use letters, digits, '_' and '-' (2 to 128 characters).";
  } else if (taken.has(name)) {
    nameError = `A mapping named "${name}" already exists.`;
  }
  const descriptionError =
    characterCount(description) > DESCRIPTION_MAX
      ? `At most ${String(DESCRIPTION_MAX)} characters.`
      : "";
  const existing = picked
    ? findReusableUSBMapping(mappings, node, picked.deviceId, picked.path)
    : undefined;
  const canCreate =
    !busy &&
    picked !== null &&
    name !== "" &&
    nameError === "" &&
    descriptionError === "";

  function clearError() {
    if (!create.isPending) create.reset();
  }

  function handleCreate() {
    if (!canCreate) return;
    settle(
      create.mutateAsync({
        mapping_id: name,
        node,
        device_id: picked.deviceId,
        ...(picked.path ? { path: picked.path } : {}),
        ...(description.trim() !== ""
          ? { description: description.trim() }
          : {}),
      }),
      {
        action: t("usbMappingsCardActions.creatingUSBMappingName", { name }),
        onSuccess: onClose,
        onError: () => undefined, // rendered below from create.error
      },
    );
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="max-w-md" fallbackFocus={fallbackFocus}>
        <DialogHeader>
          <DialogTitle>New USB mapping</DialogTitle>
        </DialogHeader>
        <div className="grid gap-3">
          <div className="space-y-1">
            <Label htmlFor="new-usb-mapping-node" className="text-xs">
              Node
            </Label>
            <select
              id="new-usb-mapping-node"
              className={selectClass}
              value={node}
              disabled={busy}
              onChange={(e) => {
                setNode(e.target.value);
                setDeviceId("");
                setPort("");
                clearError();
              }}
            >
              <option value="">Select a node...</option>
              {clusterNodes.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
            <p className="text-xs text-muted-foreground">
              The first entry. Add one for each node a VM using the mapping may
              run on.
            </p>
          </div>
          {node !== "" && (
            <DevicePickFields
              idPrefix="new-usb-mapping"
              mode={mode}
              onModeChange={(m) => {
                setMode(m);
                clearError();
              }}
              devices={devicesQuery.data}
              devicesFailed={devicesFailure(devicesQuery)}
              deviceId={deviceId}
              onDeviceIdChange={(v) => {
                setDeviceId(v);
                clearError();
              }}
              port={port}
              onPortChange={(v) => {
                setPort(v);
                clearError();
              }}
              disabled={busy}
            />
          )}
          {existing && (
            <p className="text-xs text-amber-700 dark:text-amber-400">
              {existing.id} already passes this device through on {node}.
            </p>
          )}
          <div className="space-y-1">
            <Label htmlFor="new-usb-mapping-name" className="text-xs">
              Name
            </Label>
            <Input
              id="new-usb-mapping-name"
              value={name}
              disabled={busy}
              onChange={(e) => {
                setNameInput(e.target.value);
                clearError();
              }}
              aria-invalid={nameError !== ""}
            />
            {nameError && (
              <p className="text-xs text-destructive">{nameError}</p>
            )}
          </div>
          <div className="space-y-1">
            <Label htmlFor="new-usb-mapping-description" className="text-xs">
              Description
            </Label>
            <Input
              id="new-usb-mapping-description"
              value={description}
              disabled={busy}
              onChange={(e) => {
                setDescriptionInput(e.target.value);
                clearError();
              }}
              aria-invalid={descriptionError !== ""}
            />
            {descriptionError && (
              <p className="text-xs text-destructive">{descriptionError}</p>
            )}
          </div>
          {create.isError && (
            <p className="text-xs text-destructive">
              {describeError(create.error) || "Could not create the mapping."}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={handleCreate} disabled={!canCreate}>
            {busy ? "Creating…" : "Create mapping"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// Add node, Replace device, Edit description
// ---------------------------------------------------------------------------

/**
 * The three edits that PUT the mapping's whole entry list. The mapping — its
 * entries and the digest they were read with — is pinned when the dialog
 * opens and saved against as it was (usePinnedMapping): a refetch of the list
 * while the dialog is open does not reach it. Only a 409 this dialog was shown
 * moves the pin, and only to a re-read that succeeded.
 */
function EditMappingDialog({
  clusterId,
  target,
  clusterNodes,
  onSaved,
  onClose,
  fallbackFocus,
}: {
  clusterId: string;
  target: EditTarget;
  clusterNodes: string[];
  /** Hands the card a successful save, so it can hold the row until the
   * listing has been read again. */
  onSaved: (id: string, write: Promise<unknown>) => void;
  onClose: () => void;
  /** Where focus goes on close when the button that opened the dialog
   * cannot take it back: held after a save, gone after a conflict. */
  fallbackFocus: () => HTMLElement | null;
}) {
  const { t } = useTranslation("mappings");
  const listQuery = useClusterUSBMappings(clusterId);
  const update = useUpdateUSBMapping(clusterId);
  // A save that lands after the dialog has gone is toasted instead.
  const settle = useSaveOutcome();
  const { pinned, reread, onSaveError } = usePinnedMapping(
    target.mapping,
    listQuery,
  );
  // Only the save locks the dialog: closing it then would leave the write to
  // land unseen. The re-read after a conflict just holds Save.
  const busy = update.isPending;

  // Replace keeps its entry by what it says, not by position or spelling:
  // after a re-read the entry is wherever it now sits — the server rewrites
  // every entry's keys on each save — or gone if someone changed it.
  const entryIndex =
    target.kind === "replace"
      ? pinned.map.findIndex((raw) =>
          sameUSBMappingEntry(raw, target.entry.raw),
        )
      : -1;
  const entryGone = target.kind === "replace" && entryIndex < 0;
  const perNode = usbMappingEntriesPerNode(pinned.map);
  const freeNodes = clusterNodes.filter((n) => !perNode.has(n));
  // The server refuses to store a mapping with two entries for one node, and
  // every save sends the whole list: until the extra entry is removed, no
  // edit of this mapping can be saved.
  const doubledNodes = [...perNode]
    .filter(([, count]) => count > 1)
    .map(([node]) => node);

  const [node, setNode] = useState(
    target.kind === "replace" ? target.entry.node : "",
  );
  const [mode, setMode] = useState<USBPickMode>(
    target.kind === "replace" && target.entry.path !== "" ? "port" : "device",
  );
  // null until picked or typed. For Add node it defaults to the device the
  // mapping's other entries pass, when this node lists it — usually the same
  // hardware on each node.
  const [deviceInput, setDeviceInput] = useState<string | null>(null);
  const [port, setPort] = useState("");
  const [description, setDescription] = useState(target.mapping.description);
  // What is sent: Proxmox's section config drops the white space around a
  // description when it reads usb.cfg back, so none is written.
  const trimmedDescription = description.trim();

  // Only a node the cluster is known to have has its devices read, should the
  // node list change while the dialog is open (replaceOffer).
  const nodeKnown = clusterNodes.includes(node);
  const devicesQuery = useNodeUSBDevices(
    clusterId,
    target.kind === "description" || !nodeKnown ? "" : node,
  );
  const candidates = passthroughCandidates(devicesQuery.data);
  const sharedIds = [
    ...new Set(
      pinned.map
        .map((raw) => parseUSBMappingEntry(raw).id.toLowerCase())
        .filter((id) => id !== ""),
    ),
  ];
  const [sharedId] = sharedIds;
  const defaultDevice =
    target.kind === "add-node" &&
    sharedIds.length === 1 &&
    sharedId !== undefined &&
    candidates.some((c) => usbDeviceId(c) === sharedId)
      ? sharedId
      : "";
  const deviceId = deviceInput ?? defaultDevice;
  const picked: PickedUSBDevice | null =
    target.kind === "description" || node === ""
      ? null
      : pickedUSBDevice(mode, deviceId, port, candidates);

  // Add node: the node must still be free in the pinned mapping — a re-read
  // can show someone gave it an entry meanwhile.
  const nodeStillFree =
    target.kind !== "add-node" || (node !== "" && !perNode.has(node));

  let nextMap: string[] | null = null;
  let unchanged = false;
  if (target.kind === "add-node" && picked && nodeStillFree) {
    nextMap = [
      ...pinned.map,
      buildUSBMappingEntry({ node, id: picked.deviceId, path: picked.path }),
    ];
  } else if (target.kind === "replace" && picked && !entryGone) {
    const current = parseUSBMappingEntry(pinned.map[entryIndex] ?? "");
    // Compared exactly: the pick is lowercase, and an entry stored with an
    // uppercase id is broken — Proxmox compares it against the node's
    // lowercase sysfs hex — so picking the same device repairs it.
    unchanged = current.id === picked.deviceId && current.path === picked.path;
    nextMap = pinned.map.map((raw, i) =>
      i === entryIndex
        ? buildUSBMappingEntry({
            node: target.entry.node,
            id: picked.deviceId,
            path: picked.path,
            // The entry's own description survives the new device.
            description: usbMappingEntryDescription(raw),
          })
        : raw,
    );
  } else if (target.kind === "description") {
    unchanged = trimmedDescription === pinned.description.trim();
    nextMap = pinned.map;
  }
  const descriptionError =
    target.kind === "description" &&
    characterCount(description) > DESCRIPTION_MAX
      ? `At most ${String(DESCRIPTION_MAX)} characters.`
      : "";
  const canSave =
    !busy &&
    reread !== "reading" &&
    reread !== "gone" &&
    (target.kind !== "replace" || nodeKnown) &&
    doubledNodes.length === 0 &&
    nextMap !== null &&
    !unchanged &&
    descriptionError === "";

  function clearError() {
    if (!update.isPending) update.reset();
  }

  function save() {
    if (!canSave || nextMap === null) return;
    const saving = pinned;
    settle(
      update.mutateAsync({
        id: saving.id,
        map: nextMap,
        digest: saving.digest,
        ...(target.kind === "description"
          ? { description: trimmedDescription }
          : {}),
      }),
      {
        action: t("usbMappingsCardActions.savingUSBMappingId", {
          id: saving.id,
        }),
        onSuccess: () => {
          onSaved(saving.id, Promise.resolve());
          onClose();
        },
        onError: onSaveError,
      },
    );
  }

  const conflicted = isConflict(update.error);
  const title =
    target.kind === "add-node"
      ? `Add a node to ${pinned.id}`
      : target.kind === "replace"
        ? `Replace the device on ${target.entry.node}`
        : `Edit the description of ${pinned.id}`;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="max-w-md" fallbackFocus={fallbackFocus}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <div className="grid gap-3">
          {target.kind === "add-node" && (
            <div className="space-y-1">
              <Label htmlFor="edit-usb-mapping-node" className="text-xs">
                Node
              </Label>
              {clusterNodes.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  The cluster&apos;s nodes are not available: still loading, or
                  they could not be read.
                </p>
              ) : freeNodes.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  Every node of this cluster has an entry already.
                </p>
              ) : (
                <select
                  id="edit-usb-mapping-node"
                  className={selectClass}
                  value={nodeStillFree ? node : ""}
                  disabled={busy}
                  onChange={(e) => {
                    setNode(e.target.value);
                    setDeviceInput(null);
                    setPort("");
                    clearError();
                  }}
                >
                  <option value="">Select a node...</option>
                  {freeNodes.map((n) => (
                    <option key={n} value={n}>
                      {n}
                    </option>
                  ))}
                </select>
              )}
            </div>
          )}
          {target.kind === "replace" && (
            <p className="text-sm text-muted-foreground">
              Now:{" "}
              <span className="font-mono">
                {target.entry.id}
                {target.entry.path
                  ? ` on port ${target.entry.path}`
                  : " on any port"}
              </span>
              . The entry keeps its node; a VM using {pinned.id} passes the new
              device through on {target.entry.node}.
            </p>
          )}
          {target.kind !== "description" && node !== "" && (
            <DevicePickFields
              idPrefix="edit-usb-mapping"
              mode={mode}
              onModeChange={(m) => {
                setMode(m);
                clearError();
              }}
              devices={devicesQuery.data}
              devicesFailed={devicesFailure(devicesQuery)}
              deviceId={deviceId}
              onDeviceIdChange={(v) => {
                setDeviceInput(v);
                clearError();
              }}
              port={port}
              onPortChange={(v) => {
                setPort(v);
                clearError();
              }}
              disabled={busy}
            />
          )}
          {target.kind === "replace" && unchanged && (
            <p className="text-xs text-muted-foreground">
              That is the device the entry passes now.
            </p>
          )}
          {target.kind === "description" && (
            <div className="space-y-1">
              <Label htmlFor="edit-usb-mapping-description" className="text-xs">
                Description
              </Label>
              <Input
                id="edit-usb-mapping-description"
                value={description}
                disabled={busy}
                onChange={(e) => {
                  setDescription(e.target.value);
                  clearError();
                }}
                aria-invalid={descriptionError !== ""}
              />
              {descriptionError ? (
                <p className="text-xs text-destructive">{descriptionError}</p>
              ) : (
                <p className="text-xs text-muted-foreground">
                  Leave it empty to remove the description.
                </p>
              )}
              {reread === "reloaded" && (
                <p className="text-xs text-muted-foreground">
                  Stored now: {cleanDeviceText(pinned.description) || "none"}
                </p>
              )}
            </div>
          )}
          {doubledNodes.length > 0 && (
            <p className="text-xs text-destructive">
              {pinned.id} has more than one entry for {doubledNodes.join(", ")},
              which Proxmox refuses to start a VM with. Remove the extra entry
              first: until then no change to this mapping can be saved.
            </p>
          )}
          {entryGone && reread !== "gone" && (
            <p className="text-xs text-destructive">
              This entry changed since it was loaded. Close this and pick it
              again from the list.
            </p>
          )}
          {target.kind === "replace" && !nodeKnown && (
            <p className="text-xs text-destructive">
              {clusterNodes.length === 0
                ? "The cluster's nodes are not available: still loading, or they could not be read."
                : `${cleanDeviceText(node)} is not one of the cluster's nodes now, so Nexara cannot read its devices. Remove the entry instead.`}
            </p>
          )}
          {target.kind === "add-node" &&
            node !== "" &&
            !nodeStillFree &&
            reread === "reloaded" && (
              <p className="text-xs text-destructive">
                {node} has an entry now. Pick another node, or close this.
              </p>
            )}
          {conflicted ? (
            <p className="text-xs text-destructive">
              Nothing was saved. {CONFLICT_NOTE}{" "}
              {reread === "reading"
                ? "Reloading them…"
                : reread === "reloaded"
                  ? "This dialog now shows them as they are: check it and save again."
                  : reread === "gone"
                    ? `The mapping ${pinned.id} no longer exists.`
                    : "Reloading them failed; close this and try again."}
            </p>
          ) : (
            update.isError && (
              <p className="text-xs text-destructive">
                {describeError(update.error) || "The save request failed."}
              </p>
            )
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={save} disabled={!canSave}>
            {update.isPending ? "Saving…" : "Save"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
