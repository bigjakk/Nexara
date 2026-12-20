import { useTranslation } from "react-i18next";
import { AlertTriangle } from "lucide-react";
import { Input } from "@/components/ui/input";
import { SettingRow, SettingsSection } from "@/components/page/Settings";
import {
  webAuthnIdFitsOrigin,
  type U2FFields,
  type WebAuthnFields,
} from "../../lib/dc-options";

/**
 * U2F and WebAuthn, the second factors of Proxmox's own sign-in, with the
 * fields and notes of Proxmox's editors (dc/OptionView.js). There is no
 * Auto-fill: it takes the browser's host name, which here is Nexara's.
 */
export function AuthenticationSettings({
  u2f,
  webauthn,
  storedWebAuthnId,
  onU2FChange,
  onWebAuthnChange,
  fieldId,
  disabled,
}: {
  u2f: U2FFields;
  webauthn: WebAuthnFields;
  /** The ID as stored: the WebAuthn entries made under it break once it changes. */
  storedWebAuthnId: string;
  onU2FChange: (key: keyof U2FFields, value: string) => void;
  onWebAuthnChange: (key: keyof WebAuthnFields, value: string) => void;
  fieldId: (name: string) => string;
  disabled: boolean;
}) {
  const { t } = useTranslation("clusters");
  const idChanged =
    storedWebAuthnId !== "" && webauthn.id.trim() !== storedWebAuthnId;
  return (
    <SettingsSection
      title={t("authenticationSettings.authentication")}
      description={t("authenticationSettings.theSecondFactorsOfProxmox")}
    >
      <SettingRow
        label={t("authenticationSettings.u2fAppid")}
        description={t("authenticationSettings.changingAnAppidBreaksExisting")}
        htmlFor={fieldId("u2f-appid")}
      >
        <Input
          id={fieldId("u2f-appid")}
          value={u2f.appid}
          onChange={(e) => {
            onU2FChange("appid", e.target.value);
          }}
          disabled={disabled}
          placeholder={t("authenticationSettings.defaultsToOrigin")}
        />
      </SettingRow>
      <SettingRow
        label={t("authenticationSettings.u2fOrigin")}
        htmlFor={fieldId("u2f-origin")}
      >
        <Input
          id={fieldId("u2f-origin")}
          value={u2f.origin}
          onChange={(e) => {
            onU2FChange("origin", e.target.value);
          }}
          disabled={disabled}
          placeholder={t("authenticationSettings.defaultsToRequestingHostUri")}
        />
      </SettingRow>
      <SettingRow
        label={t("authenticationSettings.webauthnName")}
        description={t("authenticationSettings.requiredWithAnyWebauthnSetting")}
        htmlFor={fieldId("webauthn-rp")}
      >
        <Input
          id={fieldId("webauthn-rp")}
          value={webauthn.rp}
          onChange={(e) => {
            onWebAuthnChange("rp", e.target.value);
          }}
          disabled={disabled}
        />
      </SettingRow>
      <SettingRow
        label={t("authenticationSettings.webauthnOrigin")}
        htmlFor={fieldId("webauthn-origin")}
      >
        <Input
          id={fieldId("webauthn-origin")}
          value={webauthn.origin}
          onChange={(e) => {
            onWebAuthnChange("origin", e.target.value);
          }}
          disabled={disabled}
          placeholder="https://pve.example.com:8006"
        />
      </SettingRow>
      <SettingRow
        label={t("authenticationSettings.webauthnId")}
        description={t("authenticationSettings.theDomainNameWithoutProtocol")}
        htmlFor={fieldId("webauthn-id")}
      >
        <Input
          id={fieldId("webauthn-id")}
          value={webauthn.id}
          onChange={(e) => {
            onWebAuthnChange("id", e.target.value);
          }}
          disabled={disabled}
        />
        {idChanged && (
          <p className="flex w-full items-start gap-1.5 text-xs text-amber-700 dark:text-amber-400">
            <AlertTriangle className="mt-px h-3.5 w-3.5 shrink-0" />
            {t("authenticationSettings.changingTheIdBreaksExisting")}
          </p>
        )}
        {!webAuthnIdFitsOrigin(webauthn) && (
          <p className="flex w-full items-start gap-1.5 text-xs text-amber-700 dark:text-amber-400">
            <AlertTriangle className="mt-px h-3.5 w-3.5 shrink-0" />
            {t("authenticationSettings.theIdShouldBeTheOrigin")}
          </p>
        )}
      </SettingRow>
    </SettingsSection>
  );
}
