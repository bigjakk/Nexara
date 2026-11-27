import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Field, NativeSelect } from "@/components/page/Field";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";

/** The empty value of a single pick, as the select spells it. */
const NONE = "";

interface SDNPickerProps {
  id: string;
  /** The names offered; undefined when they cannot be read, which falls back
   *  to a text field so the setting can still be typed. */
  options: readonly string[] | undefined;
  /** One name, or a comma list with `multiple`. */
  value: string;
  onChange: (value: string) => void;
  multiple?: boolean;
  /** What no pick reads as: "All (No restrictions)", "None". A single pick
   *  offers it as its first item unless `required`. */
  emptyLabel: string;
  required?: boolean;
  disabled?: boolean;
  /** The name of a multiple pick's group of boxes, which no label points at. */
  label?: string;
}

const split = (value: string): string[] =>
  value
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

/**
 * A pick of SDN objects or nodes, as Proxmox's selectors offer them: one name
 * from a list, or several, each ticked. A name the value holds that the list
 * lacks is kept on offer, so opening an editor never drops it.
 */
export function SDNPicker({
  id,
  options,
  value,
  onChange,
  multiple = false,
  emptyLabel,
  required = false,
  disabled = false,
  label,
}: SDNPickerProps) {
  if (options === undefined) {
    return (
      <Input
        id={id}
        value={value}
        placeholder={emptyLabel}
        disabled={disabled}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
    );
  }
  const picked = multiple ? split(value) : value === NONE ? [] : [value];
  const offered = [...options, ...picked.filter((p) => !options.includes(p))];
  if (!multiple) {
    return (
      <NativeSelect
        id={id}
        value={value}
        disabled={disabled}
        // Radix's selects say so themselves; this one does too.
        data-disabled={disabled ? "" : undefined}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      >
        {(!required || value === NONE) && (
          <option value={NONE}>{emptyLabel}</option>
        )}
        {offered.map((name) => (
          <option key={name} value={name}>
            {name}
          </option>
        ))}
      </NativeSelect>
    );
  }
  const toggle = (name: string, on: boolean) => {
    const next = on ? [...picked, name] : picked.filter((p) => p !== name);
    onChange(offered.filter((n) => next.includes(n)).join(","));
  };
  return (
    <div id={id} role="group" aria-label={label} className="space-y-1.5">
      {offered.length === 0 ? null : (
        <div className="flex flex-wrap gap-x-4 gap-y-1.5">
          {offered.map((name) => (
            <div key={name} className="flex items-center gap-2">
              <Checkbox
                id={`${id}-${name}`}
                checked={picked.includes(name)}
                disabled={disabled}
                onCheckedChange={(state) => {
                  toggle(name, state === true);
                }}
              />
              <Label htmlFor={`${id}-${name}`} className="font-normal">
                {name}
              </Label>
            </div>
          ))}
        </div>
      )}
      {picked.length === 0 && (
        <p className="text-[12.5px] text-muted-foreground">{emptyLabel}</p>
      )}
    </div>
  );
}

interface SDNNodePickerProps {
  id: string;
  clusterId: string;
  value: string;
  onChange: (value: string) => void;
  multiple?: boolean;
  /** Defaults to Proxmox's "All (No restrictions)" for several, else None. */
  emptyLabel?: string;
  required?: boolean;
  disabled?: boolean;
  label?: string;
}

/** The cluster's nodes, as Proxmox's node selector offers them. */
export function SDNNodePicker({
  clusterId,
  multiple = false,
  emptyLabel,
  ...props
}: SDNNodePickerProps) {
  const { t } = useTranslation("networks");
  const nodes = useClusterNodes(clusterId);
  const names = nodes.isError
    ? undefined
    : (nodes.data ?? []).map((n) => n.name).sort();
  return (
    <SDNPicker
      {...props}
      multiple={multiple}
      options={names}
      emptyLabel={
        emptyLabel ?? (multiple ? t("sdnPicker.allNodes") : t("sdnPicker.none"))
      }
    />
  );
}

/** An external plugin's certificate fingerprint, as widget-toolkit's
 *  FingerprintField asks for it. */
export function FingerprintField({
  id,
  value,
  bad,
  onChange,
}: {
  id: string;
  value: string;
  bad: boolean;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation("networks");
  return (
    <Field
      label={t("sdnPluginDialog.fingerprint")}
      htmlFor={id}
      error={bad ? t("sdnPluginDialog.fingerprintRefused") : undefined}
    >
      <Input
        id={id}
        value={value}
        placeholder={t("sdnPluginDialog.fingerprintPlaceholder")}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
    </Field>
  );
}
