import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Badge } from "@/components/ui/badge";
import { Segmented } from "@/components/ui/segmented";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { EmptyState } from "@/components/EmptyState";
import { PageHeader } from "@/components/page/PageHeader";
import { Panel } from "@/components/page/Panel";
import { SettingRow, SettingsSection } from "@/components/page/Settings";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { KeyRound, Plus, Trash2, Plug, Loader2 } from "lucide-react";
import { AdminNav } from "../components/AdminNav";
import { ConnectionTestResult } from "../components/ConnectionTestResult";
import { ConfirmRequiredWarning } from "@/components/ConfirmRequiredWarning";
import { PrivateAddressWarning } from "@/components/PrivateAddressWarning";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  confirmDetailString,
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";

/** The backend's code for a cleartext OIDC callback (oidc.go). */
const INSECURE_OIDC_REDIRECT = "insecure_oidc_redirect_confirm_required";
/** The backend's code for an issuer on a private address (checkOIDCIssuer). */
const PRIVATE_ADDRESS = "private_address_confirm_required";
/** The backend's code for moving an issuer accounts are linked under (oidc.go). */
const ISSUER_CHANGE = "oidc_issuer_change_confirm_required";

/** The confirmations a save carries, each given at its own prompt. */
interface SaveAcks {
  insecureRedirect: boolean;
  privateAddress: boolean;
  issuerChange: boolean;
}
const NO_ACKS: SaveAcks = {
  insecureRedirect: false,
  privateAddress: false,
  issuerChange: false,
};

/**
 * A setting whose control runs the full width under its label: an issuer or
 * a callback URL does not fit the narrow control column.
 */
const WIDE = "sm:grid-cols-1";
import {
  useOIDCConfigs,
  useCreateOIDCConfig,
  useUpdateOIDCConfig,
  useDeleteOIDCConfig,
  useTestOIDCConnection,
  useResetAllSSOLinks,
} from "../api/oidc-queries";
import { useRoles } from "../api/rbac-queries";
import type {
  OIDCConfig,
  OIDCConfigRequest,
  OIDCTestResponse,
} from "@/types/api";

type ProviderPreset =
  "keycloak" | "authentik" | "azure" | "google" | "okta" | "custom";

const presets: Record<
  ProviderPreset,
  {
    labelKey: string;
    hintKey: string;
    defaults: Partial<OIDCConfigRequest>;
  }
> = {
  keycloak: {
    labelKey: "keycloak",
    hintKey: "oidcPage.hintKeycloak",
    defaults: {
      scopes: ["openid", "email", "profile"],
      email_claim: "email",
      display_name_claim: "name",
      groups_claim: "groups",
    },
  },
  authentik: {
    labelKey: "authentik",
    hintKey: "oidcPage.hintAuthentik",
    defaults: {
      scopes: ["openid", "email", "profile"],
      email_claim: "email",
      display_name_claim: "name",
      groups_claim: "groups",
    },
  },
  azure: {
    labelKey: "azureAD",
    hintKey: "oidcPage.hintAzure",
    defaults: {
      scopes: ["openid", "email", "profile"],
      email_claim: "email",
      display_name_claim: "name",
      groups_claim: "groups",
    },
  },
  google: {
    labelKey: "google",
    hintKey: "oidcPage.hintGoogle",
    defaults: {
      issuer_url: "https://accounts.google.com",
      scopes: ["openid", "email", "profile"],
      email_claim: "email",
      display_name_claim: "name",
      groups_claim: "",
    },
  },
  okta: {
    labelKey: "okta",
    hintKey: "oidcPage.hintOkta",
    defaults: {
      scopes: ["openid", "email", "profile", "groups"],
      email_claim: "email",
      display_name_claim: "name",
      groups_claim: "groups",
    },
  },
  custom: {
    labelKey: "customProvider",
    hintKey: "oidcPage.hintCustom",
    defaults: {},
  },
};

