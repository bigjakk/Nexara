import { useId, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import {
  SettingRow,
  SettingsFooter,
  SettingsSection,
} from "@/components/page/Settings";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { PBS_LANGUAGES } from "./lib/languages";
import {
  buildLocation,
  parseLocation,
  type LocationFields,
} from "@/features/clusters/lib/node-options";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import {
  usePBSNodeOptions,
  usePBSWebAuthn,
  useUpdatePBSNodeOptions,
  type PBSNodeConfig,
  type PBSNodeOptionsUpdate,
} from "./api/system-queries";
import { CONSENT_TEXT_MAX, decodeConsent, encodeConsent } from "./lib/consent";

const DEFAULT_LANG = "__default__";

interface Draft {
  httpProxy: string;
  emailFrom: string;
  lang: string;
  consent: string;
  location: LocationFields;
}

function draftOf(config: PBSNodeConfig): Draft {
  const parsed = parseLocation(config.location ?? "");
  return {
    httpProxy: config["http-proxy"] ?? "",
    emailFrom: config["email-from"] ?? "",
    lang: config["default-lang"] ?? "",
    consent: decodeConsent(config["consent-text"] ?? ""),
    location: parsed.ok
      ? parsed.fields
      : { latitude: "", longitude: "", name: "" },
  };
}

/** Whether a location draft is one PBS takes: both coordinates, in range, or none at all. */
function locationProblem(l: LocationFields): boolean {
  if (l.latitude === "" && l.longitude === "" && l.name === "") return false;
  const lat = Number(l.latitude);
  const lon = Number(l.longitude);
  return (
    l.latitude.trim() === "" ||
    l.longitude.trim() === "" ||
    !(lat >= -90 && lat <= 90) ||
    !(lon >= -180 && lon <= 180)
  );
}

/**
 * The Other tab's General options, as PBS's node options grid shows them: HTTP
 * proxy, Email from address, Default Language, Consent Text and, from 4.2.1,
 * Location. Only a changed option is sent, an emptied one as a clear, with the
 * save token of the read the form came from.
 */
export function PBSOtherTab({ pbsId }: { pbsId: string }) {
  return (
    <div className="space-y-6">
      <PBSGeneralOptions pbsId={pbsId} />
      <WebAuthnSettings pbsId={pbsId} />
    </div>
  );
}

function PBSGeneralOptions({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-system");
  const query = usePBSNodeOptions(pbsId);
  if (query.data === undefined) {
    return isPBSRefusal(query.error) ? (
      <PBSPrivilegeNotice error={query.error} />
    ) : (
      <QueryStateNotice
        query={query}
        subject={t("other.subject")}
        empty={null}
      />
    );
  }
  // Keyed on the read, so a fresh one (after a save, or a change made in PBS)
  // starts the form again from what is stored.
  return (
    <GeneralOptions
      key={query.data.save_token}
      pbsId={pbsId}
      config={query.data.config}
      token={query.data.save_token}
    />
  );
}

/** PBS's WebAuthn TFA panel: Relying Party, Origin and ID, read-only (root@pam changes them in PBS). */
function WebAuthnSettings({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-system");
  const query = usePBSWebAuthn(pbsId);
  const config = query.data;
  const notConfigured = t("webauthn.notConfigured");
  return (
    <SettingsSection
      title={t("webauthn.title")}
      description={t("webauthn.description")}
    >
      {config === undefined ? (
        <QueryStateNotice
          query={query}
          subject={t("webauthn.subject")}
          empty={null}
        />
      ) : (
        (
          [
            [t("webauthn.rp"), config.rp],
            [t("webauthn.origin"), config.origin],
            [t("webauthn.id"), config.id],
          ] as const
        ).map(([label, value]) => (
          <SettingRow key={label} label={label}>
            <span className="text-sm">
              {value === undefined || value === "" ? notConfigured : value}
            </span>
          </SettingRow>
        ))
      )}
    </SettingsSection>
  );
}

function GeneralOptions({
  pbsId,
  config,
  token,
}: {
  pbsId: string;
  config: PBSNodeConfig;
  token: string;
}) {
  const { t } = useTranslation("pbs-system");
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  const update = useUpdatePBSNodeOptions(pbsId);
  const settle = useSaveOutcome();
  const base = useMemo(() => draftOf(config), [config]);
  const [draft, setDraft] = useState<Draft>(base);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const idPrefix = useId();
  const id = (name: string) => `${idPrefix}-${name}`;
  const canEdit = can.server("manage", "pbs");
  const showLocation = pbsOffers(version, PBS_FEATURES.NODE_LOCATION);
  const showConsent = pbsOffers(version, PBS_FEATURES.CONSENT_TEXT);
  const set = <K extends keyof Draft>(key: K, value: Draft[K]) => {
    setDraft((d) => ({ ...d, [key]: value }));
  };

  const consentTooLong =
    showConsent && encodeConsent(draft.consent).length > CONSENT_TEXT_MAX;
  const badLocation = showLocation && locationProblem(draft.location);

  // Only what changed, an emptied option as a clear.
  const change = useMemo(() => {
    const body: PBSNodeOptionsUpdate = { save_token: token };
    const clear: string[] = [];
    const text = (
      key: "http-proxy" | "email-from",
      now: string,
      was: string,
    ) => {
      if (now === was) return;
      if (now === "") clear.push(key);
      else body[key] = now;
    };
    text("http-proxy", draft.httpProxy.trim(), base.httpProxy);
    text("email-from", draft.emailFrom.trim(), base.emailFrom);
    if (draft.lang !== base.lang) {
      if (draft.lang === "") clear.push("default-lang");
      else body["default-lang"] = draft.lang;
    }
    if (showConsent && draft.consent !== base.consent) {
      if (draft.consent === "") clear.push("consent-text");
      else body["consent-text"] = encodeConsent(draft.consent);
    }
    const loc = draft.location;
    const was = base.location;
    if (
      showLocation &&
      (loc.latitude !== was.latitude ||
        loc.longitude !== was.longitude ||
        loc.name !== was.name)
    ) {
      const built = buildLocation(loc, config.location ?? "");
      if (built === "") clear.push("location");
      else body.location = built;
    }
    if (clear.length > 0) body.delete = clear;
    return Object.keys(body).length > 1 ? body : null;
  }, [draft, base, token, showLocation, showConsent, config.location]);

  const save = () => {
    if (change === null || pending || badLocation || consentTooLong) return;
    setPending(true);
    setError("");
    settle(update.mutateAsync(change), {
      action: t("other.saving"),
      onSuccess: () => {
        setPending(false);
        toast.success(t("other.saved"));
      },
      onError: (e) => {
        setPending(false);
        setError(
          e instanceof ApiClientError && e.status === 409
            ? t("other.changed")
            : describeError(e),
        );
      },
    });
  };

  const field = (name: string, label: string, description?: string) => ({
    label,
    description,
    htmlFor: id(name),
  });

  return (
    <SettingsSection
      title={t("other.title")}
      description={t("other.description")}
    >
      <SettingRow
        {...field("proxy", t("other.httpProxy"), t("other.httpProxyHelp"))}
      >
        <Input
          id={id("proxy")}
          value={draft.httpProxy}
          placeholder="http://proxy.example.com:3128"
          disabled={!canEdit || pending}
          onChange={(e) => {
            set("httpProxy", e.target.value);
          }}
        />
      </SettingRow>
      <SettingRow
        {...field("email", t("other.emailFrom"), t("other.emailFromHelp"))}
      >
        <Input
          id={id("email")}
          value={draft.emailFrom}
          placeholder="root@$hostname"
          disabled={!canEdit || pending}
          onChange={(e) => {
            set("emailFrom", e.target.value);
          }}
        />
      </SettingRow>
      <SettingRow {...field("lang", t("other.language"))}>
        <Select
          value={draft.lang === "" ? DEFAULT_LANG : draft.lang}
          onValueChange={(v) => {
            set("lang", v === DEFAULT_LANG ? "" : v);
          }}
          disabled={!canEdit || pending}
        >
          <SelectTrigger id={id("lang")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={DEFAULT_LANG}>
              {t("other.languageDefault")}
            </SelectItem>
            {PBS_LANGUAGES.map(([v, label]) => (
              <SelectItem key={v} value={v}>
                {label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </SettingRow>
      {showConsent && (
        <SettingRow
          {...field("consent", t("other.consent"), t("other.consentHelp"))}
        >
          <Textarea
            id={id("consent")}
            value={draft.consent}
            rows={4}
            disabled={!canEdit || pending}
            aria-invalid={consentTooLong ? true : undefined}
            onChange={(e) => {
              set("consent", e.target.value);
            }}
          />
          {consentTooLong && (
            <p className="w-full text-xs text-destructive">
              {t("other.consentTooLong")}
            </p>
          )}
        </SettingRow>
      )}
      {showLocation &&
        (
          [
            [
              "name",
              t("other.locationName"),
              t("other.locationHelp"),
              "Optional",
            ],
            ["latitude", t("other.latitude"), undefined, "12.5"],
            ["longitude", t("other.longitude"), undefined, "-45.25"],
          ] as const
        ).map(([key, label, help, placeholder]) => (
          <SettingRow key={key} {...field(`loc-${key}`, label, help)}>
            <Input
              id={id(`loc-${key}`)}
              value={draft.location[key]}
              placeholder={placeholder}
              disabled={!canEdit || pending}
              onChange={(e) => {
                set("location", { ...draft.location, [key]: e.target.value });
              }}
            />
          </SettingRow>
        ))}
      {badLocation && (
        <p role="alert" className="pt-2 text-sm text-destructive">
          {t("other.locationInvalid")}
        </p>
      )}
      {canEdit && (
        <SettingsFooter>
          {error !== "" && (
            <p role="alert" className="mr-auto text-sm text-destructive">
              {error}
            </p>
          )}
          <Button
            onClick={save}
            disabled={
              change === null || pending || badLocation || consentTooLong
            }
          >
            {pending ? t("other.savingButton") : t("other.save")}
          </Button>
        </SettingsFooter>
      )}
    </SettingsSection>
  );
}
