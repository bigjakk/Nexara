import { useState, useEffect, useMemo } from "react";
import { Eye, Pencil } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useStorageConfig, useUpdateStorage } from "../api/storage-queries";
import { ApiClientError } from "@/lib/api-client";
import {
  checkboxChecked,
  fieldShown,
  checkboxValue,
  offeredContent,
  offeredFields,
  storageEditRequest,
} from "../lib/storage-edit";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { ContentTypePicker } from "./ContentTypePicker";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  CephSecretField,
  FieldNotes,
  ISCSITargetField,
  NodeRestrictionField,
} from "./StorageFormFields";
import { PBSEncryptionField } from "./PBSEncryptionField";
import type {
  StorageType,
  StorageContentType,
  StorageConfigResponse,
} from "../types/storage";
import {
  CEPH_SECRET_FIELD,
  STORAGE_DIRECT_CONTENT,
  STORAGE_TYPE_NO_VOLUME_TYPES,
  isFormStorageType,
  STORAGE_TYPE_FIELDS,
} from "../types/storage";
import { storageTypeLabel } from "../lib/store-rows";
import {
  initialPBSEncryption,
  pbsEncryptionReady,
  pbsEncryptionRequest,
  pbsKeyStatus,
  type PBSEncryptionChoice,
} from "../lib/pbs-encryption";
import {
  checkStorageRetention,
  hasRetentionTab,
  newStorageRetention,
  storageRetentionEdit,
  storageRetentionOf,
  type StorageRetention,
} from "../lib/storage-retention";
import { StorageRetentionTab } from "./StorageRetentionTab";
import { useTranslation } from "react-i18next";

interface EditStorageDialogProps {
  clusterId: string;
  storageId: string;
  storageName: string;
  storageType: string;
  /**
   * For a role without manage:storage: the configuration is shown, from
   * Configuration, with every field disabled, no Save and no iSCSI scan.
   */
  readOnly: boolean;
}

function getConfigValue(cfg: StorageConfigResponse, key: string): string {
  const record = cfg as unknown as Record<string, unknown>;
  // A plugin's own keys (ZFS over iSCSI, NVMe-oF) arrive under `other`.
  const fromOther =
    cfg.other !== undefined && Object.hasOwn(cfg.other, key)
      ? cfg.other[key]
      : undefined;
  const val: unknown = record[key] ?? fromOther;
  if (val === undefined || val === null) return "";
  if (typeof val === "string") return val;
  if (typeof val === "number") return String(val);
  if (typeof val === "boolean") return val ? "1" : "0";
  return "";
}

const SHOWN_ELSEWHERE = new Set([
  "storage",
  "type",
  "nodes",
  "disable",
  "digest",
  "other",
]);

