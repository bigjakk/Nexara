import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useNodePCIDevices } from "@/features/vms/api/vm-queries";
import { useCreatePCIMapping } from "../api/mapping-queries";
import { usePCIPick } from "../hooks/usePCIPick";
import { usePCIRiskAck } from "../hooks/usePCIRiskAck";
import { pciPassRisks } from "../lib/pci-mapping";
import {
  characterCount,
  cleanDeviceText,
  MAPPING_ID_PATTERN,
} from "../lib/usb-mapping";
import { PCIDevicePicker } from "./PCIDevicePicker";
import { PCIRiskConfirm } from "./PCIRiskConfirm";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs transition-colors focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/** Proxmox's cap on a mapping's description. */
const DESCRIPTION_MAX = 4096;

/**
 * Add mapping on the PCI card: a new mapping with one node's device. The
 * server builds the entry from the node's own report of the device; the
 * mediated-devices flag starts as that device has it, and a different choice
 * is warned about and confirmed, because Proxmox refuses to start a VM whose
 * device and flag disagree. Live Migration Capable is offered where the
 * cluster has it.
 */
export function AddPCIMappingDialog({
  clusterId,
  clusterNodes,
  existingIds,
  offersLiveMigration,
  onClose,
}: {
  clusterId: string;
  clusterNodes: string[];
  existingIds: ReadonlySet<string>;
  offersLiveMigration: boolean;
  onClose: () => void;
}) {
  const create = useCreatePCIMapping(clusterId);
  const settle = useSaveOutcome();
  const busy = create.isPending;

  const [name, setName] = useState("");
  const [node, setNode] = useState("");
  const [description, setDescription] = useState("");
  // null until the operator ticks it, so it follows the device picked.
  const [mdevInput, setMdevInput] = useState<boolean | null>(null);
  const [mdevAck, setMdevAck] = useState(false);
  const [live, setLive] = useState(false);

  const devicesQuery = useNodePCIDevices(clusterId, node);
  const pick = usePCIPick(devicesQuery.data, node);
  const deviceMdev = pick.path !== "" ? pick.expected?.mdev : undefined;
  const mdev = mdevInput ?? deviceMdev ?? false;
  const mdevDiffers = deviceMdev !== undefined && mdev !== deviceMdev;
  // The device's own flag is not known (no device list): a ticked box is sent as chosen.
  const mdevUnknown =
    pick.path !== "" && deviceMdev === undefined && mdevInput !== null;

  const risks =
    node === "" || pick.path === ""
      ? []
      : pciPassRisks([pick.path], pick.deviceList, node);
  const risk = usePCIRiskAck(`add|${node}|${pick.path}`, risks);

  const trimmedName = name.trim();
  const nameError =
    trimmedName === ""
      ? ""
      : !MAPPING_ID_PATTERN.test(trimmedName)
        ? "2 to 128 characters: letters, digits, - and _, starting with a letter."
        : existingIds.has(trimmedName)
          ? `${trimmedName} already exists.`
          : "";
  const descriptionError =
    characterCount(description) > DESCRIPTION_MAX
      ? `At most ${String(DESCRIPTION_MAX)} characters.`
      : "";
  const canSave =
    !busy &&
    trimmedName !== "" &&
    nameError === "" &&
    descriptionError === "" &&
    node !== "" &&
    pick.path !== "" &&
    risk.accepted &&
    (!mdevDiffers || mdevAck);

  function clearError() {
    if (!create.isPending) create.reset();
  }

  function save() {
    if (!canSave) return;
    const trimmed = description.trim();
    settle(
      create.mutateAsync({
        mapping_id: trimmedName,
        node,
        path: pick.path,
        ...(trimmed !== "" ? { description: trimmed } : {}),
        ...(mdevDiffers || mdevUnknown ? { mdev } : {}),
        ...(offersLiveMigration && live
          ? { live_migration_capable: true }
          : {}),
      }),
      {
        action: `Creating PCI mapping ${trimmedName}`,
        onSuccess: onClose,
        onError: () => undefined,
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
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>Add PCI mapping</DialogTitle>
        </DialogHeader>
        <div className="grid gap-3">
          <div className="space-y-1">
            <Label htmlFor="add-pci-mapping-name" className="text-xs">
              Name
            </Label>
            <Input
              id="add-pci-mapping-name"
              value={name}
              disabled={busy}
              aria-invalid={nameError !== ""}
              onChange={(e) => {
                setName(e.target.value);
                clearError();
              }}
            />
            {nameError !== "" && (
              <p className="text-xs text-destructive">{nameError}</p>
            )}
          </div>
          <div className="space-y-1">
            <Label htmlFor="add-pci-mapping-node" className="text-xs">
              Node
            </Label>
            <select
              id="add-pci-mapping-node"
              className={selectClass}
              value={node}
              disabled={busy}
              onChange={(e) => {
                // A pick is of one node's device: none carries over.
                setNode(e.target.value);
                pick.setAddress("");
                pick.setAllFunctions(false);
                setMdevInput(null);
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
          </div>
          {node !== "" &&
            (devicesQuery.isPending ? (
              <p className="text-xs text-muted-foreground">
                Loading the node&apos;s PCI devices…
              </p>
            ) : (
              <PCIDevicePicker
                idPrefix="add-pci-mapping"
                pick={pick}
                disabled={busy}
                onPicked={() => {
                  setMdevInput(null);
                  clearError();
                }}
              />
            ))}
          <PCIRiskConfirm
            idPrefix="add-pci-mapping"
            node={node}
            risks={risks}
            accepted={risk.accepted}
            onAcceptedChange={risk.setAccepted}
            disabled={busy}
            lead={
              <>
                When a VM using this mapping starts on {node}, the device may be
                the one it is given, and is then taken away from the node —
                check that the node does not need it:
              </>
            }
          />
          <div className="flex items-center gap-1.5">
            <Checkbox
              id="add-pci-mapping-mdev"
              checked={mdev}
              disabled={busy}
              onCheckedChange={(v) => {
                setMdevInput(v === true);
                setMdevAck(false);
                clearError();
              }}
            />
            <Label htmlFor="add-pci-mapping-mdev" className="text-sm">
              Use with mediated devices
            </Label>
          </div>
          {mdevUnknown && (
            <p className="text-xs text-muted-foreground">
              {devicesQuery.isError
                ? "Could not list the node's PCI devices, "
                : "Nexara does not know this device's capability, "}
              so the flag is sent as ticked; Proxmox refuses to start a VM whose
              device and flag disagree.
            </p>
          )}
          {mdevDiffers && (
            <div className="space-y-1.5 rounded-[8px] bg-amber-500/10 px-3 py-2.5 text-[12.5px] text-amber-800 dark:text-amber-300">
              <p>
                {pick.path} {deviceMdev ? "can" : "cannot"} provide mediated
                devices. Proxmox refuses to start a VM whose device and this
                flag disagree.
              </p>
              <div className="flex items-center gap-1.5">
                <Checkbox
                  id="add-pci-mapping-mdev-ack"
                  checked={mdevAck}
                  disabled={busy}
                  onCheckedChange={(v) => {
                    setMdevAck(v === true);
                  }}
                />
                <Label htmlFor="add-pci-mapping-mdev-ack" className="text-xs">
                  Create it anyway
                </Label>
              </div>
            </div>
          )}
          {offersLiveMigration && (
            <div className="space-y-1">
              <div className="flex items-center gap-1.5">
                <Checkbox
                  id="add-pci-mapping-live"
                  checked={live}
                  disabled={busy}
                  onCheckedChange={(v) => {
                    setLive(v === true);
                    clearError();
                  }}
                />
                <Label htmlFor="add-pci-mapping-live" className="text-sm">
                  Live migration capable
                </Label>
              </div>
              <p className="text-xs text-muted-foreground">
                Experimental in Proxmox: lets a VM with this device be
                live-migrated.
              </p>
            </div>
          )}
          <div className="space-y-1">
            <Label htmlFor="add-pci-mapping-description" className="text-xs">
              Description
            </Label>
            <Input
              id="add-pci-mapping-description"
              value={description}
              disabled={busy}
              aria-invalid={descriptionError !== ""}
              onChange={(e) => {
                setDescription(e.target.value);
                clearError();
              }}
            />
            {descriptionError !== "" && (
              <p className="text-xs text-destructive">{descriptionError}</p>
            )}
          </div>
          {create.isError && (
            <p className="text-xs text-destructive">
              {cleanDeviceText(describeError(create.error)) ||
                "The request failed."}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={save} disabled={!canSave}>
            {busy ? "Creating…" : "Create"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
