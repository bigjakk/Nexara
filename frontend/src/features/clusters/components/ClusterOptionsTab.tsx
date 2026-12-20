import { useState, useEffect, useCallback, useId } from "react";
import { ClusterInformation } from "./ClusterInformation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { MarkdownNotes } from "@/components/MarkdownNotes";
import { NotesEditDialog } from "@/components/NotesEditDialog";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent } from "@/components/ui/tabs";
import { Segmented } from "@/components/ui/segmented";
import { Panel } from "@/components/page/Panel";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  SettingRow,
  SettingsFooter,
  SettingsSection,
} from "@/components/page/Settings";
import { HistoryTabContent } from "@/features/history/components/HistoryTab";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { AlertTriangle, CheckCircle2, Pencil, Save } from "lucide-react";
import { ApiClientError } from "@/lib/api-client";
import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useClusterOptions,
  useUpdateClusterOptions,
  useClusterDescription,
  useUpdateClusterDescription,
  useClusterTags,
  useUpdateClusterTags,
  useClusterJoinInfo,
  useCorosyncNodes,
} from "../api/cluster-options-queries";
import type { ClusterOptions } from "../api/cluster-options-queries";
import { useClusterNodes } from "../api/cluster-queries";
import { notesReadRefusal } from "../api/node-options-queries";
import {
  parsePropString,
  propStringsEqual,
  replaceOwnedKeys,
  serializePropString,
} from "../lib/prop-string";
import {
  changedTagsParams,
  parseTagStyle,
  parseUserTagAccess,
  tagStyleProblem,
  type TagStyleForm,
} from "../lib/tag-options";
import {
  CONSOLE_DEFAULT_LABEL,
  CONSOLE_VIEWERS,
  consentTextOf,
  consentTextValue,
  datacenterOptionOffered,
  fieldsEqual,
  KEYBOARD_LAYOUTS,
  LANGUAGE_DEFAULT_LABEL,
  LANGUAGES,
  locationValue,
  networkSuggestions as networksOf,
  optionText,
  replicationValue,
  signInBreakage,
  signInFieldsOf,
  signInOptionValue,
  tokenPolicyFieldsOf,
  tokenPolicyValue,
  U2F_KEYS,
  WEBAUTHN_KEYS,
  webAuthnIncomplete,
  withTokenPolicyField,
  type TokenPolicyFields,
  type U2FFields,
  type WebAuthnFields,
} from "../lib/dc-options";
import { joinInformation, linkAddress, linksInUse } from "../lib/join-info";
import { parseLocation, type LocationFields } from "../lib/node-options";
import { AuthenticationSettings } from "./options/AuthenticationSettings";
import { JoinInformationDialog } from "./options/JoinInformationDialog";
import { LoginLocationSettings } from "./options/LoginLocationSettings";
import { NetworkField } from "./options/NetworkField";
import { TagStyleSettings } from "./options/TagStyleSettings";
import { TokenPolicySettings } from "./options/TokenPolicySettings";
import { useNetworkInterfaces } from "@/features/networks/api/network-queries";
import { isPVEAtLeast, PVE_FEATURES } from "@/lib/pve-version";
import { Trans, useTranslation } from "react-i18next";

interface OptionsFormData {
  console: string;
  keyboard: string;
  language: string;
  email_from: string;
  http_proxy: string;
  mac_prefix: string;
  fencing: string;
  /** "" = unset (Proxmox's default). */
  max_workers: string;
  // migration property string subfields (PVE 8+ replaces standalone `migration_type`)
  migration_type: string;
  migration_network: string;
  /** The replication option's network; its type is kept as stored. */
  replication_network: string;
  u2f: U2FFields;
  webauthn: WebAuthnFields;
  token_policy: TokenPolicyFields;
  /** Decoded, as Proxmox's editor shows it. */
  consent_text: string;
  location: LocationFields;
  // HA property string subfields
  ha_shutdown_policy: string;
  // CRS property string subfields
  crs_ha: string;
  crs_rebalance_on_start: boolean;
  // CRS dynamic load-balancer subfields (PVE 9.2+)
  crs_auto_rebalance: boolean;
  crs_threshold: string;
  crs_hold_duration: string;
  crs_margin: string;
  crs_method: string;
  // bwlimit property string subfields (KiB/s, "" = unset, "0" = unlimited)
  bwlimit_clone: string;
  bwlimit_migration: string;
  bwlimit_move: string;
  bwlimit_restore: string;
  bwlimit_default: string;
  // next-id property string subfields
  next_id_lower: string;
  next_id_upper: string;
}

const EMPTY_FORM: OptionsFormData = {
  console: "",
  keyboard: "",
  language: "",
  email_from: "",
  http_proxy: "",
  mac_prefix: "",
  fencing: "",
  max_workers: "",
  migration_type: "",
  migration_network: "",
  replication_network: "",
  u2f: { appid: "", origin: "" },
  webauthn: { rp: "", origin: "", id: "" },
  token_policy: tokenPolicyFieldsOf(undefined),
  consent_text: "",
  location: { latitude: "", longitude: "", name: "" },
  ha_shutdown_policy: "",
  crs_ha: "",
  crs_rebalance_on_start: false,
  crs_auto_rebalance: false,
  crs_threshold: "",
  crs_hold_duration: "",
  crs_margin: "",
  crs_method: "",
  bwlimit_clone: "",
  bwlimit_migration: "",
  bwlimit_move: "",
  bwlimit_restore: "",
  bwlimit_default: "",
  next_id_lower: "",
  next_id_upper: "",
};

/** A location Nexara cannot read opens empty: what is entered replaces it. */
function locationFieldsOf(raw: string | undefined): LocationFields {
  const parsed = parseLocation(raw ?? "");
  return parsed.ok ? parsed.fields : { latitude: "", longitude: "", name: "" };
}

