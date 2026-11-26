import { useId, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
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
  Check,
  Checks,
  Field,
  FieldGrid,
  IconAction,
} from "./hardware/HardwareRows";
import { fieldInputClass, fieldSelectClass } from "./hardware/field-classes";
import {
  idmapProblem,
  mountOptionsFor,
  mountPathProblem,
  newVolumeSizeRefused,
  type IdMap,
  type IdMapEntry,
  type MountPointEdit,
  type MountPointOffers,
  type NewMount,
} from "../lib/ct-mountpoint";

/**
 * A root disk's or mount point's options, as Proxmox's mount point editor
 * has them (lxc/MPEdit.js). The root disk has no Path, Backup, Read-only or
 * Keep attributes, nor the nodev and noexec mount options; quota is off
 * where `quotaAllowed` says Proxmox's editor turns it off.
 */
export function ContainerMountPointFields({
  deviceKey,
  edit,
  onChange,
  offers,
  quotaAllowed,
  privileged,
  disabled = false,
}: {
  deviceKey: string;
  edit: MountPointEdit;
  onChange: (edit: MountPointEdit) => void;
  offers: MountPointOffers;
  quotaAllowed: boolean;
  /** The container has no ID map of its own, so Proxmox ignores idmap. */
  privileged: boolean;
  disabled?: boolean;
}) {
  const { t } = useTranslation("vms");
  const optionsLabel = useId();
  const isRoot = deviceKey === "rootfs";
  const set = <K extends keyof MountPointEdit>(
    key: K,
    value: MountPointEdit[K],
  ) => {
    onChange({ ...edit, [key]: value });
  };
  const pathProblem = isRoot ? null : mountPathProblem(edit.path);
  const options = mountOptionsFor(deviceKey).filter(
    (o) => o !== "discard" || offers.discard,
  );
  return (
    <div className="space-y-3">
      <FieldGrid>
        {!isRoot && (
          <Field
            label={t("containerResourcesPanel.path")}
            className="col-span-2"
            note={
              pathProblem !== null && (
                <p className="mt-1 text-[12.5px] text-destructive">
                  {t(`containerResourcesPanel.mountPathProblem.${pathProblem}`)}
                </p>
              )
            }
          >
            <Input
              value={edit.path}
              disabled={disabled}
              onChange={(e) => {
                set("path", e.target.value);
              }}
              placeholder="/some/path"
              className={fieldInputClass}
            />
          </Field>
        )}
        <Field label={t("containerResourcesPanel.acls")}>
          <select
            className={fieldSelectClass}
            value={edit.acl}
            disabled={disabled}
            onChange={(e) => {
              const v = e.target.value;
              set("acl", v === "1" || v === "0" ? v : "");
            }}
          >
            <option value="">{t("containerResourcesPanel.default")}</option>
            <option value="1">{t("containerResourcesPanel.enabled")}</option>
            <option value="0">{t("containerResourcesPanel.disabled")}</option>
          </select>
        </Field>
      </FieldGrid>
      <Checks>
        {!isRoot && (
          <Check
            label={t("containerResourcesPanel.backup")}
            checked={edit.backup}
            disabled={disabled}
            onCheckedChange={(v) => {
              set("backup", v === true);
            }}
          />
        )}
        <Check
          label={t("containerResourcesPanel.enableQuota")}
          checked={edit.quota}
          disabled={disabled || !quotaAllowed}
          onCheckedChange={(v) => {
            set("quota", v === true);
          }}
        />
        {!isRoot && (
          <Check
            label={t("containerResourcesPanel.readOnlyMount")}
            checked={edit.ro}
            disabled={disabled}
            onCheckedChange={(v) => {
              set("ro", v === true);
            }}
          />
        )}
        <Check
          label={t("containerResourcesPanel.skipReplication")}
          checked={edit.skipReplication}
          disabled={disabled}
          onCheckedChange={(v) => {
            set("skipReplication", v === true);
          }}
        />
        {!isRoot && offers.keepattrs && (
          <Check
            label={t("containerResourcesPanel.keepAttributes")}
            checked={edit.keepattrs}
            disabled={disabled}
            onCheckedChange={(v) => {
              set("keepattrs", v === true);
            }}
          />
        )}
      </Checks>
      <div role="group" aria-labelledby={optionsLabel} className="space-y-1.5">
        <span
          id={optionsLabel}
          className="block text-[12.5px] text-muted-foreground"
        >
          {t("containerResourcesPanel.mountOptions")}
        </span>
        <Checks>
          {options.map((o) => (
            <Check
              key={o}
              label={o}
              checked={edit.mountoptions.includes(o)}
              disabled={disabled}
              onCheckedChange={(v) => {
                set(
                  "mountoptions",
                  v === true
                    ? [...edit.mountoptions, o]
                    : edit.mountoptions.filter((x) => x !== o),
                );
              }}
            />
          ))}
        </Checks>
      </div>
      {offers.idmap && (
        <IdMapFields
          idmap={edit.idmap}
          onChange={(idmap) => {
            set("idmap", idmap);
          }}
          privileged={privileged}
          disabled={disabled}
        />
      )}
    </div>
  );
}

