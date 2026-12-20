import { useTranslation } from "react-i18next";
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
  const { t } = useTranslation("clusters");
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
      title={t("tokenPolicySettings.apiTokenPolicy")}
      description={t("tokenPolicySettings.existingTokensStayValidProxmox")}
    >
      {flag("require-expiry", t("tokenPolicySettings.requireExpirationDate"), {
        checked: tokenPolicyRequiresExpiry(fields),
        locked: hasMaximum,
        ...(hasMaximum
          ? { description: t("tokenPolicySettings.aMaximumLifetimeImpliesIt") }
          : {}),
      })}
      <SettingRow
        label={t("tokenPolicySettings.maximumLifetime")}
        htmlFor={fieldId("max-lifetime")}
      >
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
          placeholder={t("tokenPolicySettings.noLimit")}
        />
        <span className="w-12 text-sm text-muted-foreground">
          {t("tokenPolicySettings.days")}
        </span>
      </SettingRow>
      {flag(
        "default-to-max-lifetime",
        t("tokenPolicySettings.defaultToMaxLifetime"),
        {
          locked: !hasMaximum,
          description: t("tokenPolicySettings.giveTokensCreatedWithoutAn"),
        },
      )}
      {flag(
        "disallow-expiry-extension",
        t("tokenPolicySettings.disallowExtendingExpiration"),
      )}
      {flag(
        "allow-extension-on-regenerate",
        t("tokenPolicySettings.allowExtensionOnRegeneration"),
        {
          locked: !fields["disallow-expiry-extension"],
          description: t("tokenPolicySettings.allowExtendingTheExpirationDate"),
        },
      )}
      {flag(
        "require-privilege-separation",
        t("tokenPolicySettings.requirePrivilegeSeparation"),
      )}
    </SettingsSection>
  );
}