function optsToForm(d: ClusterOptions): OptionsFormData {
  const migration = parsePropString(optionText(d["migration"]));
  const ha = parsePropString(optionText(d["ha"]));
  const crs = parsePropString(optionText(d["crs"]));
  const bw = parsePropString(optionText(d["bwlimit"]));
  const nextId = parsePropString(optionText(d["next-id"]));

  return {
    console: optionText(d["console"]),
    keyboard: optionText(d["keyboard"]),
    language: optionText(d["language"]),
    email_from: optionText(d["email_from"]),
    http_proxy: optionText(d["http_proxy"]),
    mac_prefix: optionText(d["mac_prefix"]),
    fencing: optionText(d["fencing"]),
    max_workers:
      typeof d["max_workers"] === "number" ? String(d["max_workers"]) : "",

    migration_type: migration["type"] ?? "",
    migration_network: migration["network"] ?? "",
    replication_network: d.replication?.["network"] ?? "",
    u2f: signInFieldsOf(d.u2f, U2F_KEYS),
    webauthn: signInFieldsOf(d.webauthn, WEBAUTHN_KEYS),
    token_policy: tokenPolicyFieldsOf(d["token-policy"]),
    consent_text: consentTextOf(d["consent-text"]),
    location: locationFieldsOf(d.location),

    ha_shutdown_policy: ha["shutdown_policy"] ?? "",

    crs_ha: crs["ha"] ?? "",
    crs_rebalance_on_start: crs["ha-rebalance-on-start"] === "1",
    crs_auto_rebalance: crs["ha-auto-rebalance"] === "1",
    crs_threshold: crs["ha-auto-rebalance-threshold"] ?? "",
    crs_hold_duration: crs["ha-auto-rebalance-hold-duration"] ?? "",
    crs_margin: crs["ha-auto-rebalance-margin"] ?? "",
    crs_method: crs["ha-auto-rebalance-method"] ?? "",

    bwlimit_clone: bw["clone"] ?? "",
    bwlimit_migration: bw["migration"] ?? "",
    bwlimit_move: bw["move"] ?? "",
    bwlimit_restore: bw["restore"] ?? "",
    bwlimit_default: bw["default"] ?? "",

    next_id_lower: nextId["lower"] ?? "",
    next_id_upper: nextId["upper"] ?? "",
  };
}

/** The migration and replication types, as optionsTab keys. */
const MIGRATION_TYPE_LABELS: Record<string, string> = {
  secure: "optionsTab.secureEncrypted",
  insecure: "optionsTab.insecureFast",
};

/** Proxmox allows the auto-rebalance keys with the static and dynamic
 *  schedulers only (CRSOptions.js canUseAutoRebalancing). */
function crsAutoRebalanceAllowed(mode: string): boolean {
  return mode === "static" || mode === "dynamic";
}

/** The keys of each property string the form edits; every other key of the
 *  stored value (next-id unique/enforce, ...) is kept on save. */
const OWNED_KEYS = {
  migration: ["type", "network"],
  ha: ["shutdown_policy"],
  crs: [
    "ha",
    "ha-rebalance-on-start",
    "ha-auto-rebalance",
    "ha-auto-rebalance-threshold",
    "ha-auto-rebalance-hold-duration",
    "ha-auto-rebalance-margin",
    "ha-auto-rebalance-method",
  ],
  bwlimit: ["clone", "migration", "move", "restore", "default"],
  nextId: ["lower", "upper"],
} as const;

/** Build the property-string values from the form (used for both
 *  diffing against the original and for sending the PUT body). */
function buildPropStrings(form: OptionsFormData): {
  migration: string;
  ha: string;
  crs: string;
  bwlimit: string;
  nextId: string;
} {
  return {
    migration: serializePropString({
      type: form.migration_type,
      network: form.migration_network,
    }),
    ha: serializePropString({ shutdown_policy: form.ha_shutdown_policy }),
    crs: serializePropString({
      ha: form.crs_ha,
      "ha-rebalance-on-start": form.crs_rebalance_on_start ? "1" : "",
      // Auto-rebalance keys apply to the static and dynamic schedulers; omit
      // them otherwise, as Proxmox's own GUI drops those fields when disabled.
      // (serializePropString drops empty values.)
      ...(crsAutoRebalanceAllowed(form.crs_ha)
        ? {
            "ha-auto-rebalance": form.crs_auto_rebalance ? "1" : "",
            "ha-auto-rebalance-threshold": form.crs_auto_rebalance
              ? form.crs_threshold
              : "",
            "ha-auto-rebalance-hold-duration": form.crs_auto_rebalance
              ? form.crs_hold_duration
              : "",
            "ha-auto-rebalance-margin": form.crs_auto_rebalance
              ? form.crs_margin
              : "",
            "ha-auto-rebalance-method": form.crs_auto_rebalance
              ? form.crs_method
              : "",
          }
        : {}),
    }),
    bwlimit: serializePropString({
      clone: form.bwlimit_clone,
      migration: form.bwlimit_migration,
      move: form.bwlimit_move,
      restore: form.bwlimit_restore,
      default: form.bwlimit_default,
    }),
    nextId: serializePropString({
      lower: form.next_id_lower,
      upper: form.next_id_upper,
    }),
  };
}

interface ClusterOptionsTabProps {
  clusterId: string;
  pveVersion: string;
}

/** A read that failed, said in the section it belongs to. */
function ErrorBanner({ error }: { error: Error }) {
  const { t } = useTranslation("clusters");
  const message = error.message || t("optionsTab.failedToLoadData");
  const isForbidden =
    message.includes("403") ||
    (message.toLowerCase().includes("permission") &&
      !message.includes("Permission check failed")) ||
    message.toLowerCase().includes("forbidden");
  return (
    <p className="flex items-start gap-2 text-sm text-amber-700 dark:text-amber-400">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
      <span>
        {isForbidden ? t("optionsTab.theProxmoxAPITokenDoesNot") : message}
      </span>
    </p>
  );
}

/** The views of the tab, in the order the switch shows them. */
const OPTIONS_VIEWS = [
  { value: "notes", labelKey: "optionsTab.notes" },
  { value: "general", labelKey: "optionsTab.general" },
  { value: "tags", labelKey: "optionsTab.tags" },
  { value: "info", labelKey: "optionsTab.clusterInfo" },
] as const;

