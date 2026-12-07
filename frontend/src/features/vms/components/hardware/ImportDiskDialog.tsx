import { useNodeStorageFormats } from "@/features/storage/api/storage-queries";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { contentAllows } from "@/features/storage/lib/content-types";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTaskLogStore } from "@/stores/task-log-store";
import {
  useImportSourceContent,
  useImportSources,
  useImportVMDisk,
} from "../../api/import-queries";
import {
  buildDriveOptions,
  driveLimitProblem,
  newDriveOptions,
  type DriveOptions,
} from "../../lib/drive-options";
import {
  diskBusTypes,
  diskFormatFor,
  diskFormatOptions,
  diskFormatToSend,
  diskFormatsForStorageType,
} from "../../lib/vm-config-constants";
import { DriveOptionsFields } from "./DriveOptionsFields";
import { Field } from "./HardwareRows";
import { fieldInputClass, fieldSelectClass } from "./field-classes";

/** The images an Import Hard Disk takes (HDEdit.js): <storage>:import/<file>. */
const IMPORT_IMAGE = /^[^:]+:import\/[^/]+$/;
const IMPORT_FORMATS = ["qcow2", "vmdk", "raw"];

/**
 * Proxmox's Import Hard Disk (HardwareView Add menu, HDEdit.js with the import
 * source): an image of an import storage becomes a new disk of this VM, as a
 * task. The server checks the image against the VM's node's own listing, so
 * the list here is only the choice.
 */
