import { useId, useState } from "react";
import { Trash2 } from "lucide-react";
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
  mountOptionsFor,
  mountPathProblem,
  newVolumeSizeRefused,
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
  disabled = false,
}: {
  deviceKey: string;
  edit: MountPointEdit;
  onChange: (edit: MountPointEdit) => void;
  offers: MountPointOffers;
  quotaAllowed: boolean;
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
}: {
  mount: NewMount;
  onChange: (mount: NewMount) => void;
  /** The mpN keys it may take, its own among them. */
  keys: string[];
  /** The storages a new volume may go on. */
  storages: string[];
  offers: MountPointOffers;
  quotaAllowed: boolean;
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
      />
    </div>
  );
}