export function ClusterOptionsTab({
  clusterId,
  pveVersion,
}: ClusterOptionsTabProps) {
  const { t } = useTranslation("clusters");
  const { canManage } = useAuth();
  const optionsQuery = useClusterOptions(clusterId);
  const descQuery = useClusterDescription(clusterId, canManage("cluster"));
  const tagsQuery = useClusterTags(clusterId);
  const joinQuery = useClusterJoinInfo(clusterId);
  const nodesQuery = useCorosyncNodes(clusterId);
  const updateOpts = useUpdateClusterOptions(clusterId);
  const updateDesc = useUpdateClusterDescription(clusterId);
  const updateTags = useUpdateClusterTags(clusterId);

  // The panels are Radix tab panels, so only the view on show is mounted;
  // the switch above them is what picks it.
  const [view, setView] = useState("notes");
  const history = clusterHistories.options(clusterId);
  const canHistory = useCanViewHistory(
    history.permission,
    history.target.clusterId === null,
  );
  const shown = view === "history" && !canHistory ? "notes" : view;

  return (
    <Tabs value={shown} onValueChange={setView}>
      <Segmented
        aria-label={t("optionsTab.optionsView")}
        size="md"
        value={shown}
        onValueChange={setView}
        options={[
          ...OPTIONS_VIEWS.map((v) => ({
            value: v.value,
            label: t(v.labelKey),
          })),
          ...(canHistory
            ? [{ value: "history", label: t("optionsTab.history") }]
            : []),
        ]}
      />

      {/* Settings read as one column: a label and its control stay close.
          Each panel is named by its view: a dialog whose opener is gone when
          it closes sends focus to the panel. */}
      <TabsContent
        value="notes"
        aria-label={t("optionsTab.notes")}
        aria-labelledby={undefined}
        className="mt-4 max-w-4xl"
      >
        <NotesSection
          descQuery={descQuery}
          updateDesc={updateDesc}
          canEdit={canManage("cluster")}
        />
      </TabsContent>

      <TabsContent
        value="general"
        aria-label={t("optionsTab.general")}
        aria-labelledby={undefined}
        className="mt-4 max-w-4xl"
      >
        <GeneralSection
          optionsQuery={optionsQuery}
          updateOpts={updateOpts}
          canEdit={canManage("cluster")}
          clusterId={clusterId}
          pveVersion={pveVersion}
        />
      </TabsContent>

      <TabsContent
        value="tags"
        aria-label={t("optionsTab.tags")}
        aria-labelledby={undefined}
        className="mt-4 max-w-4xl"
      >
        <TagsSection
          tagsQuery={tagsQuery}
          updateTags={updateTags}
          canEdit={canManage("cluster")}
        />
      </TabsContent>

      <TabsContent
        value="info"
        aria-label={t("optionsTab.clusterInfo")}
        aria-labelledby={undefined}
        className="mt-4 space-y-4"
      >
        <ClusterInformation
          clusterId={clusterId}
          nodeCount={nodesQuery.data?.length}
        />
        <JoinInfoSection joinQuery={joinQuery} />
        <CorosyncNodesSection nodesQuery={nodesQuery} />
      </TabsContent>

      <HistoryTabContent history={history} label={t("optionsTab.history")} />
    </Tabs>
  );
}

// --- Notes Section ---

function NotesSection({
  descQuery,
  updateDesc,
  canEdit,
}: {
  descQuery: ReturnType<typeof useClusterDescription>;
  updateDesc: ReturnType<typeof useUpdateClusterDescription>;
  canEdit: boolean;
}) {
  const { t } = useTranslation("clusters");
  // The text the open dialog was seeded with; null while it is closed.
  const [seed, setSeed] = useState<string | null>(null);
  const [opening, setOpening] = useState(false);

  // Edit starts from a fresh read, as Proxmox's editor loads the notes when it
  // opens: what was on screen may be older than what is stored.
  const edit = () => {
    setOpening(true);
    void descQuery.refetch().then(
      (result) => {
        setOpening(false);
        if (!result.isError && result.data !== undefined) {
          setSeed(result.data.description);
        }
      },
      () => {
        setOpening(false);
      },
    );
  };

  // Reading the notes takes manage:cluster, as a node's do. Nexara's own 403
  // (canManage is flat, so it can name another cluster) is this same state.
  if (!canEdit || notesReadRefusal(descQuery.error) === "nexara") {
    return (
      <Panel title={t("optionsTab.notes")} aside={t("datacenterNotes.aside")}>
        <p className="text-sm text-muted-foreground">
          {t("optionsTab.notesAreVisibleToUsers")}
        </p>
      </Panel>
    );
  }

  return (
    <Panel
      title={t("optionsTab.notes")}
      aside={t("datacenterNotes.aside")}
      actions={
        descQuery.data !== undefined && (
          <Button variant="outline" size="sm" onClick={edit} disabled={opening}>
            <Pencil className="mr-2 h-4 w-4" />
            {t("datacenterNotes.edit")}
          </Button>
        )
      }
    >
      <div className="space-y-3">
        {descQuery.isError && <ErrorBanner error={descQuery.error} />}
        {descQuery.data !== undefined && (
          <MarkdownNotes
            text={descQuery.data.description}
            empty={t("datacenterNotes.empty")}
          />
        )}
      </div>
      {seed !== null && (
        <NotesEditDialog
          title={t("datacenterNotes.dialogTitle")}
          initial={seed}
          maxLength={65536}
          help={t("datacenterNotes.help")}
          action={t("datacenterNotes.saving")}
          onSave={(text) => updateDesc.mutateAsync(text)}
          onClose={() => {
            setSeed(null);
          }}
        />
      )}
    </Panel>
  );
}

// --- General Options Section (Editable) ---

