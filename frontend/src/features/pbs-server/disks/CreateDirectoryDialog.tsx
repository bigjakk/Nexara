import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckField, Field } from "@/components/page/Field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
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
import { formatBytes } from "@/lib/format";
import {
  useCreatePBSDirectory,
  usePBSDisks,
  type CreatePBSDirectoryRequest,
} from "./pbs-disks-queries";

// A datastore name, PBS's DATASTORE_SCHEMA: 3 to 32 characters.
const NAME = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

/**
 * PBS's Create: Directory (www/window/CreateDirectory.js): an unused disk, its
 * filesystem and the name it is mounted under, optionally added as a datastore
 * (ticked, as PBS has it), removable from PBS 3.2.12.
 */
export function CreateDirectoryDialog({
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
  const create = useCreatePBSDirectory(pbsId);
  const settle = useSaveOutcome();
  const diskId = useId();
  const fsId = useId();
  const nameId = useId();
  const addId = useId();
  const removableId = useId();
  const [disk, setDisk] = useState("");
  const [filesystem, setFilesystem] = useState<"ext4" | "xfs">("ext4");
  const [name, setName] = useState("");
  const [addDatastore, setAddDatastore] = useState(true);
  const [removable, setRemovable] = useState(false);
  const nameInvalid =
    name !== "" && !(NAME.test(name) && name.length >= 3 && name.length <= 32);
  const ready = disk !== "" && name !== "" && !nameInvalid;
  const offersRemovable =
    addDatastore && pbsOffers(version, PBS_FEATURES.REMOVABLE_DATASTORE);

  const handleCreate = () => {
    if (!ready) return;
    const body: CreatePBSDirectoryRequest = { name, disk };
    if (filesystem === "xfs") body.filesystem = "xfs";
    if (addDatastore) body.add_datastore = true;
    if (offersRemovable && removable) body.removable_datastore = true;
    settle(create.mutateAsync(body), {
      action: t("directory.createTask", { name }),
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
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("directory.createTitle")}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <Field
            label={t("directory.disk")}
            htmlFor={diskId}
            hint={
              disksQuery.isSuccess && disks.length === 0
                ? t("directory.noUnusedDisks")
                : undefined
            }
          >
            <Select value={disk} onValueChange={setDisk}>
              <SelectTrigger id={diskId}>
                <SelectValue placeholder={t("directory.diskPlaceholder")} />
              </SelectTrigger>
              <SelectContent>
                {disks.map((d) => (
                  <SelectItem key={d.name} value={d.name}>
                    {`${d.devpath ?? d.name} (${formatBytes(d.size)})`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field label={t("directory.fs")} htmlFor={fsId}>
            <Select
              value={filesystem}
              onValueChange={(v) => {
                setFilesystem(v === "xfs" ? "xfs" : "ext4");
              }}
            >
              <SelectTrigger id={fsId}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="ext4">ext4</SelectItem>
                <SelectItem value="xfs">xfs</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field
            label={t("directory.name")}
            htmlFor={nameId}
            error={nameInvalid ? t("directory.nameInvalid") : undefined}
          >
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
            label={t("directory.addDatastore")}
            checked={addDatastore}
            onCheckedChange={(on) => {
              setAddDatastore(on);
              if (!on) setRemovable(false);
            }}
          />
          {offersRemovable && (
            <CheckField
              id={removableId}
              label={t("directory.removableDatastore")}
              checked={removable}
              onCheckedChange={setRemovable}
            />
          )}
        </div>
        {create.error !== null && (
          <p className="text-sm text-destructive">{create.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={handleCreate} disabled={!ready || create.isPending}>
            {t("directory.createConfirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