const emptyForm: OIDCConfigRequest = {
  name: "Default",
  enabled: false,
  issuer_url: "",
  client_id: "",
  client_secret: "",
  redirect_uri: "",
  scopes: ["openid", "email", "profile"],
  email_claim: "email",
  display_name_claim: "name",
  groups_claim: "groups",
  group_role_mapping: {},
  default_role_id: null,
  auto_provision: true,
  allowed_domains: [],
  relaxed_step_up: false,
};

function configToForm(cfg: OIDCConfig): OIDCConfigRequest {
  return {
    name: cfg.name,
    enabled: cfg.enabled,
    issuer_url: cfg.issuer_url,
    client_id: cfg.client_id,
    client_secret: "",
    redirect_uri: cfg.redirect_uri,
    scopes: cfg.scopes,
    email_claim: cfg.email_claim,
    display_name_claim: cfg.display_name_claim,
    groups_claim: cfg.groups_claim,
    group_role_mapping: cfg.group_role_mapping,
    default_role_id: cfg.default_role_id,
    auto_provision: cfg.auto_provision,
    allowed_domains: cfg.allowed_domains,
    relaxed_step_up: cfg.relaxed_step_up,
  };
}

export function OIDCPage() {
  const { t } = useTranslation("admin");
  const { data: configs, isLoading } = useOIDCConfigs();
  const { data: roles } = useRoles();
  const createConfig = useCreateOIDCConfig();
  const updateConfig = useUpdateOIDCConfig();

  // Confirm gates the backend answers a save with rather than saving: a
  // plain-http callback (the authorization code rides back on that URL, so off
  // loopback it crosses the network in the clear) and an issuer on a private
  // address. One shows at a time; acks are what the refused save carried, so
  // confirming the second keeps the first.
  const [redirectWarning, setRedirectWarning] =
    useState<ConfirmRequired | null>(null);
  const [acks, setAcks] = useState<SaveAcks>(NO_ACKS);
  // This page had no error display for create/update at all, so a refusal was
  // simply a Save button that did nothing.
  const [saveError, setSaveError] = useState<string | null>(null);
  const deleteConfig = useDeleteOIDCConfig();
  const testConnection = useTestOIDCConnection();
  const resetAllLinks = useResetAllSSOLinks();

  const [editingId, setEditingId] = useState<string | null>(null);
  const [form, setForm] = useState<OIDCConfigRequest>(emptyForm);
  const [isNew, setIsNew] = useState(false);
  const [providerPreset, setProviderPreset] =
    useState<ProviderPreset>("custom");
  // The last test's answer, or the prompt it was refused with, and the issuer it was about.
  const [tested, setTested] = useState<{
    issuer: string;
    result?: OIDCTestResponse;
    confirm?: ConfirmRequired;
  } | null>(null);

  // Group mapping rows
  const [mappingRows, setMappingRows] = useState<
    Array<{ group: string; roleId: string }>
  >([]);

  // Allowed domains as comma-separated text
  const [domainsText, setDomainsText] = useState("");

  // Scopes as comma-separated text
  const [scopesText, setScopesText] = useState("openid, email, profile");

  const activeConfig = configs?.find((c) => c.id === editingId);

  // The stored client secret is only ever sent to the issuer it was saved for
  // — the issuer names the token endpoint the secret is posted to — so moving
  // the issuer URL means re-entering it. The backend refuses the combination
  // outright (OIDCHandler.Update). A public client has no stored secret and is
  // not affected.
  const addressChanged =
    !isNew &&
    activeConfig != null &&
    activeConfig.client_secret_set &&
    form.issuer_url !== activeConfig.issuer_url;
  // Accounts stay bound to the issuer they linked under, so moving it leaves
  // each of them refused at sign-in until its link is reset.
  const linkedAccountsStranded =
    !isNew &&
    activeConfig != null &&
    activeConfig.linked_accounts > 0 &&
    form.issuer_url !== activeConfig.issuer_url
      ? t("oidcPage.linkedAccountsStranded", {
          count: activeConfig.linked_accounts,
        })
      : undefined;

  useEffect(() => {
    // Skip while a confirm is pending: re-seeding would replace the values the
    // operator is being asked about, so the confirm button would then submit
    // the config unchanged — silently discarding their edit while reporting
    // success.
    if (redirectWarning != null) return;
    if (activeConfig) {
      const f = configToForm(activeConfig);
      setForm(f);
      setMappingRows(
        Object.entries(activeConfig.group_role_mapping).map(
          ([group, roleId]) => ({ group, roleId }),
        ),
      );
      setDomainsText(activeConfig.allowed_domains.join(", "));
      setScopesText(activeConfig.scopes.join(", "));
    }
    // redirectWarning is read, not depended on, and deliberately absent from the
    // deps: including it would re-run this the moment the confirm clears,
    // re-seeding the form from the server and discarding the edit the operator
    // had just been asked to confirm.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeConfig]);

  // Clears the per-attempt feedback. The confirm in particular MUST be cleared
  // when the form switches configs: left mounted, its button would submit
  // whichever config is open now with an acknowledgement given for another.
  const clearFeedback = () => {
    setTested(null);
    setRedirectWarning(null);
    setSaveError(null);
  };

  const startNew = () => {
    const redirectUri = window.location.origin + "/api/v1/auth/oidc/callback";
    setForm({ ...emptyForm, redirect_uri: redirectUri });
    setMappingRows([]);
    setDomainsText("");
    setScopesText("openid, email, profile");
    setIsNew(true);
    setEditingId(null);
    clearFeedback();
    setProviderPreset("custom");
  };

  const startEdit = (cfg: OIDCConfig) => {
    setEditingId(cfg.id);
    setIsNew(false);
    clearFeedback();
  };

  const cancel = () => {
    setEditingId(null);
    setIsNew(false);
    clearFeedback();
  };

  const buildMappingFromRows = () => {
    const mapping: Record<string, string> = {};
    for (const row of mappingRows) {
      if (row.group && row.roleId) {
        mapping[row.group] = row.roleId;
      }
    }
    return mapping;
  };

  const parseDomains = (): string[] => {
    if (!domainsText.trim()) return [];
    return domainsText
      .split(",")
      .map((d) => d.trim())
      .filter(Boolean);
  };

  const parseScopes = (): string[] => {
    if (!scopesText.trim()) return ["openid", "email", "profile"];
    return scopesText
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
  };

  // Which config a save belongs to, so a mutation that settles after the
  // operator has switched configs cannot leave its prompt on a different one.
  const saveTarget = isNew ? null : editingId;

  // Both hooks opt out of the global error toast, because the open form shows
  // its failure itself; the save settles through its promise, so that one that
  // settles after the form has gone is toasted instead of lost (see
  // useSaveOutcome). Cancel does not wait for a save, and the page opens one
  // form after another, so a form is told apart by what it is: the new one, or
  // the id of the config being edited (null when there is none).
  const settle = useSaveOutcome(isNew ? "new" : editingId);

  const save = (given: SaveAcks) => {
    const data: OIDCConfigRequest = {
      ...form,
      group_role_mapping: buildMappingFromRows(),
      allowed_domains: parseDomains(),
      scopes: parseScopes(),
      ...(given.insecureRedirect
        ? { acknowledge_insecure_redirect: true }
        : {}),
      ...(given.privateAddress ? { allow_private_address: true } : {}),
      ...(given.issuerChange ? { acknowledge_issuer_change: true } : {}),
    };
    const target = saveTarget;
    // What a failure nobody is looking at names: the config as the operator
    // knows it, which is the stored name when an edit renames it.
    const stored = isNew ? undefined : activeConfig?.name;
    const named = stored ?? data.name;

    setSaveError(null);
    setAcks(given);
    if (
      !given.insecureRedirect &&
      !given.privateAddress &&
      !given.issuerChange
    ) {
      setRedirectWarning(null);
    }

    const onError = (err: unknown) => {
      const confirm = confirmRequiredFromError(
        err,
        [INSECURE_OIDC_REDIRECT, PRIVATE_ADDRESS, ISSUER_CHANGE],
        target,
      );
      if (confirm != null) {
        setRedirectWarning(confirm);
        return;
      }
      setRedirectWarning(null);
      setSaveError(
        err instanceof Error ? err.message : t("oidcPage.saveFailed"),
      );
    };

    // Not once the form has been left: either success would close, and clear
    // the prompt of, whichever form has been opened in its place.
    if (isNew) {
      settle(createConfig.mutateAsync(data), {
        action: t("oidcPage.creatingAction", { name: named }),
        onSuccess: () => {
          setIsNew(false);
          setRedirectWarning(null);
        },
        onError,
      });
    } else if (editingId) {
      settle(updateConfig.mutateAsync({ ...data, id: editingId }), {
        action: t("oidcPage.savingAction", { name: named }),
        onSuccess: () => {
          setEditingId(null);
          setRedirectWarning(null);
        },
        onError,
      });
    }
  };

  const handleSave = () => {
    save(NO_ACKS);
  };

  // The issuer in the form, saved or not, is all the test asks about. Its answer is shown only while
  // the form still names that issuer, so it never reads as one about a later edit.
  const shownTest = tested?.issuer === form.issuer_url ? tested : null;
  const handleTest = (allowPrivateAddress = false) => {
    const about = { issuer: form.issuer_url };
    setTested(null);
    settle(
      testConnection.mutateAsync({
        issuer_url: form.issuer_url,
        ...(editingId ? { config_id: editingId } : {}),
        ...(allowPrivateAddress ? { allow_private_address: true } : {}),
      }),
      {
        action: t("oidcPage.testingAction", {
          name: activeConfig?.name ?? form.name,
        }),
        onSuccess: (result) => {
          setTested({ ...about, result });
        },
        onError: (err) => {
          const confirm = confirmRequiredFromError(
            err,
            [PRIVATE_ADDRESS],
            saveTarget,
          );
          setTested(
            confirm != null
              ? { ...about, confirm }
              : {
                  ...about,
                  result: {
                    success: false,
                    message:
                      describeError(err) || t("authConfig.requestFailed"),
                  },
                },
          );
        },
      },
    );
  };

  const showForm = isNew || editingId;

  if (isLoading) {
    return (
      <div>
        <AdminNav />
        <div className="flex h-64 items-center justify-center text-muted-foreground">
          {t("loadingOIDC")}
        </div>
      </div>
    );
  }

  const total = configs?.length ?? 0;
  const enabledCount = configs?.filter((c) => c.enabled).length ?? 0;
  const saving = createConfig.isPending || updateConfig.isPending;
  const applyPreset = (key: ProviderPreset) => {
    setProviderPreset(key);
    if (key !== "custom") {
      const { defaults } = presets[key];
      setForm((prev) => ({ ...prev, ...defaults }));
      if (defaults.scopes) {
        setScopesText(defaults.scopes.join(", "));
      }
    }
  };

  return (
    <div>
      <AdminNav />
      <div className="space-y-5">
        <PageHeader
          help="authProviders"
          title={t("oidcSSO")}
          summary={
            total === 0
              ? t("oidcPage.summaryNone")
              : t("oidcPage.summary", { count: total, enabled: enabledCount })
          }
          actions={
            !showForm ? (
              <Button onClick={startNew}>
                <Plus className="h-4 w-4" />
                {t("authConfig.addConfiguration")}
              </Button>
            ) : undefined
          }
        />

        {/* Config list */}
        {!showForm && configs && configs.length > 0 && (
          <Panel flush>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("common:name")}</TableHead>
                  <TableHead>{t("oidcPage.issuer")}</TableHead>
                  <TableHead>{t("common:status")}</TableHead>
                  <TableHead className="w-32">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {configs.map((cfg) => (
                  <TableRow key={cfg.id}>
                    <TableCell className="whitespace-nowrap font-medium">
                      {cfg.name}
                    </TableCell>
                    <TableCell className="min-w-[14rem] break-all font-mono text-[13px] text-muted-foreground">
                      {cfg.issuer_url}
                    </TableCell>
                    <TableCell>
                      {cfg.enabled ? (
                        <Badge variant="healthy">{t("common:enabled")}</Badge>
                      ) : (
                        <span className="text-muted-foreground">
                          {t("common:disabled")}
                        </span>
                      )}
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center justify-end gap-1">
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => {
                            startEdit(cfg);
                          }}
                        >
                          {t("common:edit")}
                        </Button>
                        <Button
                          aria-label={t("authConfig.deleteLabel", {
                            name: cfg.name,
                          })}
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          onClick={() => {
                            if (confirm(t("deleteOIDCConfirm"))) {
                              deleteConfig.mutate(cfg.id);
                            }
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Panel>
        )}

        {!showForm && (!configs || configs.length === 0) && (
          <EmptyState
            icon={KeyRound}
            title={t("oidcPage.emptyTitle")}
            description={t("oidcPage.emptyDescription")}
          />
        )}

        {/* Edit/Create form */}
        {showForm && (
          <div className="max-w-3xl space-y-4">
            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
              <h2 className="text-lg font-semibold">
                {isNew ? t("oidcPage.newTitle") : t("oidcPage.editTitle")}
              </h2>
              {!isNew && activeConfig != null && (
                <span className="text-sm text-muted-foreground">
                  {activeConfig.name}
                </span>
              )}
            </div>

            <SettingsSection title={t("oidcPage.provider")}>
              <SettingRow
                className={WIDE}
                label={t("oidcPage.providerPreset")}
                description={t(presets[providerPreset].hintKey)}
              >
                {/* Full width, so the presets start at the label's edge. */}
                <div className="w-full">
                  <Segmented
                    aria-label={t("oidcPage.providerPreset")}
                    size="md"
                    value={providerPreset}
                    onValueChange={applyPreset}
                    // Pressing the current preset again re-applies its defaults.
                    onReselect={applyPreset}
                    options={(
                      Object.entries(presets) as Array<
                        [ProviderPreset, (typeof presets)[ProviderPreset]]
                      >
                    ).map(([key, preset]) => ({
                      value: key,
                      label: t(preset.labelKey),
                    }))}
                  />
                </div>
              </SettingRow>
              <SettingRow
                label={t("common:name")}
                description={t("authConfig.nameDescription")}
                htmlFor="oidc-name"
              >
                <Input
                  id="oidc-name"
                  value={form.name}
                  onChange={(e) => {
                    setForm({ ...form, name: e.target.value });
                  }}
                  placeholder={t("authConfig.namePlaceholder")}
                />
              </SettingRow>
              <SettingRow
                label={t("common:enabled")}
                description={t("oidcPage.enabledDescription")}
                htmlFor="oidc-enabled"
              >
                <Switch
                  id="oidc-enabled"
                  checked={form.enabled}
                  onCheckedChange={(enabled) => {
                    setForm({ ...form, enabled });
                  }}
                />
              </SettingRow>
            </SettingsSection>

            <SettingsSection title={t("oidcPage.client")}>
              <SettingRow
                className={WIDE}
                label={t("issuerUrl")}
                description={
                  [
                    linkedAccountsStranded,
                    addressChanged
                      ? t("oidcPage.issuerMoved")
                      : !isNew &&
                          activeConfig?.allow_private_address === true &&
                          form.issuer_url === activeConfig.issuer_url
                        ? t("oidcPage.issuerPrivateConfirmed")
                        : undefined,
                  ]
                    .filter(Boolean)
                    .join(" ") || undefined
                }
                htmlFor="oidc-issuer-url"
              >
                <Input
                  id="oidc-issuer-url"
                  className="font-mono"
                  value={form.issuer_url}
                  onChange={(e) => {
                    setForm({ ...form, issuer_url: e.target.value });
                  }}
                  placeholder="https://auth.example.com/realms/main"
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.discoveryEndpoint")}
                description={t("oidcPage.discoveryEndpointDescription")}
              >
                <Button
                  variant="outline"
                  onClick={() => {
                    handleTest();
                  }}
                  disabled={testConnection.isPending || form.issuer_url === ""}
                >
                  {testConnection.isPending ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : (
                    <Plug className="h-4 w-4" />
                  )}
                  {t("oidcPage.testDiscoveryEndpoint")}
                </Button>
                {shownTest?.result && (
                  <ConnectionTestResult result={shownTest.result} />
                )}
                {shownTest?.confirm && (
                  <PrivateAddressWarning
                    ip={confirmDetailString(shownTest.confirm, "ip") ?? ""}
                    url={form.issuer_url}
                    privateOnly
                    onConfirm={() => {
                      handleTest(true);
                    }}
                    onCancel={() => {
                      setTested(null);
                    }}
                    pending={testConnection.isPending}
                  />
                )}
              </SettingRow>
              <SettingRow label={t("clientId")} htmlFor="oidc-client-id">
                <Input
                  id="oidc-client-id"
                  className="font-mono"
                  value={form.client_id}
                  onChange={(e) => {
                    setForm({ ...form, client_id: e.target.value });
                  }}
                  placeholder="nexara"
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.clientSecret")}
                description={
                  !isNew && activeConfig?.client_secret_set
                    ? addressChanged
                      ? t("oidcPage.clientSecretRequired")
                      : t("authConfig.keepCurrent")
                    : undefined
                }
                htmlFor="oidc-client-secret"
              >
                <Input
                  id="oidc-client-secret"
                  type="password"
                  value={form.client_secret}
                  onChange={(e) => {
                    setForm({ ...form, client_secret: e.target.value });
                  }}
                  placeholder={
                    addressChanged
                      ? t("oidcPage.clientSecretReenter")
                      : !isNew && activeConfig?.client_secret_set
                        ? "********"
                        : t("oidcPage.clientSecret")
                  }
                  required={addressChanged}
                />
              </SettingRow>
              <SettingRow
                className={WIDE}
                label={t("redirectUri")}
                description={t("redirectUriHint")}
                htmlFor="oidc-redirect-uri"
              >
                <Input
                  id="oidc-redirect-uri"
                  className="font-mono"
                  value={form.redirect_uri}
                  onChange={(e) => {
                    setForm({ ...form, redirect_uri: e.target.value });
                  }}
                  placeholder={
                    window.location.origin + "/api/v1/auth/oidc/callback"
                  }
                />
              </SettingRow>
            </SettingsSection>

            <SettingsSection
              title={t("oidcPage.claims")}
              description={t("oidcPage.claimsDescription")}
            >
              <SettingRow
                label={t("oidcPage.emailClaim")}
                htmlFor="oidc-email-claim"
              >
                <Input
                  id="oidc-email-claim"
                  className="font-mono"
                  value={form.email_claim}
                  onChange={(e) => {
                    setForm({ ...form, email_claim: e.target.value });
                  }}
                  placeholder="email"
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.displayNameClaim")}
                htmlFor="oidc-display-name-claim"
              >
                <Input
                  id="oidc-display-name-claim"
                  className="font-mono"
                  value={form.display_name_claim}
                  onChange={(e) => {
                    setForm({ ...form, display_name_claim: e.target.value });
                  }}
                  placeholder="name"
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.groupsClaim")}
                htmlFor="oidc-groups-claim"
              >
                <Input
                  id="oidc-groups-claim"
                  className="font-mono"
                  value={form.groups_claim}
                  onChange={(e) => {
                    setForm({ ...form, groups_claim: e.target.value });
                  }}
                  placeholder="groups"
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.scopes")}
                description={t("oidcPage.commaSeparated")}
                htmlFor="oidc-scopes"
              >
                <Input
                  id="oidc-scopes"
                  className="font-mono"
                  value={scopesText}
                  onChange={(e) => {
                    setScopesText(e.target.value);
                  }}
                  placeholder="openid, email, profile"
                />
              </SettingRow>
            </SettingsSection>

            <SettingsSection title={t("oidcPage.accounts")}>
              <SettingRow
                label={t("oidcPage.autoProvision")}
                description={t("autoProvisionHint")}
                htmlFor="oidc-auto-provision"
              >
                <Switch
                  id="oidc-auto-provision"
                  checked={form.auto_provision}
                  onCheckedChange={(auto_provision) => {
                    setForm({ ...form, auto_provision });
                  }}
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.allowedDomains")}
                description={t("oidcPage.allowedDomainsDescription")}
                htmlFor="oidc-allowed-domains"
              >
                <Input
                  id="oidc-allowed-domains"
                  value={domainsText}
                  onChange={(e) => {
                    setDomainsText(e.target.value);
                  }}
                  placeholder="example.com, corp.example.com"
                />
              </SettingRow>
              <SettingRow
                label={t("oidcPage.relaxedStepUp")}
                description={t("oidcPage.relaxedStepUpDescription")}
                htmlFor="oidc-relaxed-step-up"
              >
                <Switch
                  id="oidc-relaxed-step-up"
                  checked={form.relaxed_step_up === true}
                  onCheckedChange={(relaxed_step_up) => {
                    setForm({ ...form, relaxed_step_up });
                  }}
                />
              </SettingRow>
              {!isNew && activeConfig != null && (
                <SettingRow
                  label={t("oidcPage.linkedAccounts")}
                  description={t("oidcPage.linkedAccountsDescription", {
                    count: activeConfig.linked_accounts,
                  })}
                >
                  <Button
                    variant="outline"
                    disabled={resetAllLinks.isPending}
                    onClick={() => {
                      if (confirm(t("oidcPage.resetAllLinksConfirm"))) {
                        resetAllLinks.mutate();
                      }
                    }}
                  >
                    {t("oidcPage.resetAllLinks")}
                  </Button>
                </SettingRow>
              )}
            </SettingsSection>

            <SettingsSection
              title={t("authConfig.groupToRoleMapping")}
              description={t("authConfig.groupToRoleMappingDescription")}
              actions={
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setMappingRows([...mappingRows, { group: "", roleId: "" }]);
                  }}
                >
                  <Plus className="h-3.5 w-3.5" />
                  {t("authConfig.addMapping")}
                </Button>
              }
            >
              {mappingRows.length === 0 ? (
                <p className="pb-3.5 pt-1 text-sm text-muted-foreground">
                  {t("oidcPage.noMappings")}
                </p>
              ) : (
                <div className="space-y-2 pb-3.5 pt-1">
                  {mappingRows.map((row, idx) => (
                    <div
                      key={idx}
                      className="flex flex-wrap items-center gap-2"
                    >
                      <Input
                        aria-label={t("oidcPage.mappingGroupLabel", {
                          index: idx + 1,
                        })}
                        className="min-w-0 flex-[2_1_14rem]"
                        value={row.group}
                        onChange={(e) => {
                          const updated = [...mappingRows];
                          updated[idx] = { ...row, group: e.target.value };
                          setMappingRows(updated);
                        }}
                        placeholder={t("oidcPage.groupPlaceholder")}
                      />
                      <Select
                        value={row.roleId}
                        onValueChange={(val) => {
                          const updated = [...mappingRows];
                          updated[idx] = { ...row, roleId: val };
                          setMappingRows(updated);
                        }}
                      >
                        <SelectTrigger
                          aria-label={t("authConfig.mappingRoleLabel", {
                            index: idx + 1,
                          })}
                          className="min-w-0 flex-[1_1_10rem]"
                        >
                          <SelectValue placeholder={t("selectRole")} />
                        </SelectTrigger>
                        <SelectContent>
                          {roles?.map((role) => (
                            <SelectItem key={role.id} value={role.id}>
                              {role.name}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Button
                        aria-label={t("authConfig.removeMappingLabel", {
                          mapping: row.group || String(idx + 1),
                        })}
                        variant="ghost"
                        size="icon"
                        className="text-muted-foreground hover:text-destructive"
                        onClick={() => {
                          setMappingRows(
                            mappingRows.filter((_, i) => i !== idx),
                          );
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  ))}
                </div>
              )}
              <SettingRow
                label={t("authConfig.defaultRole")}
                description={t("authConfig.defaultRoleDescription")}
                htmlFor="oidc-default-role"
              >
                <Select
                  value={form.default_role_id ?? "none"}
                  onValueChange={(val) => {
                    setForm({
                      ...form,
                      default_role_id: val === "none" ? null : val,
                    });
                  }}
                >
                  <SelectTrigger
                    id="oidc-default-role"
                    className="w-full sm:w-64"
                  >
                    <SelectValue placeholder={t("noDefaultRole")} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="none">{t("noDefaultRole")}</SelectItem>
                    {roles?.map((role) => (
                      <SelectItem key={role.id} value={role.id}>
                        {role.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </SettingRow>
            </SettingsSection>

            {redirectWarning != null &&
              redirectWarning.target === saveTarget &&
              redirectWarning.code === PRIVATE_ADDRESS && (
                <PrivateAddressWarning
                  ip={confirmDetailString(redirectWarning, "ip") ?? ""}
                  url={form.issuer_url}
                  privateOnly
                  onConfirm={() => {
                    save({ ...acks, privateAddress: true });
                  }}
                  onCancel={() => {
                    setRedirectWarning(null);
                  }}
                  pending={saving}
                />
              )}

            {redirectWarning != null &&
              redirectWarning.target === saveTarget &&
              redirectWarning.code === INSECURE_OIDC_REDIRECT && (
                <ConfirmRequiredWarning
                  title={t("oidcPage.cleartextCallbackTitle")}
                  message={t("oidcPage.cleartextCallbackMessage", {
                    message: redirectWarning.message,
                  })}
                  confirmLabel={t("oidcPage.cleartextCallbackConfirm")}
                  onConfirm={() => {
                    save({ ...acks, insecureRedirect: true });
                  }}
                  onCancel={() => {
                    setRedirectWarning(null);
                  }}
                  pending={saving}
                />
              )}

            {redirectWarning != null &&
              redirectWarning.target === saveTarget &&
              redirectWarning.code === ISSUER_CHANGE && (
                <ConfirmRequiredWarning
                  title={t("oidcPage.issuerChangeTitle")}
                  message={t("oidcPage.issuerChangeMessage", {
                    message: redirectWarning.message,
                  })}
                  confirmLabel={t("oidcPage.issuerChangeConfirm")}
                  onConfirm={() => {
                    save({ ...acks, issuerChange: true });
                  }}
                  onCancel={() => {
                    setRedirectWarning(null);
                  }}
                  pending={saving}
                />
              )}

            {saveError != null && (
              <p className="text-sm text-destructive">{saveError}</p>
            )}

            {/* Actions */}
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="outline" onClick={cancel}>
                {t("common:cancel")}
              </Button>
              <Button onClick={handleSave} disabled={saving}>
                {saving && <Loader2 className="h-4 w-4 animate-spin" />}
                {isNew ? t("common:create") : t("common:save")}
              </Button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
