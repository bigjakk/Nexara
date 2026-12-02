import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckField, Field } from "@/components/page/Field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { checkInteger } from "@/lib/field-checks";
import { formatBytes } from "@/lib/format";
import {
  useCreatePBSZpool,
  usePBSDisks,
  type CreatePBSZpoolRequest,
} from "./pbs-disks-queries";
import { recordSizeProblem } from "./zfs-rules";

const RAID_LEVELS = ["single", "mirror", "raid10", "raidz", "raidz2", "raidz3"];
const COMPRESSIONS = ["on", "off", "gzip", "lz4", "lzjb", "zle", "zstd"];

/**
 * PBS's Create: ZFS (www/window/ZFSCreate.js): name, RAID level, compression,
 * ashift, record size (PBS 4.2.11) and the unused disks to build it from,
 * optionally added as a datastore (ticked, as PBS has it). Only what differs
 * from PBS's defaults is sent.
 */
export function CreateZFSDialog({
  pbsId,
  onClose,
  onStarted,
}: {
  pbsId: string;
  onClose: () => void;
  /** The task PBS started. */
  onStarted: (upid: string, name: string) => void;
}) {
  const { t } = useTranslation("pbs-disks");
  const version = usePBSVersion(pbsId);
  const disksQuery = usePBSDisks(pbsId, {
    usageType: "unused",
    skipSmart: true,
  });
  const create = useCreatePBSZpool(pbsId);
  const settle = useSaveOutcome();
  const nameId = useId();
  const raidId = useId();
  const compressionId = useId();
  const ashiftId = useId();
  const recordId = useId();
  const addId = useId();
  const [name, setName] = useState("");
  const [raid, setRaid] = useState("single");
  const [compression, setCompression] = useState("on");
  const [ashift, setAshift] = useState("12");
  const [recordSize, setRecordSize] = useState("");
  const [addDatastore, setAddDatastore] = useState(true);
  const [devices, setDevices] = useState<string[]>([]);
  const ashiftCheck = checkInteger(ashift, 9, 16);
  const recordProblem = recordSizeProblem(recordSize);
  const offersRecordSize = pbsOffers(version, PBS_FEATURES.ZFS_RECORD_SIZE);
  const ready =
    name.length >= 3 &&
    devices.length > 0 &&
    ashiftCheck.ok &&
    (!offersRecordSize || recordProblem === null);

  const handleCreate = () => {
    if (!ready) return;
    const body: CreatePBSZpoolRequest = {
      name,
      devices,
      raidlevel: raid,
    };
    if (compression !== "on") body.compression = compression;
    if (ashiftCheck.value !== null && ashiftCheck.value !== 12) {
      body.ashift = ashiftCheck.value;
    }
    if (offersRecordSize && recordSize !== "") body.recordsize = recordSize;
    if (addDatastore) body.add_datastore = true;
    settle(create.mutateAsync(body), {
      action: t("zfs.createTask", { name }),
      onSuccess: (started) => {
        onStarted(started.upid, name);
        onClose();
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  const disks = disksQuery.data ?? [];
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("zfs.createTitle")}</DialogTitle>
          <DialogDescription>{t("zfs.hardwareRaidNote")}</DialogDescription>
        </DialogHeader>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-4">
            <Field label={t("zfs.name")} htmlFor={nameId}>
              <Input
                id={nameId}
                value={name}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => {
                  setName(e.target.value);
                }}
              />
            </Field>
            <CheckField
              id={addId}
              label={t("zfs.addDatastore")}
              checked={addDatastore}
              onCheckedChange={setAddDatastore}
            />
          </div>
          <div className="space-y-4">
            <Field label={t("zfs.raidLevel")} htmlFor={raidId}>
              <Select value={raid} onValueChange={setRaid}>
                <SelectTrigger id={raidId}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {RAID_LEVELS.map((level) => (
                    <SelectItem key={level} value={level}>
                      {t(`zfs.raid.${level}`)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label={t("zfs.compression")} htmlFor={compressionId}>
              <Select value={compression} onValueChange={setCompression}>
                <SelectTrigger id={compressionId}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {COMPRESSIONS.map((c) => (
                    <SelectItem key={c} value={c}>
                      {c}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field
              label={t("zfs.ashift")}
              htmlFor={ashiftId}
              error={ashiftCheck.ok ? undefined : ashiftCheck.error}
            >
              <Input
                id={ashiftId}
                inputMode="numeric"
                value={ashift}
                onChange={(e) => {
                  setAshift(e.target.value);
                }}
              />
            </Field>
            {offersRecordSize && (
              <Field
                label={t("zfs.recordSize")}
                htmlFor={recordId}
                hint={t("zfs.recordSizeHint")}
                error={
                  recordProblem === null
                    ? undefined
                    : t(`zfs.recordSizeInvalid.${recordProblem}`)
                }
              >
                <Input
                  id={recordId}
                  value={recordSize}
                  placeholder="128k"
                  autoComplete="off"
                  onChange={(e) => {
                    setRecordSize(e.target.value);
                  }}
                />
              </Field>
            )}
          </div>
        </div>
        <Field
          label={t("zfs.devices")}
          hint={
            disksQuery.isSuccess && disks.length === 0
              ? t("zfs.noUnusedDisks")
              : t("zfs.diskCount", { count: devices.length })
          }
        >
          <div className="max-h-48 space-y-1.5 overflow-y-auto rounded-md border p-2">
            {disks.map((d) => (
              <CheckField
                key={d.name}
                id={`${nameId}-disk-${d.name}`}
                label={`${d.devpath ?? d.name} (${formatBytes(d.size)}${d.model ? `, ${d.model}` : ""})`}
                checked={devices.includes(d.name)}
                onCheckedChange={(on) => {
                  setDevices((prev) =>
                    on ? [...prev, d.name] : prev.filter((x) => x !== d.name),
                  );
                }}
              />
            ))}
          </div>
        </Field>
        {create.error !== null && (
          <p className="text-sm text-destructive">{create.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={handleCreate} disabled={!ready || create.isPending}>
            {t("zfs.createConfirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
