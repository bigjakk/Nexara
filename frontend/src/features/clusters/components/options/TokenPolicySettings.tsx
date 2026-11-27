import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { SettingRow, SettingsSection } from "@/components/page/Settings";
import {
  tokenPolicyRequiresExpiry,
  type TokenPolicyFields,
} from "../../lib/dc-options";

type Flag = Exclude<keyof TokenPolicyFields, "max-lifetime">;

/**
 * The datacenter's API token policy, with the fields and rules of Proxmox's
 * editor (dc/OptionView.js): a maximum lifetime implies and locks Require
 * Expiration Date, and two settings apply only beside the one they extend.
 */
export function TokenPolicySettings({
  fields,
  onChange,
  fieldId,
  disabled,
}: {
  fields: TokenPolicyFields;
  onChange: <K extends keyof TokenPolicyFields>(
    key: K,
    value: TokenPolicyFields[K],
  ) => void;
  fieldId: (name: string) => string;
  disabled: boolean;
}) {
  const hasMaximum = fields["max-lifetime"].trim() !== "";
  const flag = (
    key: Flag,
    label: string,
    options: { checked?: boolean; locked?: boolean; description?: string } = {},
  ) => (
    <SettingRow
      label={label}
      description={options.description}
      htmlFor={fieldId(key)}
    >
      <Switch
        id={fieldId(key)}
        checked={options.checked ?? fields[key]}
        onCheckedChange={(v) => {
          onChange(key, v);
        }}
        disabled={disabled || options.locked === true}
      />
    </SettingRow>
  );
  return (
    <SettingsSection
      title="API token policy"
      description="Existing tokens stay valid; Proxmox checks the policy when a token is created or changed."
    >
      {flag("require-expiry", "Require expiration date", {
        checked: tokenPolicyRequiresExpiry(fields),
        locked: hasMaximum,
        ...(hasMaximum
          ? { description: "A maximum lifetime implies it." }
          : {}),
      })}
      <SettingRow label="Maximum lifetime" htmlFor={fieldId("max-lifetime")}>
        <Input
          id={fieldId("max-lifetime")}
          type="number"
          min={0.01}
          step="any"
          className="w-32"
          value={fields["max-lifetime"]}
          onChange={(e) => {
            onChange("max-lifetime", e.target.value);
          }}
          disabled={disabled}
          placeholder="No limit"
        />
        <span className="w-12 text-sm text-muted-foreground">days</span>
      </SettingRow>
      {flag("default-to-max-lifetime", "Default to max. lifetime", {
        locked: !hasMaximum,
        description:
          "Give tokens created without an expiration date the maximum lifetime instead of rejecting them.",
      })}
      {flag("disallow-expiry-extension", "Disallow extending expiration")}
      {flag(
        "allow-extension-on-regenerate",
        "Allow extension on regeneration",
        {
          locked: !fields["disallow-expiry-extension"],
          description:
            "Allow extending the expiration date of a token when its secret is regenerated at the same time.",
        },
      )}
      {flag("require-privilege-separation", "Require privilege separation")}
    </SettingsSection>
  );
}
