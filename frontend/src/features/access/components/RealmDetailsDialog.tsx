import type { ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { PropertyList, PropertyRow } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import { parsePropString } from "@/features/clusters/lib/prop-string";

import {
  type AccessDomainDetail,
  useAccessDomain,
} from "../api/access-queries";
import { errorMessage } from "./accessSaves";

/** Proxmox's names for its LDAP modes (dc/AuthEditLDAP.js). */
const MODE_LABELS: Record<string, string> = {
  ldap: "LDAP",
  "ldap+starttls": "STARTTLS",
  ldaps: "LDAPS",
};

/** The realm types whose editor has Proxmox's TFA selector (Utils.js authSchema). */
const TFA_REALM_TYPES = new Set(["ad", "ldap", "pam", "pve"]);

interface Row {
  label: string;
  value: ReactNode;
}

/**
 * One realm's configuration, read-only, under the labels Proxmox's realm editor
 * gives its type (pve-manager dc/AuthEditBase.js, AuthEditLDAP.js,
 * AuthEditAD.js, AuthEditOpenId.js, form/TFASelector.js). Its secrets never
 * reach the page: their rows say Proxmox keeps them.
 */
export function RealmDetailsDialog({
  clusterId,
  realm,
  onClose,
}: {
  clusterId: string;
  realm: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const query = useAccessDomain(clusterId, realm);
  const sections = query.data ? realmSections(query.data, t) : [];

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("realms.details.title", { realm })}</DialogTitle>
          <DialogDescription>
            {t("realms.details.description")}
          </DialogDescription>
        </DialogHeader>
        {query.data !== undefined ? (
          sections.map((section) => (
            <section key={section.title} className="space-y-2">
              <h3 className="text-sm font-medium">{section.title}</h3>
              <PropertyList>
                {section.rows.map((row) => (
                  <PropertyRow key={row.label} label={row.label}>
                    {row.value}
                  </PropertyRow>
                ))}
              </PropertyList>
            </section>
          ))
        ) : query.isError ? (
          <p role="alert" className="text-sm text-destructive">
            {errorMessage(query.error, t("realms.details.loadFailed"))}
          </p>
        ) : (
          <Skeleton className="h-32 w-full" />
        )}
      </DialogContent>
    </Dialog>
  );
}

type T = TFunction<"access">;

/** The dialog's sections for a realm: General, and Sync Options for LDAP and AD. */
function realmSections(
  d: AccessDomainDetail,
  t: T,
): { title: string; rows: Row[] }[] {
  const text = (v: string | undefined, empty = "—") =>
    v === undefined || v === "" ? empty : v;
  const yesNo = (v: boolean | undefined, byDefault: boolean) =>
    (v ?? byDefault) ? t("common:yes") : t("common:no");
  const kept = (
    <span className="text-muted-foreground">{t("realms.details.kept")}</span>
  );
  const type = d.type ?? "";
  const general: Row[] = [
    { label: t("realms.realm"), value: d.realm },
    { label: t("realms.type"), value: typeLabel(type, t) },
  ];

  if (type === "ldap" || type === "ad") {
    // Proxmox's editor reads the deprecated secure flag as a mode (onSetValues).
    const mode =
      d.mode ??
      (d.secure === undefined ? undefined : d.secure ? "ldaps" : "ldap");
    general.push(
      ...(type === "ad"
        ? [
            { label: t("realms.details.domain"), value: text(d.domain) },
            {
              label: t("realms.details.caseSensitive"),
              value: yesNo(d["case-sensitive"], true),
            },
          ]
        : [
            { label: t("realms.details.baseDn"), value: text(d.base_dn) },
            { label: t("realms.details.userAttr"), value: text(d.user_attr) },
          ]),
      { label: t("realms.details.server"), value: text(d.server1) },
      { label: t("realms.details.fallbackServer"), value: text(d.server2) },
      {
        label: t("realms.details.port"),
        value: d.port === undefined ? t("realms.details.default") : d.port,
      },
      {
        label: t("realms.details.mode"),
        value:
          mode === undefined
            ? t("realms.details.defaultMode")
            : (MODE_LABELS[mode] ?? mode),
      },
      { label: t("realms.details.verify"), value: yesNo(d.verify, false) },
    );
  }

  if (type === "openid") {
    general.push(
      { label: t("realms.details.issuerUrl"), value: text(d["issuer-url"]) },
      { label: t("realms.details.clientId"), value: text(d["client-id"]) },
      { label: t("realms.details.clientKey"), value: kept },
      {
        label: t("realms.details.scopes"),
        value: text(d.scopes, t("realms.details.defaultScopes")),
      },
      {
        label: t("realms.details.autocreate"),
        value: yesNo(d.autocreate, false),
      },
      {
        label: t("realms.details.usernameClaim"),
        value: text(d["username-claim"], t("realms.details.default")),
      },
      {
        label: t("realms.details.groupsAutocreate"),
        value: yesNo(d["groups-autocreate"], false),
      },
      {
        label: t("realms.details.groupsClaim"),
        value: text(d["groups-claim"], t("realms.details.defaultNone")),
      },
      {
        label: t("realms.details.groupsOverwrite"),
        value: yesNo(d["groups-overwrite"], false),
      },
      {
        label: t("realms.details.prompt"),
        value: text(d.prompt, t("realms.details.promptDefault")),
      },
      { label: t("realms.details.acrValues"), value: text(d["acr-values"]) },
      {
        label: t("realms.details.queryUserinfo"),
        value: yesNo(d["query-userinfo"], true),
      },
      { label: t("realms.details.audiences"), value: text(d.audiences) },
    );
  }

  if (TFA_REALM_TYPES.has(type)) {
    const opts = d.tfa_options ?? {};
    general.push({
      label: t("realms.details.requireTfa"),
      value:
        d.tfa === "oath"
          ? "OATH/TOTP"
          : d.tfa === "yubico"
            ? "Yubico"
            : t("common:none"),
    });
    if (d.tfa === "oath") {
      general.push(
        {
          label: t("realms.details.timeStep"),
          value: opts.step ?? t("realms.details.defaultStep"),
        },
        {
          label: t("realms.details.secretLength"),
          value: opts.digits ?? t("realms.details.defaultDigits"),
        },
      );
    } else if (d.tfa === "yubico") {
      general.push(
        { label: "Yubico API Id", value: text(opts.id) },
        { label: "Yubico API Key", value: kept },
        { label: "Yubico URL", value: text(opts.url) },
      );
    }
  }

  general.push(
    { label: t("realms.default"), value: yesNo(d.default, false) },
    { label: t("realms.comment"), value: text(d.comment) },
  );
  const sections = [{ title: t("realms.details.general"), rows: general }];
  if (type === "ldap" || type === "ad") {
    sections.push({
      title: t("realms.details.syncOptions"),
      rows: syncRows(d, t, text, kept),
    });
  }
  return sections;
}