/**
 * The ID Mapping field (lxc/IdMapField.js): Passthrough, or maps of container
 * UIDs or GIDs to the IDs on the disk. A row still being filled in is not
 * sent.
 */
function IdMapFields({
  idmap,
  onChange,
  privileged,
  disabled,
}: {
  idmap: IdMap;
  onChange: (idmap: IdMap) => void;
  privileged: boolean;
  disabled: boolean;
}) {
  const { t } = useTranslation("vms");
  const label = useId();
  const setEntry = (i: number, entry: IdMapEntry) => {
    onChange({
      ...idmap,
      entries: idmap.entries.map((e, j) => (j === i ? entry : e)),
    });
  };
  const used = idmap.passthrough || idmap.entries.length > 0;
  const problem = idmapProblem(idmap);
  return (
    <div role="group" aria-labelledby={label} className="space-y-1.5">
      <span id={label} className="block text-[12.5px] text-muted-foreground">
        {t("containerResourcesPanel.idMapping")}
      </span>
      <Check
        label={t("containerResourcesPanel.passthrough")}
        checked={idmap.passthrough}
        disabled={disabled}
        onCheckedChange={(v) => {
          onChange({ ...idmap, passthrough: v === true });
        }}
      />
      {!idmap.passthrough && (
        <>
          {idmap.entries.map((entry, i) => (
            <div
              // The rows have no identity but their place, as in Proxmox's
              // field, and every cell is controlled.
              key={i}
              className="grid grid-cols-[5.5rem_repeat(3,minmax(0,1fr))_auto] items-center gap-2"
            >
              <select
                aria-label={t("containerResourcesPanel.idType")}
                className={fieldSelectClass}
                value={entry.type}
                disabled={disabled}
                onChange={(e) => {
                  setEntry(i, {
                    ...entry,
                    type: e.target.value === "g" ? "g" : "u",
                  });
                }}
              >
                <option value="u">UID</option>
                <option value="g">GID</option>
              </select>
              {(["ct", "host", "count"] as const).map((cell) => (
                <Input
                  key={cell}
                  type="number"
                  min={cell === "count" ? 1 : 0}
                  aria-label={t(`containerResourcesPanel.idMapCell.${cell}`)}
                  placeholder={t(`containerResourcesPanel.idMapCell.${cell}`)}
                  value={entry[cell]}
                  disabled={disabled}
                  onChange={(e) => {
                    setEntry(i, { ...entry, [cell]: e.target.value });
                  }}
                  className={fieldInputClass}
                />
              ))}
              <IconAction
                label={t("containerResourcesPanel.removeIdMap")}
                icon={Trash2}
                destructive
                disabled={disabled}
                onClick={() => {
                  onChange({
                    ...idmap,
                    entries: idmap.entries.filter((_, j) => j !== i),
                  });
                }}
              />
            </div>
          ))}
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="gap-1.5"
            disabled={disabled}
            onClick={() => {
              onChange({
                ...idmap,
                entries: [
                  ...idmap.entries,
                  { type: "u", ct: "", host: "", count: "" },
                ],
              });
            }}
          >
            <Plus className="h-3.5 w-3.5" />{" "}
            {t("containerResourcesPanel.addIdMap")}
          </Button>
        </>
      )}
      {problem !== null && (
        <p className="text-[12.5px] text-destructive">
          {problem.kind === "pattern"
            ? t("containerResourcesPanel.idMapRefused")
            : t("containerResourcesPanel.idMapOverlap", {
                side: t(`containerResourcesPanel.idMapSide.${problem.side}`),
                type: problem.type === "u" ? "UID" : "GID",
                id: problem.id,
              })}
        </p>
      )}
      {privileged && used && (
        <p className="text-[12.5px] text-amber-700 dark:text-amber-400">
          {t("containerResourcesPanel.privilegedIgnoresIdMapping")}
        </p>
      )}
    </div>
  );
}