function GeneralSection({
  optionsQuery,
  updateOpts,
  canEdit,
  clusterId,
  pveVersion,
}: {
  optionsQuery: ReturnType<typeof useClusterOptions>;
  updateOpts: ReturnType<typeof useUpdateClusterOptions>;
  canEdit: boolean;
  clusterId: string;
  pveVersion: string;
}) {
  const { t, i18n } = useTranslation("clusters");
  const migrationTypeLabel = (v: string) => {
    const key = MIGRATION_TYPE_LABELS[v];
    return key === undefined ? v : t(key);
  };
  const clusterNodesQuery = useClusterNodes(clusterId);
  const crsDynamicSupported = isPVEAtLeast(
    pveVersion,
    PVE_FEATURES.CRS_DYNAMIC,
  );
  const [form, setForm] = useState<OptionsFormData>({ ...EMPTY_FORM });
  const [dirty, setDirty] = useState(false);
  const [feedback, setFeedback] = useState<{
    kind: "success" | "error";
    message: string;
  } | null>(null);
  // A save that breaks second factors, waiting for its confirmation.
  const [pendingBreak, setPendingBreak] = useState<{
    params: Record<string, unknown>;
    kinds: string[];
  } | null>(null);
  const networksQuery = useNetworkInterfaces(clusterId);
  // The section shows a failed save itself (the hook opts out of the app's
  // toast), and one that lands after it was left is toasted instead.
  const settle = useSaveOutcome(clusterId);
  // One prefix for the ids that tie each row's label to its control.
  const uid = useId();
  const id = (name: string) => `${uid}-${name}`;

  // The networks of the nodes' interfaces, offered for the migration and
  // replication networks as Proxmox's own selector offers them.
  const networkSuggestions = networksOf(networksQuery.data ?? []);
  const replicationOffered = datacenterOptionOffered(
    pveVersion,
    PVE_FEATURES.DC_REPLICATION,
    optionsQuery.data?.replication,
  );
  // Shown, not edited, as in Proxmox's editor, which submits it as stored.
  const replicationType = optionsQuery.data?.replication?.["type"] || "secure";
  const tokenPolicyOffered = datacenterOptionOffered(
    pveVersion,
    PVE_FEATURES.DC_TOKEN_POLICY,
    optionsQuery.data?.["token-policy"],
    (clusterNodesQuery.data ?? []).map((n) => n.pve_version),
  );
  const consentTextOffered = datacenterOptionOffered(
    pveVersion,
    PVE_FEATURES.DC_CONSENT_TEXT,
    optionsQuery.data?.["consent-text"],
  );
  const locationOffered = datacenterOptionOffered(
    pveVersion,
    PVE_FEATURES.DC_LOCATION,
    optionsQuery.data?.location,
  );

  useEffect(() => {
    if (optionsQuery.data && !dirty) {
      setForm(optsToForm(optionsQuery.data));
    }
  }, [optionsQuery.data, dirty]);

  const updateField = useCallback(
    <K extends keyof OptionsFormData>(key: K, value: OptionsFormData[K]) => {
      setForm((prev) => ({ ...prev, [key]: value }));
      setDirty(true);
    },
    [],
  );

  const send = (params: Record<string, unknown>) => {
    settle(updateOpts.mutateAsync(params), {
      action: t("clusterOptionsTabActions.savingTheDatacenterOptions"),
      onSuccess: () => {
        setDirty(false);
        setFeedback({
          kind: "success",
          message: t("optionsTab.datacenterOptionsSaved"),
        });
      },
      onError: (err) => {
        const msg =
          err instanceof ApiClientError
            ? err.body.message
            : err instanceof Error
              ? err.message
              : t("optionsTab.saveFailed");
        setFeedback({ kind: "error", message: msg });
      },
    });
  };

  const handleSave = () => {
    setFeedback(null);
    const origData = optionsQuery.data;
    const orig = origData ? optsToForm(origData) : EMPTY_FORM;
    const params: Record<string, unknown> = {};
    const toDelete: string[] = [];

    // Diff a simple string field. Empty value means "clear" — Proxmox
    // requires this to be sent via the `delete` parameter, not as an
    // empty form value (which it 500s on).
    const diffStr = (cur: string, prev: string, key: string) => {
      if (cur === prev) return;
      if (cur === "") toDelete.push(key);
      else params[key] = cur;
    };
    const diffProp = (cur: string, prev: string, key: string) => {
      if (propStringsEqual(cur, prev)) return;
      if (cur === "") toDelete.push(key);
      else params[key] = cur;
    };

    diffStr(form.console, orig.console, "console");
    diffStr(form.keyboard, orig.keyboard, "keyboard");
    diffStr(form.language, orig.language, "language");
    diffStr(form.email_from, orig.email_from, "email_from");
    diffStr(form.http_proxy, orig.http_proxy, "http_proxy");
    diffStr(form.mac_prefix, orig.mac_prefix, "mac_prefix");
    diffStr(form.fencing, orig.fencing, "fencing");
    if (form.max_workers !== orig.max_workers) {
      if (form.max_workers === "") toDelete.push("max_workers");
      else {
        const n = Number(form.max_workers);
        if (!Number.isInteger(n) || n < 1 || n > 64) {
          setFeedback({
            kind: "error",
            message: t("optionsTab.maxWorkersMustBeAWhole"),
          });
          return;
        }
        params["max_workers"] = n;
      }
    }

    // Property-string fields: compare what the form owns of each against what
    // it owned when loaded, so an untouched one is never sent. A changed one
    // is the stored value with only the owned keys replaced.
    const next = buildPropStrings(form);
    const loaded = buildPropStrings(orig);
    const rawOf = {
      migration: optionText(origData?.["migration"]),
      ha: optionText(origData?.["ha"]),
      crs: optionText(origData?.["crs"]),
      bwlimit: optionText(origData?.["bwlimit"]),
      nextId: optionText(origData?.["next-id"]),
    };
    const wireKey = {
      migration: "migration",
      ha: "ha",
      crs: "crs",
      bwlimit: "bwlimit",
      nextId: "next-id",
    } as const;
    for (const k of Object.keys(wireKey) as (keyof typeof wireKey)[]) {
      if (propStringsEqual(next[k], loaded[k])) continue;
      const merged = replaceOwnedKeys(
        rawOf[k],
        OWNED_KEYS[k],
        parsePropString(next[k]),
      );
      diffProp(merged, rawOf[k], wireKey[k]);
    }
    if (form.replication_network !== orig.replication_network) {
      const replication = replicationValue(
        origData?.replication,
        form.replication_network,
      );
      if (replication === "") toDelete.push("replication");
      else params["replication"] = replication;
    }
    // An emptied one is deleted, as in Proxmox's editors.
    const u2f = signInOptionValue(origData?.u2f, U2F_KEYS, form.u2f);
    if (u2f === "") toDelete.push("u2f");
    else if (u2f !== null) params["u2f"] = u2f;
    const webauthn = signInOptionValue(
      origData?.webauthn,
      WEBAUTHN_KEYS,
      form.webauthn,
    );
    if (webauthn === "") toDelete.push("webauthn");
    else if (webauthn !== null) {
      if (webAuthnIncomplete(form.webauthn)) {
        setFeedback({
          kind: "error",
          message: t("optionsTab.webauthnNeedsANameAndAn"),
        });
        return;
      }
      params["webauthn"] = webauthn;
    }
    if (!fieldsEqual(form.token_policy, orig.token_policy)) {
      const policy = tokenPolicyValue(
        form.token_policy,
        origData?.["token-policy"],
      );
      if (!policy.ok) {
        setFeedback({ kind: "error", message: policy.error });
        return;
      }
      if (policy.value === "") toDelete.push("token-policy");
      else params["token-policy"] = policy.value;
    }
    if (form.consent_text !== orig.consent_text) {
      const text = consentTextValue(form.consent_text);
      if (text === "") toDelete.push("consent-text");
      else params["consent-text"] = text;
    }
    if (!fieldsEqual(form.location, orig.location)) {
      const location = locationValue(form.location, origData?.location);
      if (!location.ok) {
        setFeedback({ kind: "error", message: location.error });
        return;
      }
      if (location.value === "") toDelete.push("location");
      else params["location"] = location.value;
    }

    if (toDelete.length > 0) params["delete"] = toDelete.join(",");

    if (Object.keys(params).length === 0) {
      setDirty(false);
      setFeedback({
        kind: "success",
        message: t("optionsTab.noChangesToSave"),
      });
      return;
    }

    // Proxmox takes these and fails only at sign-in: asked first.
    const kinds = signInBreakage(origData ?? {}, form.u2f, form.webauthn);
    if (kinds.length > 0) {
      setPendingBreak({ params, kinds });
      return;
    }
    send(params);
  };

  if (optionsQuery.isLoading) {
    return (
      <Panel title={t("optionsTab.datacenterOptions")}>
        <div className="space-y-2">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
        </div>
      </Panel>
    );
  }

  if (optionsQuery.isError) {
    return (
      <Panel title={t("optionsTab.datacenterOptions")}>
        <ErrorBanner error={optionsQuery.error} />
      </Panel>
    );
  }

  /** A select whose first entry clears the option back to Proxmox's default. */
  const select = (
    name: keyof OptionsFormData,
    value: string,
    onChange: (v: string) => void,
    defaultLabel: string,
    options: readonly (readonly [value: string, label: string])[],
  ) => (
    <Select
      value={value || "__default__"}
      onValueChange={(v) => {
        onChange(v === "__default__" ? "" : v);
      }}
      disabled={!canEdit}
    >
      <SelectTrigger id={id(name)}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="__default__">{defaultLabel}</SelectItem>
        {options.map(([v, label]) => (
          <SelectItem key={v} value={v}>
            {label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );

  /* One save for every section below, offered at both ends of a form this
     long: wherever the change was made, the button is a short scroll away. */
  const saveBar = (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
      <div className="min-w-0 flex-1 text-sm">
        {feedback === null ? (
          <p className="text-muted-foreground">
            {dirty
              ? t("optionsTab.applyToEveryNodeUnsaved")
              : t("optionsTab.applyToEveryNode")}
          </p>
        ) : feedback.kind === "success" ? (
          <p className="flex items-start gap-2">
            <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-500" />
            <span>{feedback.message}</span>
          </p>
        ) : (
          <p className="flex items-start gap-2 text-destructive">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{feedback.message}</span>
          </p>
        )}
      </div>
      {canEdit && (
        <Button
          onClick={handleSave}
          disabled={!dirty || updateOpts.isPending}
          size="sm"
        >
          <Save className="mr-2 h-4 w-4" />
          {updateOpts.isPending
            ? t("optionsTab.saving")
            : t("optionsTab.saveChanges")}
        </Button>
      )}
    </div>
  );

  return (
    <div className="space-y-4">
      {saveBar}
      <ConfirmDeleteDialog
        target={pendingBreak}
        onClose={() => {
          setPendingBreak(null);
        }}
        onConfirm={(pending) => {
          send(pending.params);
        }}
        title={() => t("optionsTab.breakExistingSecondFactors")}
        description={(pending) =>
          t("optionsTab.secondFactorsStopWorking", {
            kinds: new Intl.ListFormat(i18n.language, {
              type: "conjunction",
            }).format(pending.kinds),
          })
        }
        confirmLabel={t("optionsTab.saveAnyway")}
      />

      <SettingsSection
        title={t("optionsTab.webConsole")}
        description={t("optionsTab.defaultsForTheProxmoxWebInterface")}
      >
        <SettingRow
          label={t("optionsTab.consoleViewer")}
          htmlFor={id("console")}
        >
          {select(
            "console",
            form.console,
            (v) => {
              updateField("console", v);
            },
            CONSOLE_DEFAULT_LABEL,
            CONSOLE_VIEWERS,
          )}
        </SettingRow>
        <SettingRow
          label={t("optionsTab.keyboardLayout")}
          htmlFor={id("keyboard")}
        >
          {select(
            "keyboard",
            form.keyboard,
            (v) => {
              updateField("keyboard", v);
            },
            t("optionsTab.default"),
            KEYBOARD_LAYOUTS,
          )}
        </SettingRow>
        <SettingRow label={t("optionsTab.language")} htmlFor={id("language")}>
          {select(
            "language",
            form.language,
            (v) => {
              updateField("language", v);
            },
            LANGUAGE_DEFAULT_LABEL,
            LANGUAGES,
          )}
        </SettingRow>
      </SettingsSection>

      <SettingsSection title={t("optionsTab.mailAndProxy")}>
        <SettingRow
          label={t("optionsTab.emailFrom")}
          description={t("optionsTab.theSenderAddressOfTheMail")}
          htmlFor={id("email_from")}
        >
          <Input
            id={id("email_from")}
            value={form.email_from}
            onChange={(e) => {
              updateField("email_from", e.target.value);
            }}
            disabled={!canEdit}
            placeholder="admin@example.com"
          />
        </SettingRow>
        <SettingRow
          label={t("optionsTab.httpProxy")}
          description={t("optionsTab.usedForDownloadsSuchAsTemplates")}
          htmlFor={id("http_proxy")}
        >
          <Input
            id={id("http_proxy")}
            value={form.http_proxy}
            onChange={(e) => {
              updateField("http_proxy", e.target.value);
            }}
            disabled={!canEdit}
            placeholder="http://proxy:3128"
          />
        </SettingRow>
      </SettingsSection>

      <SettingsSection title={t("optionsTab.newGuests")}>
        <SettingRow
          label={t("optionsTab.macPrefix")}
          description={t("optionsTab.theStartOfTheMACAddresses")}
          htmlFor={id("mac_prefix")}
        >
          <Input
            id={id("mac_prefix")}
            value={form.mac_prefix}
            onChange={(e) => {
              updateField("mac_prefix", e.target.value);
            }}
            disabled={!canEdit}
            placeholder="BC:24:11"
          />
        </SettingRow>
        <SettingRow
          label={t("optionsTab.nextVMIDRange")}
          description={t("optionsTab.inclusiveLowerAndUpperBoundsUsed")}
          htmlFor={id("next_id_lower")}
        >
          <NumField
            id={id("next_id_lower")}
            ariaLabel={t("optionsTab.nextVMIDLowerBound")}
            value={form.next_id_lower}
            onChange={(v) => {
              updateField("next_id_lower", v);
            }}
            disabled={!canEdit}
            placeholder="100"
          />
          <span className="text-sm text-muted-foreground">
            {t("optionsTab.rangeTo")}
          </span>
          <NumField
            ariaLabel={t("optionsTab.nextVMIDUpperBound")}
            value={form.next_id_upper}
            onChange={(v) => {
              updateField("next_id_upper", v);
            }}
            disabled={!canEdit}
            placeholder="1000000"
          />
        </SettingRow>
      </SettingsSection>

      <SettingsSection title={t("optionsTab.migration")}>
        <SettingRow
          label={t("optionsTab.migrationType")}
          htmlFor={id("migration_type")}
        >
          {select(
            "migration_type",
            form.migration_type,
            (v) => {
              updateField("migration_type", v);
            },
            t("optionsTab.defaultSecure"),
            Object.keys(MIGRATION_TYPE_LABELS).map(
              (v) => [v, migrationTypeLabel(v)] as const,
            ),
          )}
        </SettingRow>
        <SettingRow
          label={t("optionsTab.migrationNetwork")}
          description={t("optionsTab.theNetworkMigrationTrafficUsesAs")}
          htmlFor={id("migration_network")}
        >
          <NetworkField
            id={id("migration_network")}
            value={form.migration_network}
            onChange={(v) => {
              updateField("migration_network", v);
            }}
            suggestions={networkSuggestions}
            disabled={!canEdit}
          />
        </SettingRow>
        <SettingRow
          label={t("optionsTab.maxWorkers")}
          description={t("optionsTab.maxParallelWorkerProcesses1To")}
          htmlFor={id("max_workers")}
        >
          <Input
            id={id("max_workers")}
            type="number"
            min={1}
            max={64}
            className="w-32"
            value={form.max_workers}
            onChange={(e) => {
              updateField("max_workers", e.target.value);
            }}
            disabled={!canEdit}
            placeholder="4"
          />
        </SettingRow>
      </SettingsSection>

      {replicationOffered && (
        <SettingsSection
          title={t("optionsTab.replication")}
          description={t("optionsTab.unsetReplicationJobsUseTheMigration")}
        >
          {optionsQuery.data?.replication !== undefined && (
            <SettingRow label={t("optionsTab.replicationType")}>
              <span className="text-sm">
                {migrationTypeLabel(replicationType)}
              </span>
            </SettingRow>
          )}
          <SettingRow
            label={t("optionsTab.replicationNetwork")}
            description={t("optionsTab.theNetworkReplicationTrafficUsesAs")}
            htmlFor={id("replication_network")}
          >
            <NetworkField
              id={id("replication_network")}
              value={form.replication_network}
              onChange={(v) => {
                updateField("replication_network", v);
              }}
              suggestions={networkSuggestions}
              disabled={!canEdit}
            />
          </SettingRow>
        </SettingsSection>
      )}

      <SettingsSection title={t("optionsTab.highAvailability")}>
        <SettingRow
          label={t("optionsTab.shutdownPolicy")}
          description={
            <Trans
              t={t}
              i18nKey="optionsTab.whatHADoesWhenA"
              components={{ code: <code /> }}
            />
          }
          htmlFor={id("ha_shutdown_policy")}
        >
          {select(
            "ha_shutdown_policy",
            form.ha_shutdown_policy,
            (v) => {
              updateField("ha_shutdown_policy", v);
            },
            t("optionsTab.defaultConditional"),
            [
              ["freeze", t("optionsTab.freezePauseServicesOnShutdown")],
              ["failover", t("optionsTab.failoverStopAndLetHARecover")],
              ["migrate", t("optionsTab.migrateEvacuateHAServicesFirst")],
              ["conditional", t("optionsTab.conditionalDependsOnAction")],
            ],
          )}
        </SettingRow>
        <SettingRow label={t("optionsTab.fencing")} htmlFor={id("fencing")}>
          {select(
            "fencing",
            form.fencing,
            (v) => {
              updateField("fencing", v);
            },
            t("optionsTab.defaultWatchdog"),
            [
              ["watchdog", t("optionsTab.watchdog")],
              ["hardware", t("optionsTab.hardware")],
              ["both", t("optionsTab.both")],
            ],
          )}
        </SettingRow>
      </SettingsSection>

      <SettingsSection title={t("optionsTab.resourceSchedulingCRS")}>
        <SettingRow
          label={t("optionsTab.scheduler")}
          description={
            crsDynamicSupported
              ? undefined
              : t("optionsTab.dynamicLoadBalancingRequiresProxmoxVE")
          }
          htmlFor={id("crs_ha")}
        >
          {select(
            "crs_ha",
            form.crs_ha,
            (v) => {
              updateField("crs_ha", v);
            },
            t("optionsTab.defaultBasic"),
            [
              ["basic", t("optionsTab.basicRoundRobinFailover")],
              ["static", t("optionsTab.staticAssignmentBased")],
              ...(crsDynamicSupported || form.crs_ha === "dynamic"
                ? ([
                    ["dynamic", t("optionsTab.dynamicLiveLoadBalancing")],
                  ] as const)
                : []),
            ],
          )}
        </SettingRow>
        <SettingRow
          label={t("optionsTab.rebalanceOnStart")}
          description={t("optionsTab.reEvaluatePlacementWhenTheCluster")}
          htmlFor={id("crs_rebalance_on_start")}
        >
          <Switch
            id={id("crs_rebalance_on_start")}
            checked={form.crs_rebalance_on_start}
            onCheckedChange={(v) => {
              updateField("crs_rebalance_on_start", v);
            }}
            disabled={!canEdit}
          />
        </SettingRow>
        {crsAutoRebalanceAllowed(form.crs_ha) &&
          (crsDynamicSupported || form.crs_auto_rebalance) && (
            <SettingRow
              label={t("optionsTab.automaticRebalancing")}
              description={t("optionsTab.letProxmoxLiveMigrateHAManaged")}
              htmlFor={id("crs_auto_rebalance")}
            >
              <Switch
                id={id("crs_auto_rebalance")}
                checked={form.crs_auto_rebalance}
                onCheckedChange={(v) => {
                  updateField("crs_auto_rebalance", v);
                }}
                disabled={!canEdit}
              />
            </SettingRow>
          )}
        {crsAutoRebalanceAllowed(form.crs_ha) && form.crs_auto_rebalance && (
          <>
            <SettingRow
              label={t("optionsTab.threshold")}
              htmlFor={id("crs_threshold")}
            >
              <NumField
                id={id("crs_threshold")}
                value={form.crs_threshold}
                onChange={(v) => {
                  updateField("crs_threshold", v);
                }}
                disabled={!canEdit}
                placeholder="30"
                unit="%"
              />
            </SettingRow>
            <SettingRow
              label={t("optionsTab.hold")}
              htmlFor={id("crs_hold_duration")}
            >
              <NumField
                id={id("crs_hold_duration")}
                value={form.crs_hold_duration}
                onChange={(v) => {
                  updateField("crs_hold_duration", v);
                }}
                disabled={!canEdit}
                placeholder="3"
                unit={t("optionsTab.rounds")}
              />
            </SettingRow>
            <SettingRow
              label={t("optionsTab.margin")}
              htmlFor={id("crs_margin")}
            >
              <NumField
                id={id("crs_margin")}
                value={form.crs_margin}
                onChange={(v) => {
                  updateField("crs_margin", v);
                }}
                disabled={!canEdit}
                placeholder="10"
                unit="%"
              />
            </SettingRow>
            <SettingRow
              label={t("optionsTab.method")}
              htmlFor={id("crs_method")}
            >
              {select(
                "crs_method",
                form.crs_method,
                (v) => {
                  updateField("crs_method", v);
                },
                t("optionsTab.defaultBruteforce"),
                [
                  ["bruteforce", t("optionsTab.bruteforce")],
                  ["topsis", "TOPSIS"],
                ],
              )}
            </SettingRow>
          </>
        )}
      </SettingsSection>

      <SettingsSection
        title={t("optionsTab.bandwidthLimits")}
        description={
          <Trans
            t={t}
            i18nKey="optionsTab.perOperationRateLimits"
            components={{ code: <code /> }}
          />
        }
      >
        {(
          [
            ["bwlimit_default", t("optionsTab.default")],
            ["bwlimit_clone", t("optionsTab.clone")],
            ["bwlimit_migration", t("optionsTab.migration")],
            ["bwlimit_move", t("optionsTab.move")],
            ["bwlimit_restore", t("optionsTab.restore")],
          ] as const
        ).map(([key, label]) => (
          <SettingRow key={key} label={label} htmlFor={id(key)}>
            <NumField
              id={id(key)}
              value={form[key]}
              onChange={(v) => {
                updateField(key, v);
              }}
              disabled={!canEdit}
              unit="KiB/s"
            />
          </SettingRow>
        ))}
      </SettingsSection>

      <AuthenticationSettings
        u2f={form.u2f}
        webauthn={form.webauthn}
        storedWebAuthnId={optionsQuery.data?.webauthn?.["id"] ?? ""}
        onU2FChange={(key, value) => {
          setForm((prev) => ({ ...prev, u2f: { ...prev.u2f, [key]: value } }));
          setDirty(true);
        }}
        onWebAuthnChange={(key, value) => {
          setForm((prev) => ({
            ...prev,
            webauthn: { ...prev.webauthn, [key]: value },
          }));
          setDirty(true);
        }}
        fieldId={id}
        disabled={!canEdit}
      />

      {tokenPolicyOffered && (
        <TokenPolicySettings
          fields={form.token_policy}
          onChange={(key, value) => {
            setForm((prev) => ({
              ...prev,
              token_policy: withTokenPolicyField(prev.token_policy, key, value),
            }));
            setDirty(true);
          }}
          fieldId={id}
          disabled={!canEdit}
        />
      )}

      <LoginLocationSettings
        consentText={form.consent_text}
        location={form.location}
        showConsentText={consentTextOffered}
        showLocation={locationOffered}
        onConsentTextChange={(text) => {
          updateField("consent_text", text);
        }}
        onLocationChange={(key, value) => {
          setForm((prev) => ({
            ...prev,
            location: { ...prev.location, [key]: value },
          }));
          setDirty(true);
        }}
        fieldId={id}
        disabled={!canEdit}
      />

      {canEdit && saveBar}
    </div>
  );
}

/** A short number box, with the unit it is in said beside it. */
function NumField({
  id,
  ariaLabel,
  value,
  onChange,
  disabled,
  placeholder,
  unit,
}: {
  id?: string;
  /** For a box its row's label does not name (the second of a pair). */
  ariaLabel?: string;
  value: string;
  onChange: (v: string) => void;
  disabled: boolean;
  placeholder?: string;
  unit?: string;
}) {
  return (
    <>
      <Input
        id={id}
        aria-label={ariaLabel}
        type="number"
        min={0}
        className="w-32"
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        disabled={disabled}
        placeholder={placeholder}
      />
      {unit !== undefined && (
        <span className="w-12 text-sm text-muted-foreground">{unit}</span>
      )}
    </>
  );
}

// --- Tags Section ---

function tagsFormOf(data: {
  registered_tags: string;
  user_tag_access: unknown;
  tag_style: unknown;
}) {
  return {
    registeredTags: data.registered_tags,
    ...parseUserTagAccess(data.user_tag_access),
    tagStyle: parseTagStyle(data.tag_style),
  };
}

function TagsSection({
  tagsQuery,
  updateTags,
  canEdit,
}: {
  tagsQuery: ReturnType<typeof useClusterTags>;
  updateTags: ReturnType<typeof useUpdateClusterTags>;
  canEdit: boolean;
}) {
  const { t } = useTranslation("clusters");
  const [tagInput, setTagInput] = useState("");
  const [tagMode, setTagMode] = useState("");
  const [tagList, setTagList] = useState("");
  const [tagStyle, setTagStyle] = useState<TagStyleForm>(() =>
    parseTagStyle(undefined),
  );
  const [problem, setProblem] = useState<string | null>(null);
  const [noChanges, setNoChanges] = useState(false);
  const [initialized, setInitialized] = useState(false);
  const uid = useId();

  useEffect(() => {
    if (tagsQuery.data && !initialized) {
      const loaded = tagsFormOf(tagsQuery.data);
      setTagInput(loaded.registeredTags);
      setTagMode(loaded.mode);
      setTagList(loaded.allowList);
      setTagStyle(loaded.tagStyle);
      setInitialized(true);
    }
  }, [tagsQuery.data, initialized]);

  const handleSave = () => {
    if (!tagsQuery.data) return;
    const styleProblem = tagStyleProblem(tagStyle);
    setProblem(styleProblem);
    if (styleProblem !== null) return;
    const params = changedTagsParams(
      { registeredTags: tagInput, mode: tagMode, allowList: tagList, tagStyle },
      tagsFormOf(tagsQuery.data),
    );
    // Said, as the general options' Save says it, rather than doing nothing.
    setNoChanges(Object.keys(params).length === 0);
    if (Object.keys(params).length === 0) return;
    updateTags.mutate(params);
  };

  if (tagsQuery.isError) {
    return (
      <Panel title={t("optionsTab.tags")}>
        <ErrorBanner error={tagsQuery.error} />
      </Panel>
    );
  }

  return (
    <SettingsSection
      title={t("optionsTab.tags")}
      description={t("optionsTab.theTagsGuestsMayCarryAnd")}
    >
      <SettingRow
        label={t("optionsTab.registeredTags")}
        description={t("optionsTab.separatedBySemicolons")}
        htmlFor={`${uid}-tags`}
      >
        <Input
          id={`${uid}-tags`}
          value={tagInput}
          onChange={(e) => {
            setTagInput(e.target.value);
          }}
          placeholder="tag1;tag2;tag3"
          disabled={!canEdit}
        />
        {tagInput && (
          <div className="flex w-full flex-wrap gap-1">
            {tagInput
              .split(";")
              .filter(Boolean)
              .map((tag) => (
                <Badge key={tag} variant="secondary">
                  {tag.trim()}
                </Badge>
              ))}
          </div>
        )}
      </SettingRow>
      <SettingRow
        label={t("optionsTab.userTagAccess")}
        htmlFor={`${uid}-access`}
      >
        <Select
          value={tagMode || "__default__"}
          onValueChange={(v) => {
            setTagMode(v === "__default__" ? "" : v);
          }}
          disabled={!canEdit}
        >
          <SelectTrigger id={`${uid}-access`}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="__default__">
              {t("optionsTab.defaultFree")}
            </SelectItem>
            <SelectItem value="free">{t("optionsTab.free")}</SelectItem>
            <SelectItem value="list">
              {t("optionsTab.listFromRegistered")}
            </SelectItem>
            <SelectItem value="existing">
              {t("optionsTab.existingAlreadyUsed")}
            </SelectItem>
            <SelectItem value="none">{t("optionsTab.noneDisabled")}</SelectItem>
          </SelectContent>
        </Select>
      </SettingRow>
      {(tagMode === "list" || tagMode === "existing") && (
        <SettingRow
          label={t("optionsTab.allowedTags")}
          description={t("optionsTab.tagsUsersMaySetSeparatedBy")}
          htmlFor={`${uid}-allow`}
        >
          <Input
            id={`${uid}-allow`}
            value={tagList}
            onChange={(e) => {
              setTagList(e.target.value);
            }}
            placeholder="tag1;tag2"
            disabled={!canEdit}
          />
        </SettingRow>
      )}
      <TagStyleSettings
        style={tagStyle}
        onChange={setTagStyle}
        fieldId={(name) => `${uid}-${name}`}
        disabled={!canEdit}
      />
      {canEdit && (
        <SettingsFooter>
          {problem !== null && (
            <p className="mr-auto text-sm text-destructive">{problem}</p>
          )}
          {problem === null && noChanges && (
            <p className="mr-auto text-sm text-muted-foreground">
              No changes to save.
            </p>
          )}
          <Button
            onClick={handleSave}
            disabled={updateTags.isPending}
            size="sm"
          >
            <Save className="mr-2 h-4 w-4" />
            {updateTags.isPending
              ? t("optionsTab.saving")
              : t("optionsTab.saveTags")}
          </Button>
        </SettingsFooter>
      )}
    </SettingsSection>
  );
}

// --- Join Info Section ---

function JoinInfoSection({
  joinQuery,
}: {
  joinQuery: ReturnType<typeof useClusterJoinInfo>;
}) {
  const { t } = useTranslation("clusters");
  const data = joinQuery.data;
  // What a new node joins through: the node that answered (preferred_node).
  const info = data ? joinInformation(data) : null;
  const peers = data?.nodelist ?? [];
  const listed = !joinQuery.isLoading && !joinQuery.isError;

  return (
    <Panel
      title={t("optionsTab.joinInfo")}
      aside={t("optionsTab.whatAnotherNodeNeedsToJoin")}
      actions={info ? <JoinInformationDialog info={info} /> : undefined}
    >
      {joinQuery.isLoading && <Skeleton className="h-16 w-full" />}
      {joinQuery.isError && <ErrorBanner error={joinQuery.error} />}
      {listed && info !== null && data !== undefined && (
        <dl className="space-y-3.5 text-sm">
          <div>
            <dt className="text-xs text-muted-foreground">
              {t("optionsTab.preferredNode")}
            </dt>
            <dd className="mt-0.5">
              {data.preferred_node}
              {info.ipAddress !== "" && ` (${info.ipAddress})`}
            </dd>
          </div>
          <div>
            <dt className="text-xs text-muted-foreground">
              {t("optionsTab.fingerprint")}
            </dt>
            <dd className="mt-0.5 font-mono text-xs break-all select-all">
              {info.fingerprint}
            </dd>
          </div>
          {peers.length > 0 && (
            <div>
              <dt className="text-xs text-muted-foreground">
                {t("optionsTab.peerNodes", { count: peers.length })}
              </dt>
              <dd className="mt-1 flex flex-wrap gap-1.5">
                {peers.map((n) => (
                  <Badge
                    key={n.name}
                    variant="secondary"
                    className="font-mono text-xs"
                  >
                    {n.name} ({n.pve_addr ?? n.ring0_addr})
                  </Badge>
                ))}
              </dd>
            </div>
          )}
        </dl>
      )}
      {listed && info === null && (
        <p className="text-sm text-muted-foreground">
          {t("optionsTab.noJoinInfo")}
        </p>
      )}
    </Panel>
  );
}

// --- Corosync Nodes Section ---

function CorosyncNodesSection({
  nodesQuery,
}: {
  nodesQuery: ReturnType<typeof useCorosyncNodes>;
}) {
  const { t } = useTranslation("clusters");
  const nodes = nodesQuery.data ?? [];
  const listed = !nodesQuery.isLoading && !nodesQuery.isError;
  // A Link column for each link any node has, as Proxmox's Cluster Nodes grid.
  const links = linksInUse(nodes);
  return (
    <Panel
      flush
      title={t("optionsTab.corosyncNodes")}
      aside={listed && nodes.length > 0 ? String(nodes.length) : undefined}
    >
      {nodesQuery.isLoading && (
        <div className="px-[18px]">
          <Skeleton className="h-20 w-full" />
        </div>
      )}
      {nodesQuery.isError && (
        <div className="px-[18px]">
          <ErrorBanner error={nodesQuery.error} />
        </div>
      )}
      {listed && nodes.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("optionsTab.name")}</TableHead>
              <TableHead>{t("optionsTab.nodeID")}</TableHead>
              <TableHead>{t("optionsTab.votes")}</TableHead>
              <TableHead>{t("optionsTab.pveAddress")}</TableHead>
              {links.map((n) => (
                <TableHead key={n}>{t("optionsTab.link", { n })}</TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {nodes.map((n) => (
              <TableRow key={n.name}>
                <TableCell className="font-medium">{n.name}</TableCell>
                <TableCell>{n.nodeid}</TableCell>
                <TableCell>{n.quorum_votes}</TableCell>
                <TableCell>{n.pve_addr}</TableCell>
                {links.map((link) => (
                  <TableCell key={link}>{linkAddress(n, link)}</TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {listed && nodes.length === 0 && (
        <p className="px-[18px] text-sm text-muted-foreground">
          {t("optionsTab.noCorosyncNodes")}
        </p>
      )}
    </Panel>
  );
}