/** The Sync Options tab of an LDAP or AD realm (PVE.panel.LDAPSyncInputPanel). */
function syncRows(
  d: AccessDomainDetail,
  t: T,
  text: (v: string | undefined, empty?: string) => string,
  kept: ReactNode,
): Row[] {
  const attrs = parsePropString(d.sync_attributes);
  const defaults = parsePropString(d["sync-defaults-options"]);
  const scopes: Record<string, string> = {
    users: t("realms.details.scopeUsers"),
    groups: t("realms.details.scopeGroups"),
    both: t("realms.details.scopeBoth"),
  };
  const scope = defaults["scope"];
  const enableNew = defaults["enable-new"];
  const vanished = (defaults["remove-vanished"] ?? "")
    .split(";")
    .filter((v) => v !== "" && v !== "none");
  const vanishedLabels: Record<string, string> = {
    acl: t("realms.details.vanishedAcl"),
    entry: t("realms.details.vanishedEntry"),
    properties: t("realms.details.vanishedProperties"),
  };
  return [
    { label: t("realms.details.bindUser"), value: text(d.bind_dn) },
    { label: t("realms.details.bindPassword"), value: kept },
    { label: t("realms.details.emailAttr"), value: text(attrs["email"]) },
    {
      label: t("realms.details.groupNameAttr"),
      value: text(d.group_name_attr),
    },
    {
      label: t("realms.details.scope"),
      value: scope === undefined ? t("common:none") : (scopes[scope] ?? scope),
    },
    { label: t("realms.details.userClasses"), value: text(d.user_classes) },
    { label: t("realms.details.groupClasses"), value: text(d.group_classes) },
    { label: t("realms.details.userFilter"), value: text(d.filter) },
    { label: t("realms.details.groupFilter"), value: text(d.group_filter) },
    {
      label: t("realms.details.enableNew"),
      value:
        enableNew === undefined
          ? t("realms.details.yesDefault")
          : enableNew === "0"
            ? t("common:no")
            : t("common:yes"),
    },
    {
      label: t("realms.details.removeVanished"),
      value:
        vanished.length === 0
          ? t("common:none")
          : vanished.map((v) => vanishedLabels[v] ?? v).join(", "),
    },
  ];
}

/** Proxmox's name for a realm type (Utils.js authSchema). */
function typeLabel(type: string, t: T): string {
  switch (type) {
    case "ad":
      return t("realms.details.typeAd");
    case "ldap":
      return t("realms.details.typeLdap");
    case "openid":
      return t("realms.details.typeOpenid");
    case "pam":
      return "Linux PAM";
    case "pve":
      return t("realms.details.typePve");
    default:
      return type || "—";
  }
}