/**
 * Remove for a bind or device mount, which only root@pam may set: asked
 * first, as a token cannot put it back. Confirmed, it is staged for Save.
 */
export function RemoveMountButton({
  deviceKey,
  onRemove,
}: {
  deviceKey: string;
  onRemove: () => void;
}) {
  const { t } = useTranslation("vms");
  const [open, setOpen] = useState(false);
  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      <IconAction
        label={t("containerResourcesPanel.removeDeviceKey", { deviceKey })}
        icon={Trash2}
        destructive
        onClick={() => {
          setOpen(true);
        }}
      />
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {t("containerResourcesPanel.removeMountTitle", { deviceKey })}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {t("containerResourcesPanel.onlyRootPamCanAddItBack")}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>
            {t("containerResourcesPanel.cancel")}
          </AlertDialogCancel>
          <AlertDialogAction onClick={onRemove}>
            {t("containerResourcesPanel.remove")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

/**
 * A mount point a Save adds, as Proxmox's Add Mount Point and Attach have it
 * (lxc/MPEdit.js): its Mount Point ID, for a new volume the storage and the
 * size, and the options.
 */
export function NewMountFields({
  mount,
  onChange,
  keys,
  storages,
  offers,
  quotaAllowed,
  privileged,
}: {
  mount: NewMount;
  onChange: (mount: NewMount) => void;
  /** The mpN keys it may take, its own among them. */
  keys: string[];
  /** The storages a new volume may go on. */
  storages: string[];
  offers: MountPointOffers;
  quotaAllowed: boolean;
  privileged: boolean;
}) {
  const { t } = useTranslation("vms");
  const { from } = mount;
  const ids = [...keys].sort((a, b) => Number(a.slice(2)) - Number(b.slice(2)));
  return (
    <div className="space-y-3">
      <FieldGrid>
        <Field label={t("containerResourcesPanel.mountPointId")}>
          <select
            className={fieldSelectClass}
            value={mount.key}
            onChange={(e) => {
              onChange({ ...mount, key: e.target.value });
            }}
          >
            {ids.map((key) => (
              <option key={key} value={key}>
                {key}
              </option>
            ))}
          </select>
        </Field>
        {"storage" in from && (
          <>
            <Field label={t("containerResourcesPanel.storage")}>
              <select
                className={fieldSelectClass}
                value={from.storage}
                onChange={(e) => {
                  onChange({
                    ...mount,
                    from: { ...from, storage: e.target.value },
                  });
                }}
              >
                {from.storage === "" && <option value="">—</option>}
                {storages.map((s) => (
                  <option key={s} value={s}>
                    {s}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label={t("containerResourcesPanel.diskSizeGiB")}
              note={
                newVolumeSizeRefused(from.size) && (
                  <p className="mt-1 text-[12.5px] text-destructive">
                    {t("containerResourcesPanel.diskSizeRefused")}
                  </p>
                )
              }
            >
              <Input
                type="number"
                min={0.001}
                max={131072}
                step="any"
                value={from.size}
                onChange={(e) => {
                  onChange({
                    ...mount,
                    from: { ...from, size: e.target.value },
                  });
                }}
                className={fieldInputClass}
              />
            </Field>
          </>
        )}
      </FieldGrid>
      <ContainerMountPointFields
        deviceKey={mount.key}
        edit={mount.edit}
        onChange={(edit) => {
          onChange({ ...mount, edit });
        }}
        offers={offers}
        quotaAllowed={quotaAllowed}
        privileged={privileged}
      />
    </div>
  );
}