function UnknownTypeConfig({ config }: { config: StorageConfigResponse }) {
  const { t } = useTranslation("storage");
  // Every setting that carries a value, modelled or not. The server leaves out the
  // credential-looking ones (password, keyring and the keys among them).
  const rows = Object.entries({
    ...(config as unknown as Record<string, unknown>),
    ...config.other,
  })
    .filter(
      ([k, v]) =>
        !SHOWN_ELSEWHERE.has(k) &&
        (typeof v === "string" || typeof v === "number") &&
        v !== "" &&
        v !== 0,
    )
    .map(([k, v]): [string, string] => [k, String(v)]);
  return (
    <div className="space-y-1.5">
      <Label>{t("editStorageDialog.configuration")}</Label>
      <p className="text-xs text-muted-foreground">
        {t("editStorageDialog.nexaraHasNoFormFor")}
      </p>
      <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-muted-foreground">{k}</dt>
            <dd className="break-all">{v}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

/**
 * The keys Proxmox returned that the form has no field for (a bandwidth limit,
 * create-subdirs, a plugin's own), shown as they are and never sent. The server
 * leaves out the credential-looking ones.
 */
function SetOutsideNexara({
  other,
  shown,
}: {
  other: Record<string, string> | undefined;
  /** The keys the form has a field for: not listed again. */
  shown: ReadonlySet<string>;
}) {
  const { t } = useTranslation("storage");
  const rows = Object.entries(other ?? {})
    .filter(([k, v]) => v !== "" && !shown.has(k))
    .sort(([a], [b]) => a.localeCompare(b));
  if (rows.length === 0) return null;
  return (
    <div className="space-y-1.5">
      <Label>{t("editStorageDialog.setOutsideNexara")}</Label>
      <p className="text-xs text-muted-foreground">
        {t("editStorageDialog.nexaraHasNoFieldFor")}
      </p>
      <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-muted-foreground">{k}</dt>
            <dd className="break-all">{v}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

export function EditStorageDialog({
  clusterId,
  storageId,
  storageName,
  storageType,
  readOnly,
}: EditStorageDialogProps) {
  const { t } = useTranslation("storage");
  const [open, setOpen] = useState(false);
  const [params, setParams] = useState<Record<string, string>>({});
  const [initialParams, setInitialParams] = useState<Record<string, string>>(
    {},
  );
  const [selectedContent, setSelectedContent] = useState<
    Set<StorageContentType>
  >(new Set());
  const [nodes, setNodes] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [useLuns, setUseLuns] = useState(true);
  // What the toggle read when the form loaded: content is sent only when it moves.
  const [initialUseLuns, setInitialUseLuns] = useState(true);
  const [encryption, setEncryption] = useState<PBSEncryptionChoice>(() =>
    initialPBSEncryption(false),
  );
  const [cephSecret, setCephSecret] = useState("");
  const [tab, setTab] = useState<"settings" | "retention">("settings");
  // Saved against what the form opened with, so only a change goes out.
  const [retention, setRetention] =
    useState<StorageRetention>(newStorageRetention);
  const [initialRetention, setInitialRetention] =
    useState<StorageRetention>(newStorageRetention);
  const [error, setError] = useState<string | null>(null);
  const [initialized, setInitialized] = useState(false);
  // The read the form was filled from. Save diffs against it, and sends its
  // digest, however often the query has refetched since.
  const [opened, setOpened] = useState<StorageConfigResponse | null>(null);
  const [stale, setStale] = useState(false);

  const configQuery = useStorageConfig(
    open ? clusterId : "",
    open ? storageId : "",
  );
  // A failed read stands until the next read ends: a reopen shows the form
  // loading, not the failure before it.
  const readFailed = configQuery.isError && !configQuery.isFetching;
  const { data: clusterNodes } = useClusterNodes(open ? clusterId : "");
  const updateMutation = useUpdateStorage();
  // The dialog shows a failure itself (the hook opts out of the app's toast),
  // and one that lands after it was closed is toasted instead.
  const settle = useSaveOutcome(open);

  const known = isFormStorageType(storageType);
  const sType = storageType as StorageType;
  // See AddStorageDialog: PVE carries "use LUNs directly" in the content field,
  // and offers it for the kernel iSCSI plugin only.
  const direct = known ? STORAGE_DIRECT_CONTENT[sType] : undefined;
  // A type without a form shows its content, nodes and enable, and the rest of
  // its config read-only.
  const typeFields = useMemo(
    () => (known ? STORAGE_TYPE_FIELDS[sType] : []),
    [known, sType],
  );
  // A field no node knows is hidden, unless the storage already uses it.
  const shownFields = useMemo(
    () => offeredFields(typeFields, clusterNodes, initialParams),
    [typeFields, clusterNodes, initialParams],
  );
  // A type the store holds stays offered even if no node is known to take it,
  // and one Nexara does not list (a volume type) is kept as it is on save.
  const availableContent = useMemo(
    () =>
      known
        ? offeredContent(
            sType,
            clusterNodes,
            new Set((opened?.content ?? "").split(",") as StorageContentType[]),
          )
        : [],
    [known, sType, clusterNodes, opened],
  );
  const typeLabel = storageTypeLabel(storageType);
  const isPBS = sType === "pbs";
  // As Proxmox: the tab is for types that can hold backups, and masked while
  // the content has none.
  const tabbed = known && hasRetentionTab(storageType);
  const retentionOn = tabbed && selectedContent.has("backup");
  const shownTab = retentionOn ? tab : "settings";
  const retentionErrors = checkStorageRetention(retention);
  // Only an external Ceph cluster takes a credential here; see CEPH_SECRET_FIELD.
  const cephSecretDef = CEPH_SECRET_FIELD[sType];
  const showCephSecret =
    cephSecretDef !== undefined && (params["monhost"] ?? "").trim() !== "";
  const clearsMonhost =
    cephSecretDef !== undefined &&
    (initialParams["monhost"] ?? "") !== "" &&
    (params["monhost"] ?? "").trim() === "";
  // A storage that loaded without monitors is the cluster's own Ceph, whose
  // credential Proxmox derived from the local admin keyring when it was
  // added. Pointing it at another cluster needs that cluster's credential, so
  // an empty field cannot mean "keep the one Proxmox has" here.
  const cephSecretRequired =
    showCephSecret && (initialParams["monhost"] ?? "").trim() === "";

  // Initialize form from config when loaded
  useEffect(() => {
    // Wait for the fresh read: a copy kept from the last open carries a
    // digest that any other storage write has since made stale.
    if (configQuery.isSuccess && !configQuery.isFetching && !initialized) {
      const cfg = configQuery.data;
      const p: Record<string, string> = {};
      for (const field of typeFields) {
        const v = getConfigValue(cfg, field.key);
        if (v) p[field.key] = v;
      }
      setParams(p);
      setInitialParams(p);
      setOpened(cfg);

      // Parse content types
      const content = cfg.content ?? "";
      const contentSet = new Set<StorageContentType>(
        content.split(",").filter(Boolean) as StorageContentType[],
      );
      setSelectedContent(contentSet);

      setNodes(cfg.nodes ?? "");
      // Proxmox omits `disable` entirely when the storage is enabled.
      setEnabled(getConfigValue(cfg, "disable") !== "1");
      // As Proxmox's IScsiEdit: no content, "images" and "vm-vol" (PVE 9.2.29+)
      // all mean the LUNs are used directly.
      const lunsOn =
        content === "" || contentSet.has("images") || contentSet.has("vm-vol");
      setUseLuns(lunsOn);
      setInitialUseLuns(lunsOn);
      // The key itself is never loaded — the read carries only its
      // fingerprint — so the choice starts at "leave it alone".
      setEncryption(
        initialPBSEncryption(pbsKeyStatus(cfg["encryption-key"]) !== null),
      );
      setCephSecret("");
      setTab("settings");
      setRetention(storageRetentionOf(cfg));
      setInitialRetention(storageRetentionOf(cfg));
      setInitialized(true);
    }
  }, [
    configQuery.data,
    configQuery.isSuccess,
    configQuery.isFetching,
    initialized,
    typeFields,
  ]);

  const hasChanges = useMemo(() => {
    if (!configQuery.data) return false;
    return true; // Allow submit anytime form is loaded
  }, [configQuery.data]);

  // The one way the editor closes, whatever closes it: Cancel does not go
  // through the dialog's onOpenChange, and a Cancel that skipped this would
  // bring an abandoned choice — Remove the key, say — back on the next open,
  // ready to be sent with an unrelated change.
  function closeEditor() {
    setOpen(false);
    setInitialized(false);
    setOpened(null);
    setStale(false);
    setError(null);
    setEncryption(initialPBSEncryption(false));
    setCephSecret("");
    setTab("settings");
    updateMutation.reset();
  }

  function handleParamChange(key: string, value: string) {
    setParams((prev) => ({ ...prev, [key]: value }));
  }

  function toggleContent(ct: StorageContentType) {
    setSelectedContent((prev) => {
      const next = new Set(prev);
      if (next.has(ct)) {
        next.delete(ct);
      } else {
        next.add(ct);
      }
      return next;
    });
  }

  // Reads the storage again and starts the form over from it.
  function reload() {
    setStale(false);
    setError(null);
    void configQuery.refetch().then(() => {
      setInitialized(false);
      setOpened(null);
    });
  }

  function handleSubmit() {
    const cfg = opened;
    if (!cfg) return;
    setError(null);

    // Only type-specific fields whose value changed from the read the form
    // came from go out, and a cleared one goes in `delete`. Proxmox's PUT
    // /storage/{id} schema rejects backend-identifying fields like NFS
    // `export` even when echoed back unchanged (the fixed ones are skipped).
    const edit = storageEditRequest(initialParams, params, typeFields);
    const submitParams: Record<string, string> = edit.params;
    // Params Proxmox only clears via its `delete` list — an empty value is
    // dropped by the API layer, so "no nodes" has to be asked for explicitly.
    const deleteKeys: string[] = [...edit.delete];

    const currentContent = cfg.content ?? "";
    if (!known) {
      // Which content a plugin takes is its own: not edited without a form.
    } else if (direct !== undefined) {
      if (useLuns !== initialUseLuns) {
        submitParams["content"] = useLuns ? "images" : "none";
      }
    } else {
      const newContent = Array.from(selectedContent).join(",");
      if (newContent !== currentContent && selectedContent.size > 0) {
        submitParams["content"] = newContent;
      }
    }

    if (retentionOn) {
      if (retentionErrors !== undefined) {
        setError(t("editStorageDialog.checkTheValuesOnThe"));
        return;
      }
      const change = storageRetentionEdit(initialRetention, retention);
      Object.assign(submitParams, change.params);
      deleteKeys.push(...change.delete);
    }

    const newNodes = nodes.trim();
    const currentNodes = cfg.nodes ?? "";
    if (newNodes !== currentNodes) {
      if (newNodes === "") {
        deleteKeys.push("nodes");
      } else {
        submitParams["nodes"] = newNodes;
      }
    }

    const wasEnabled = getConfigValue(cfg, "disable") !== "1";
    if (enabled !== wasEnabled) {
      submitParams["disable"] = enabled ? "0" : "1";
    }

    // Never pre-filled, so anything here was typed: send it only then, and
    // only while the field is showing.
    if (showCephSecret && cephSecret.trim() !== "") {
      submitParams["keyring"] = cephSecret;
    }

    // Keep sends nothing about the key. A key Proxmox generates for
    // "autogen" is not handled here: useUpdateStorage hands it to the
    // app-wide must-save dialog (usePBSKeyStore), which outlives this dialog
    // and the page it is on.
    if (isPBS) {
      const request = pbsEncryptionRequest(encryption);
      if (request.param !== undefined) {
        submitParams["encryption-key"] = request.param;
      }
      if (request.remove) {
        deleteKeys.push("encryption-key");
      }
    }

    if (Object.keys(submitParams).length === 0 && deleteKeys.length === 0) {
      setError(t("editStorageDialog.noChangesToSave"));
      return;
    }

    settle(
      updateMutation.mutateAsync({
        clusterId,
        storageId,
        data: {
          params: submitParams,
          ...(deleteKeys.length > 0 ? { delete: deleteKeys.join(",") } : {}),
          ...(cfg.digest !== undefined ? { digest: cfg.digest } : {}),
        },
      }),
      {
        action: t("editStorageDialogActions.savingStorageStorageName", {
          storageName,
        }),
        onSuccess: () => {
          // closeEditor also drops the mutation's copy of the request and
          // response, either of which can hold a key; by now any generated
          // one is in usePBSKeyStore.
          closeEditor();
        },
        onError: (err) => {
          if (err instanceof ApiClientError && err.status === 409) {
            setStale(true);
            return;
          }
          setError(
            err instanceof Error
              ? err.message
              : t("editStorageDialog.failedToUpdateStorage"),
          );
        },
      },
    );
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (v) setOpen(true);
        else closeEditor();
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm" className="gap-1.5">
          {readOnly ? (
            <>
              <Eye className="h-3.5 w-3.5" />
              {t("configuration")}
            </>
          ) : (
            <>
              <Pencil className="h-3.5 w-3.5" />
              {t("editStorageDialog.edit")}
            </>
          )}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-baseline gap-x-2.5">
            {readOnly
              ? storageName
              : t("editStorageDialog.editStorageName", { storageName })}
            <span className="text-sm font-normal text-muted-foreground">
              {typeLabel}
            </span>
          </DialogTitle>
        </DialogHeader>

        {!initialized && !readFailed && (
          <div className="space-y-3 pt-2">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </div>
        )}

        {readFailed && (
          <p className="py-4 text-sm text-destructive">
            {t("editStorageDialog.failedToLoadStorageConfiguration")}
          </p>
        )}

        {initialized && configQuery.data && (
          <Tabs
            value={shownTab}
            onValueChange={(v) => {
              setTab(v === "retention" ? "retention" : "settings");
            }}
            className="space-y-4 pt-2"
          >
            {tabbed && (
              <TabsList>
                <TabsTrigger value="settings">
                  {t("editStorageDialog.general")}
                </TabsTrigger>
                <TabsTrigger value="retention" disabled={!retentionOn}>
                  {t("editStorageDialog.backupRetention")}
                </TabsTrigger>
              </TabsList>
            )}
            <TabsContent
              value="settings"
              forceMount
              className="space-y-4 data-[state=inactive]:hidden"
            >
              {/* Disables every control here, the ones the shared fields render
                included; the buttons sit outside it. */}
              <fieldset disabled={readOnly} className="min-w-0 space-y-4">
                {/* Storage name (read-only) */}
                <div className="space-y-1.5">
                  <Label>{t("editStorageDialog.id")}</Label>
                  <Input value={storageName} disabled />
                </div>

                {/* Type (read-only) */}
                <div className="space-y-1.5">
                  <Label>{t("editStorageDialog.type")}</Label>
                  <Input value={typeLabel} disabled />
                </div>

                {/* Type-specific fields */}
                {shownFields
                  .filter((field) => fieldShown(field, params))
                  .map((field) => (
                    <div key={field.key} className="space-y-1.5">
                      <Label htmlFor={`edit-${field.key}`}>
                        {field.label}
                        {field.required && (
                          <span className="ml-1 text-destructive">*</span>
                        )}
                      </Label>
                      {field.fixed ? (
                        <>
                          <Input
                            id={`edit-${field.key}`}
                            value={params[field.key] ?? ""}
                            disabled
                          />
                          <p className="text-xs text-muted-foreground">
                            {t("editStorageDialog.setWhenTheStorageWas")}
                          </p>
                        </>
                      ) : field.scan === "iscsi" && !readOnly ? (
                        <ISCSITargetField
                          id={`edit-${field.key}`}
                          clusterId={clusterId}
                          portal={params[field.scanFrom ?? "portal"] ?? ""}
                          value={params[field.key] ?? ""}
                          onChange={(v) => {
                            handleParamChange(field.key, v);
                          }}
                          placeholder={field.placeholder}
                        />
                      ) : field.type === "select" && field.options ? (
                        <Select
                          value={
                            params[field.key] ||
                            (field.options.some((o) => o.value === "")
                              ? "_empty"
                              : "")
                          }
                          onValueChange={(v) => {
                            handleParamChange(
                              field.key,
                              v === "_empty" ? "" : v,
                            );
                          }}
                          disabled={readOnly}
                        >
                          <SelectTrigger id={`edit-${field.key}`}>
                            <SelectValue
                              placeholder={t("editStorageDialog.select")}
                            />
                          </SelectTrigger>
                          <SelectContent>
                            {field.options.map((opt) => (
                              <SelectItem
                                key={opt.value}
                                value={opt.value || "_empty"}
                              >
                                {opt.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      ) : field.type === "checkbox" ? (
                        <div className="flex items-center gap-2">
                          <Checkbox
                            id={`edit-${field.key}`}
                            checked={checkboxChecked(field, params[field.key])}
                            onCheckedChange={(checked) => {
                              handleParamChange(
                                field.key,
                                checkboxValue(field, checked === true),
                              );
                            }}
                            disabled={readOnly || field.fixedOnEdit === true}
                          />
                          <Label
                            htmlFor={`edit-${field.key}`}
                            className="text-sm font-normal"
                          >
                            {field.help ?? t("editStorageDialog.enable")}
                          </Label>
                        </div>
                      ) : (
                        <Input
                          id={`edit-${field.key}`}
                          type={
                            field.type === "password"
                              ? "password"
                              : field.type === "number"
                                ? "number"
                                : "text"
                          }
                          value={params[field.key] ?? ""}
                          onChange={(e) => {
                            handleParamChange(field.key, e.target.value);
                          }}
                          // A storage credential, never the Nexara login a browser
                          // would otherwise offer to fill in.
                          autoComplete={
                            field.type === "password"
                              ? "new-password"
                              : undefined
                          }
                          placeholder={field.placeholder}
                        />
                      )}
                      {field.help !== undefined &&
                        field.type !== "checkbox" && (
                          <p className="text-xs text-muted-foreground">
                            {field.help}
                          </p>
                        )}
                      {field.fixedOnEdit === true && (
                        <p className="text-xs text-muted-foreground">
                          {t("editStorageDialog.setWhenTheStorageWas")}
                        </p>
                      )}
                      <FieldNotes
                        field={field}
                        nodes={clusterNodes}
                        editing={!readOnly}
                      />
                    </div>
                  ))}

                {clearsMonhost && (
                  <p className="text-xs text-muted-foreground">
                    {t("editStorageDialog.withoutMonitorHostsTheStorage")}
                  </p>
                )}

                {/* A secret is never read back, so there is nothing to show. */}
                {cephSecretDef && showCephSecret && !readOnly && (
                  <CephSecretField
                    id="edit-ceph-secret"
                    def={cephSecretDef}
                    value={cephSecret}
                    onChange={setCephSecret}
                    editing={!cephSecretRequired}
                    required={cephSecretRequired}
                  />
                )}

                {isPBS && (
                  <PBSEncryptionField
                    idPrefix="edit"
                    storage={storageName}
                    current={configQuery.data["encryption-key"]}
                    value={encryption}
                    onChange={setEncryption}
                  />
                )}

                {!known && <UnknownTypeConfig config={configQuery.data} />}

                {/* Content Types (iSCSI and NVMe-oF express their single choice as a toggle) */}
                {!known ? null : direct !== undefined ? (
                  <div className="space-y-1.5">
                    <div className="flex items-center gap-2">
                      <Checkbox
                        id="edit-storage-luns"
                        checked={useLuns}
                        onCheckedChange={(checked) => {
                          setUseLuns(checked === true);
                        }}
                        disabled={readOnly}
                      />
                      <Label
                        htmlFor="edit-storage-luns"
                        className="text-sm font-normal"
                      >
                        {direct.label}
                      </Label>
                    </div>
                    <p className="text-xs text-muted-foreground">
                      {direct.help}
                    </p>
                  </div>
                ) : (
                  <ContentTypePicker
                    available={availableContent}
                    selected={selectedContent}
                    onToggle={toggleContent}
                    nodes={clusterNodes}
                    readOnly={readOnly}
                    excluded={STORAGE_TYPE_NO_VOLUME_TYPES[sType]}
                  />
                )}

                {/* Nodes */}
                <div className="space-y-1.5">
                  <Label htmlFor="edit-nodes">
                    {t("editStorageDialog.nodesOptional")}
                  </Label>
                  <NodeRestrictionField
                    id="edit-nodes"
                    clusterId={clusterId}
                    value={nodes}
                    onChange={setNodes}
                  />
                  <p className="text-xs text-muted-foreground">
                    {t("editStorageDialog.restrictStorageToSpecificCluster")}
                  </p>
                </div>

                {/* Enabled */}
                <div className="space-y-1.5">
                  <div className="flex items-center gap-2">
                    <Checkbox
                      id="edit-storage-enabled"
                      checked={enabled}
                      onCheckedChange={(checked) => {
                        setEnabled(checked === true);
                      }}
                      disabled={readOnly}
                    />
                    <Label
                      htmlFor="edit-storage-enabled"
                      className="text-sm font-normal"
                    >
                      {t("editStorageDialog.enable")}
                    </Label>
                  </div>
                  <p className="text-xs text-muted-foreground">
                    {t("editStorageDialog.disabledStorageStaysConfiguredBut")}
                  </p>
                </div>

                {known && (
                  <SetOutsideNexara
                    other={configQuery.data.other}
                    shown={new Set(typeFields.map((f) => f.key))}
                  />
                )}
              </fieldset>
            </TabsContent>
            <TabsContent value="retention">
              <fieldset disabled={readOnly} className="min-w-0">
                <StorageRetentionTab
                  value={retention}
                  onChange={setRetention}
                  errors={retentionErrors}
                  idPrefix="edit-retention"
                  isPBS={isPBS}
                />
              </fieldset>
            </TabsContent>

            {stale && (
              <p className="text-sm text-destructive">
                {t("editStorageDialog.theStorageConfigurationChangedSince")}{" "}
                <Button
                  variant="link"
                  size="sm"
                  className="h-auto p-0"
                  onClick={reload}
                >
                  {t("editStorageDialog.reload")}
                </Button>
              </p>
            )}
            {error && <p className="text-sm text-destructive">{error}</p>}

            <div className="flex justify-end gap-2 pt-2">
              {/* Not disabled while the save runs: closing then is safe, as
                  it is by Escape or the close button — the key Proxmox
                  generates still reaches the must-save dialog. */}
              <Button variant="outline" onClick={closeEditor}>
                {readOnly ? t("common:close") : t("editStorageDialog.cancel")}
              </Button>
              {!readOnly && (
                <Button
                  onClick={handleSubmit}
                  disabled={
                    !hasChanges ||
                    updateMutation.isPending ||
                    (isPBS && !pbsEncryptionReady(encryption)) ||
                    (cephSecretRequired && !cephSecret.trim())
                  }
                >
                  {updateMutation.isPending
                    ? t("editStorageDialog.saving")
                    : t("editStorageDialog.saveChanges")}
                </Button>
              )}
            </div>
          </Tabs>
        )}
      </DialogContent>
    </Dialog>
  );
}