export function ImportDiskDialog({
  clusterId,
  vmId,
  nodeName,
  scsihw,
  diskStorages,
  onClose,
}: {
  clusterId: string;
  vmId: string;
  nodeName: string;
  scsihw: string;
  diskStorages: Array<{ storage: string; type: string; id: string }>;
  onClose: () => void;
}) {
  const { t } = useTranslation("vms");
  const sources = useImportSources(clusterId);
  const mutation = useImportVMDisk();
  const settle = useSaveOutcome();
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);

  // An import storage this node can read, ESXi sources left out: their VMs
  // are imported as guests, not as a disk.
  const stores = [
    ...new Map(
      (sources.data ?? [])
        .filter(
          (s) =>
            s.type !== "esxi" &&
            contentAllows(s.content, "import") &&
            (s.shared || s.node === nodeName),
        )
        .map((s) => [s.storage, s]),
    ).values(),
  ];
  const [sourcePick, setSourcePick] = useState("");
  const [imagePick, setImagePick] = useState("");
  const [target, setTarget] = useState("");
  const [bus, setBus] = useState("scsi");
  const [slot, setSlot] = useState("");
  const [formatPick, setFormatPick] = useState("qcow2");
  const [options, setOptions] = useState<DriveOptions>(() =>
    newDriveOptions("scsi", scsihw),
  );

  const sourceStore = sourcePick || (stores[0]?.storage ?? "");
  const content = useImportSourceContent(clusterId, sourceStore, nodeName);
  const images = (content.data?.items ?? []).filter(
    (i) => IMPORT_IMAGE.test(i.volid) && IMPORT_FORMATS.includes(i.format),
  );
  const image = images.some((i) => i.volid === imagePick)
    ? imagePick
    : (images[0]?.volid ?? "");

  // What an empty list means: still loading, failed, or really empty.
  const sourcesNote = sources.isLoading
    ? t("importDisk.loading")
    : sources.isError
      ? describeError(sources.error)
      : t("importDisk.noSources");
  const imagesNote = content.isLoading
    ? t("importDisk.loading")
    : content.isError
      ? describeError(content.error)
      : t("importDisk.noImages");

  const targetType = diskStorages.find((s) => s.storage === target)?.type;
  // What the node says the store takes; the store's type until it answers.
  const nodeStores = useNodeStorageFormats(clusterId, nodeName, "images");
  const targetFormats = nodeStores.data?.find(
    (s) => s.storage === target,
  )?.formats;
  const slotNumber = slot === "" ? undefined : Number(slot);
  const slotValid =
    slotNumber === undefined ||
    (Number.isInteger(slotNumber) && slotNumber >= 0);
  const optionString = buildDriveOptions(options, "", bus);
  const problem = driveLimitProblem(optionString);
  const ready =
    image !== "" &&
    target !== "" &&
    slotValid &&
    problem === null &&
    !mutation.isPending;

  function pickBus(next: string) {
    setBus(next);
    setOptions(newDriveOptions(next, scsihw));
  }

  function handleImport() {
    if (!ready) return;
    const description = t("importDisk.task", { image });
    settle(
      mutation.mutateAsync({
        clusterId,
        vmId,
        source: image,
        targetStorage: target,
        bus,
        index: slotNumber,
        format: diskFormatToSend(targetType, formatPick, targetFormats),
        options: optionString,
      }),
      {
        action: description,
        onSuccess: (data) => {
          if (data.upid) {
            setFocusedTask({ clusterId, upid: data.upid, description });
          }
          onClose();
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  return (
    <Dialog open onOpenChange={onClose}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("importDisk.title")}</DialogTitle>
        </DialogHeader>
        <p className="text-sm text-muted-foreground">{t("importDisk.note")}</p>
        <DriveOptionsFields
          idPrefix="import-disk"
          bus={bus}
          value={options}
          problem={problem}
          onChange={setOptions}
          lead={
            <>
              <Field label={t("importDisk.sourceStorage")}>
                <select
                  className={fieldSelectClass}
                  value={sourceStore}
                  onChange={(e) => {
                    setSourcePick(e.target.value);
                    setImagePick("");
                  }}
                >
                  {stores.length === 0 && (
                    <option value="">{sourcesNote}</option>
                  )}
                  {stores.map((s) => (
                    <option key={s.storage} value={s.storage}>
                      {s.storage}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t("importDisk.image")}>
                <select
                  className={fieldSelectClass}
                  value={image}
                  onChange={(e) => {
                    setImagePick(e.target.value);
                  }}
                >
                  {images.length === 0 && (
                    <option value="">{imagesNote}</option>
                  )}
                  {images.map((i) => (
                    <option key={i.volid} value={i.volid}>
                      {i.volid.slice(i.volid.indexOf("/") + 1)}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t("importDisk.targetStorage")}>
                <select
                  className={fieldSelectClass}
                  value={target}
                  onChange={(e) => {
                    setTarget(e.target.value);
                  }}
                >
                  <option value="">{t("importDisk.select")}</option>
                  {diskStorages.map((s) => (
                    <option key={s.id} value={s.storage}>
                      {s.storage} ({s.type})
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t("importDisk.bus")}>
                <select
                  className={fieldSelectClass}
                  value={bus}
                  onChange={(e) => {
                    pickBus(e.target.value);
                  }}
                >
                  {diskBusTypes.map((b) => (
                    <option key={b.value} value={b.value}>
                      {b.label}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t("importDisk.slot")}>
                <Input
                  type="number"
                  min={0}
                  className={fieldInputClass}
                  placeholder={t("importDisk.slotAuto")}
                  value={slot}
                  onChange={(e) => {
                    setSlot(e.target.value);
                  }}
                />
              </Field>
              <Field label={t("importDisk.format")}>
                <select
                  className={fieldSelectClass}
                  value={diskFormatFor(targetType, formatPick, targetFormats)}
                  disabled={
                    diskFormatsForStorageType(targetType, targetFormats)
                      .length === 1
                  }
                  onChange={(e) => {
                    setFormatPick(e.target.value);
                  }}
                >
                  {diskFormatOptions(targetType, targetFormats).map((f) => (
                    <option key={f.value} value={f.value}>
                      {f.label}
                    </option>
                  ))}
                </select>
              </Field>
            </>
          }
        />
        <p className="text-sm text-amber-700 dark:text-amber-400">
          {t("importDisk.reloads")}
        </p>
        {mutation.isError && (
          <p className="text-sm text-destructive">{mutation.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="ghost" onClick={onClose}>
            {t("addDeviceMenu.cancel")}
          </Button>
          <Button onClick={handleImport} disabled={!ready}>
            {mutation.isPending
              ? t("importDisk.working")
              : t("importDisk.submit")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
