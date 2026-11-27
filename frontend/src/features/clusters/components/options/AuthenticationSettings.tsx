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
  const idChanged =
    storedWebAuthnId !== "" && webauthn.id.trim() !== storedWebAuthnId;
  return (
    <SettingsSection
      title="Authentication"
      description="The second factors of Proxmox's own sign-in. U2F is deprecated, use WebAuthn; WebAuthn requires using a trusted certificate."
    >
      <SettingRow
        label="U2F AppID"
        description="Changing an AppID breaks existing U2F registrations."
        htmlFor={fieldId("u2f-appid")}
      >
        <Input
          id={fieldId("u2f-appid")}
          value={u2f.appid}
          onChange={(e) => {
            onU2FChange("appid", e.target.value);
          }}
          disabled={disabled}
          placeholder="Defaults to origin"
        />
      </SettingRow>
      <SettingRow label="U2F origin" htmlFor={fieldId("u2f-origin")}>
        <Input
          id={fieldId("u2f-origin")}
          value={u2f.origin}
          onChange={(e) => {
            onU2FChange("origin", e.target.value);
          }}
          disabled={disabled}
          placeholder="Defaults to requesting host URI"
        />
      </SettingRow>
      <SettingRow
        label="WebAuthn name"
        description="Required with any WebAuthn setting."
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
      <SettingRow label="WebAuthn origin" htmlFor={fieldId("webauthn-origin")}>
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
        label="WebAuthn ID"
        description="The domain name, without protocol, port or path. Required with any WebAuthn setting."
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
            Changing the ID breaks existing WebAuthn TFA entries.
          </p>
        )}
        {!webAuthnIdFitsOrigin(webauthn) && (
          <p className="flex w-full items-start gap-1.5 text-xs text-amber-700 dark:text-amber-400">
            <AlertTriangle className="mt-px h-3.5 w-3.5 shrink-0" />
            The ID should be the origin's host name or a domain it is under.
          </p>
        )}
      </SettingRow>
    </SettingsSection>
  );
}
