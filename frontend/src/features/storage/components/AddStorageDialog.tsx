import { useMemo, useRef, useState } from "react";
import {
  PVE_FEATURES,
  PVE_NODE_FEATURES,
  everyNodeAtLeast,
  isNodePVEAtLeast,
} from "@/lib/pve-version";
import { Plus } from "lucide-react";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useCreateStorage, useStoragePlugins } from "../api/storage-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  CephPickField,
  CephSecretField,
  FieldNotes,
  ISCSITargetField,
  NodeRestrictionField,
} from "./StorageFormFields";
import {
  checkboxChecked,
  checkboxValue,
  fieldDefaults,
  own,
  fieldShown,
  offeredContent,
  offeredFields,
} from "../lib/storage-edit";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { PBSEncryptionField } from "./PBSEncryptionField";
import { ContentTypePicker } from "./ContentTypePicker";
import { ScanField } from "./ScanField";
import { pluginContent, pluginFields } from "../lib/plugin-fields";
import { PBSDatastoreField, PBSServerSource } from "./PBSServerSource";
import { usePBSPinnedCertificate } from "@/features/pbs-server/certificates/api/pbs-certificate-queries";
import { PBSNamespaceSelect } from "@/features/backup/components/PBSNamespaceSelect";
import { usePermissions } from "@/hooks/usePermissions";
import type { StorageContentType } from "../types/storage";
import { isFormStorageType } from "../types/storage";
import {
  CEPH_SECRET_FIELD,
  STORAGE_DIRECT_CONTENT,
  STORAGE_TYPE_NO_VOLUME_TYPES,
  STORAGE_TYPE_DEFAULT_CONTENT,
  STORAGE_TYPE_LABELS,
  STORAGE_TYPE_FIELDS,
} from "../types/storage";
import {
  initialPBSEncryption,
  pbsEncryptionReady,
  pbsEncryptionRequest,
  type PBSEncryptionChoice,
} from "../lib/pbs-encryption";
import {
  pbsSourceRequest,
  pbsSuppliedFields,
  type PBSSource,
} from "../lib/pbs-source";
import {
  checkStorageRetention,
  hasRetentionTab,
  newStorageRetention,
  storageRetentionCreate,
  type StorageRetention,
} from "../lib/storage-retention";
import { StorageRetentionTab } from "./StorageRetentionTab";
import { useTranslation } from "react-i18next";

interface AddStorageDialogProps {
  clusterId: string;
  /** Named in the title, for a page that shows more than one cluster. */
  clusterName?: string | undefined;
  /**
   * How the built-in trigger is drawn: a page's one primary button, or an
   * outline button where several triggers share a screen.
   */
  triggerVariant?: "default" | "outline";
  /**
   * When provided, the dialog runs in controlled mode and the built-in
   * trigger button is hidden. The caller is responsible for opening it
   * (e.g. from a context menu item).
   */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}

const ALL_STORAGE_TYPES: string[] = Object.keys(STORAGE_TYPE_LABELS);

/**
 * What the ID field keeps of what is typed, or of a datastore's name: the
 * characters a Proxmox storage id may hold (the storage-id format).
 */
function storageID(value: string): string {
  return value.replace(/[^a-zA-Z0-9._-]/g, "");
}

export function AddStorageDialog({
  clusterId,
  clusterName,
  triggerVariant = "default",
  open: openProp,
  onOpenChange,
}: AddStorageDialogProps) {
  const { t } = useTranslation("storage");
  const [internalOpen, setInternalOpen] = useState(false);
  const controlled = openProp !== undefined;
  const open = controlled ? openProp : internalOpen;
  const setOpen = (v: boolean) => {
    if (!controlled) setInternalOpen(v);
    onOpenChange?.(v);
  };
  // A built-in type, or the type of a third-party plugin Proxmox lists.
  const [storageType, setStorageType] = useState<string>("dir");
  const [storageName, setStorageName] = useState("");
  const [params, setParams] = useState<Record<string, string>>({});
  const [selectedContent, setSelectedContent] = useState<
    Set<StorageContentType>
  >(new Set());
  const [nodes, setNodes] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [useLuns, setUseLuns] = useState(true);
  const directDefault = (type: string) =>
    isFormStorageType(type)
      ? (STORAGE_DIRECT_CONTENT[type]?.defaultOn ?? true)
      : true;
  const [encryption, setEncryption] = useState<PBSEncryptionChoice>(() =>
    initialPBSEncryption(false),
  );
  const [cephSecret, setCephSecret] = useState("");
  // The fields whose value was picked from this cluster's Ceph list rather
  // than typed: only those are dropped once Monitor hosts names another one.
  const pickedKeys = useRef(new Set<string>());
  const [tab, setTab] = useState<"settings" | "retention">("settings");
  // A new storage keeps every backup, as Proxmox's Add window starts.
  const [retention, setRetention] =
    useState<StorageRetention>(newStorageRetention);
  const [error, setError] = useState<string | null>(null);
  // A PBS server registered under Backup, picked to fill the PBS fields in.
  const [pbsSource, setPbsSource] = useState<PBSSource | null>(null);
  // Proxmox does not know the CAs imported into Nexara, so a server only one of
  // them vouches for goes with its fingerprint. The server side sees to that
  // itself when it sends the server's own token.
  const sourceCertificate = usePBSPinnedCertificate(
    pbsSource !== null &&
      pbsSource.credentials !== "server-token" &&
      pbsSource.server.tls_fingerprint === ""
      ? pbsSource.server.id
      : "",
  );
  // Until the ID is typed, a PBS storage's follows its datastore: backup
  // coverage ties the two by name (internal/reports/gen_backup.go).
  const [idTyped, setIdTyped] = useState(false);

  const createMutation = useCreateStorage();
  // The dialog shows a failure itself (the hook opts out of the app's toast),
  // and one that lands after it was closed is toasted instead.
  const settle = useSaveOutcome(open);
  const { hasPermission } = usePermissions();

  // PVE models "use LUNs directly" as the content type rather than a flag of its
  // own, and offers it for the kernel iSCSI plugin only — iSCSI Direct always
  // exposes its LUNs as disk images.
  const builtin = isFormStorageType(storageType) ? storageType : undefined;
  const direct =
    builtin === undefined ? undefined : STORAGE_DIRECT_CONTENT[builtin];

  const { data: clusterNodes } = useClusterNodes(clusterId);
  // Plugins installed separately have a form of their own, drawn from the schema
  // Proxmox describes them with (nothing here for a node before 9.2.29).
  const { data: customPlugins } = useStoragePlugins(clusterId, "custom", open);
  const plugin =
    builtin === undefined
      ? customPlugins?.find((p) => p.type === storageType)
      : undefined;
  function fieldsFor(type: string) {
    if (isFormStorageType(type)) return STORAGE_TYPE_FIELDS[type];
    const found = customPlugins?.find((p) => p.type === type);
    return found === undefined ? [] : pluginFields(found);
  }
  // PVE 9 dropped GlusterFS (libpve-storage-perl 9.0.1): offered while a node
  // below it, or one not known yet, could still hold the plugin. NVMe over
  // Fabrics is the reverse: Proxmox refuses it until every node runs 9.2.38.
  const offeredTypes = useMemo(
    () =>
      ALL_STORAGE_TYPES.filter((t) => {
        if (t === "nvmeof") {
          return (
            !!clusterNodes?.length &&
            everyNodeAtLeast(
              clusterNodes.map((n) => n.pve_version),
              PVE_NODE_FEATURES.STORAGE_NVMEOF,
            )
          );
        }
        return (
          t !== "glusterfs" ||
          !clusterNodes?.length ||
          // An unknown version is not at least anything: still offered.
          clusterNodes.some(
            (n) =>
              !isNodePVEAtLeast(n.pve_version, PVE_FEATURES.GLUSTERFS_DROPPED),
          )
        );
      }).concat(
        (customPlugins ?? [])
          .map((p) => p.type)
          .filter((type) => !isFormStorageType(type)),
      ),
    [clusterNodes, customPlugins],
  );
  const typeFields = useMemo(
    () =>
      offeredFields(
        builtin !== undefined
          ? STORAGE_TYPE_FIELDS[builtin]
          : plugin === undefined
            ? []
            : pluginFields(plugin),
        clusterNodes,
        {},
      ),
    [builtin, plugin, clusterNodes],
  );
  const availableContent = useMemo(
    () =>
      builtin !== undefined
        ? offeredContent(builtin, clusterNodes, new Set())
        : plugin === undefined
          ? []
          : pluginContent(plugin).available,
    [builtin, plugin, clusterNodes],
  );
  const isPBS = storageType === "pbs";
  // As Proxmox: the tab is for types that can hold backups, and masked while
  // the content has none.
  const tabbed = hasRetentionTab(storageType);
  const retentionOn = tabbed && selectedContent.has("backup");
  const shownTab = retentionOn ? tab : "settings";
  const retentionErrors = checkStorageRetention(retention);
  const source = isPBS ? pbsSource : null;
  const supplied = useMemo(() => pbsSuppliedFields(source), [source]);
  const datastore = params["datastore"] ?? "";
  // Only an external Ceph cluster takes a credential here; see CEPH_SECRET_FIELD.
  const cephSecretDef =
    builtin === undefined ? undefined : CEPH_SECRET_FIELD[builtin];
  const showCephSecret =
    cephSecretDef !== undefined && (params["monhost"] ?? "").trim() !== "";
  // Without Monitor hosts the storage is this cluster's own Ceph, whose pools
  // and file systems can be picked from, given the right to read them.
  const pickFromCeph =
    (params["monhost"] ?? "").trim() === "" && hasPermission("view", "ceph");

  const hasAllRequired = useMemo(() => {
    if (!storageName.trim()) return false;
    for (const field of typeFields) {
      if (supplied.has(field.key) || !fieldShown(field, params)) continue;
      if (field.required && !own(params, field.key)?.trim()) return false;
    }
    // Required once showing, as the Proxmox GUI has it (allowBlank: false in
    // RBDEdit.js and CephFSEdit.js): left out, Proxmox would copy this
    // cluster's own admin keyring for a storage on another cluster.
    if (showCephSecret && !cephSecret.trim()) return false;
    if (isPBS && !pbsEncryptionReady(encryption)) return false;
    // Proxmox's content selector of a third-party plugin has no empty choice.
    if (plugin !== undefined && selectedContent.size === 0) return false;
    return true;
  }, [
    storageName,
    params,
    typeFields,
    supplied,
    showCephSecret,
    cephSecret,
    isPBS,
    encryption,
    plugin,
    selectedContent,
  ]);

  function resetForm(type: string = storageType) {
    setStorageName("");
    setParams(fieldDefaults(fieldsFor(type)));
    pickedKeys.current.clear();
    setSelectedContent(new Set());
    setNodes("");
    setEnabled(true);
    setUseLuns(directDefault(type));
    setEncryption(initialPBSEncryption(false));
    setCephSecret("");
    setTab("settings");
    setRetention(newStorageRetention());
    setError(null);
    setPbsSource(null);
    setIdTyped(false);
    createMutation.reset();
  }

  // A pasted key, a Ceph credential, a typed password and a failed request's
  // variables are not kept once the dialog closes. Opened from the storage
  // tree's context menu the dialog is controlled, and reopening it that way
  // does not reset the form, so they would otherwise come straight back. The
  // rest of the form is kept, as it always was.
  function forgetSecrets() {
    setEncryption(initialPBSEncryption(false));
    setCephSecret("");
    const passwords = new Set(
      typeFields.filter((f) => f.type === "password").map((f) => f.key),
    );
    setParams((prev) =>
      Object.fromEntries(
        Object.entries(prev).filter(([key]) => !passwords.has(key)),
      ),
    );
    createMutation.reset();
  }

  function handleTypeChange(newType: string) {
    setStorageType(newType);
    setParams(fieldDefaults(fieldsFor(newType)));
    pickedKeys.current.clear();
    // What Proxmox's editor for the type preselects.
    setSelectedContent(
      new Set(
        isFormStorageType(newType)
          ? STORAGE_TYPE_DEFAULT_CONTENT[newType]
          : (() => {
              const found = customPlugins?.find((p) => p.type === newType);
              return found === undefined ? [] : pluginContent(found).defaults;
            })(),
      ),
    );
    setUseLuns(directDefault(newType));
    setEncryption(initialPBSEncryption(false));
    setCephSecret("");
    setError(null);
    setPbsSource(null);
  }

  function handleParamChange(key: string, value: string, picked = false) {
    const dropped = new Set(pickedKeys.current);
    if (key === "monhost") {
      if (value.trim() !== "") pickedKeys.current.clear();
    } else if (picked) {
      pickedKeys.current.add(key);
    } else {
      pickedKeys.current.delete(key);
    }
    setParams((prev) => {
      const next = { ...prev, [key]: value };
      // Proxmox ticks Shared once an LVM base volume is chosen.
      if (
        storageType === "lvm" &&
        key === "base" &&
        value.trim() !== "" &&
        (prev["base"] ?? "").trim() === ""
      ) {
        next["shared"] = "1";
      }
      // A pool or file system picked from this cluster's Ceph is not another
      // cluster's: once Monitor hosts names one, a picked field starts empty,
      // which leaves Proxmox's own default. A typed one is the operator's.
      if (
        key === "monhost" &&
        value.trim() !== "" &&
        (prev["monhost"] ?? "").trim() === ""
      ) {
        return Object.fromEntries(
          Object.entries(next).filter(([k]) => !dropped.has(k)),
        );
      }
      return next;
    });
    if (isPBS && key === "datastore" && !idTyped) {
      setStorageName(storageID(value));
    }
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

  function handleSubmit() {
    if (!hasAllRequired) return;
    setError(null);
    if (retentionOn && retentionErrors !== undefined) {
      setError(t("addStorageDialog.checkTheValuesOnThe"));
      return;
    }

    // A ticked-off setting of a newer plugin option is left out, not sent as 0:
    // an older node would refuse the key.
    // A field the form hides (another provider's) is left out too.
    const leftOut = new Set(
      typeFields
        .filter(
          (field) =>
            !fieldShown(field, params) ||
            (field.deleteEmpty === true &&
              (own(params, field.key) ?? "") === ""),
        )
        .map((field) => field.key),
    );
    const submitParams: Record<string, string> = Object.fromEntries(
      Object.entries(params).filter(([key]) => !leftOut.has(key)),
    );

    // Add content types. For iSCSI the choice is binary and carried by the LUNs
    // toggle: "images" hands the LUNs to guests as disks, "none" leaves the
    // target as a raw base for an LVM group stacked on top of it.
    if (direct !== undefined) {
      submitParams["content"] = useLuns ? "images" : "none";
    } else if (selectedContent.size > 0) {
      submitParams["content"] = Array.from(selectedContent).join(",");
    }

    if (retentionOn) {
      Object.assign(submitParams, storageRetentionCreate(retention));
    }

    // Add nodes restriction
    if (nodes.trim()) {
      submitParams["nodes"] = nodes.trim();
    }

    // Only sent when off: Proxmox defaults new storage to enabled.
    if (!enabled) {
      submitParams["disable"] = "1";
    }

    // Sent only when typed, and only while the field is showing: a keyring
    // typed before Monitor hosts was cleared again must not go along.
    if (showCephSecret && cephSecret.trim() !== "") {
      submitParams["keyring"] = cephSecret;
    }

    // A key Proxmox generates for "autogen" is not handled here: useCreateStorage
    // hands it to the app-wide must-save dialog (usePBSKeyStore), which
    // outlives this dialog and the page it is on.
    if (isPBS) {
      const request = pbsEncryptionRequest(encryption);
      if (request.param !== undefined) {
        submitParams["encryption-key"] = request.param;
      }
    }

    // From a picked PBS server, its own fields go as it says, whatever the
    // form held for them before it was picked.
    const fromSource =
      source === null
        ? { params: submitParams }
        : pbsSourceRequest(
            source,
            submitParams,
            sourceCertificate.data?.storage_fingerprint,
          );

    settle(
      createMutation.mutateAsync({
        clusterId,
        data: {
          storage: storageName.trim(),
          type: storageType,
          ...fromSource,
        },
      }),
      {
        action: t("addStorageDialogActions.addingStorageStorageName", {
          storageName: storageName.trim(),
        }),
        onSuccess: () => {
          resetForm();
          setOpen(false);
        },
        onError: (err) => {
          setError(
            err instanceof Error
              ? err.message
              : t("addStorageDialog.failedToCreateStorage"),
          );
        },
      },
    );
  }

  // Adding a store takes manage:storage on the cluster, which the create
  // handler checks; without it there is no Add storage at all.
  if (!hasPermission("manage", "storage")) return null;

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (v) {
          resetForm("dir");
          setStorageType("dir");
          setSelectedContent(new Set(STORAGE_TYPE_DEFAULT_CONTENT["dir"]));
        } else {
          forgetSecrets();
        }
      }}
    >
      {!controlled && (
        <DialogTrigger asChild>
          <Button size="sm" variant={triggerVariant} className="gap-1.5">
            <Plus className="h-4 w-4" />
            {t("addStorageDialog.addStorage")}
          </Button>
        </DialogTrigger>
      )}
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-baseline gap-x-2.5">
            {t("addStorageDialog.addStorage")}
            {clusterName !== undefined && (
              <span className="text-sm font-normal text-muted-foreground">
                {t("addStorageDialog.toClusterName", { clusterName })}
              </span>
            )}
          </DialogTitle>
        </DialogHeader>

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
                {t("addStorageDialog.general")}
              </TabsTrigger>
              <TabsTrigger value="retention" disabled={!retentionOn}>
                {t("addStorageDialog.backupRetention")}
              </TabsTrigger>
            </TabsList>
          )}
          <TabsContent
            value="settings"
            forceMount
            className="space-y-4 data-[state=inactive]:hidden"
          >
            {/* Storage Name */}
            <div className="space-y-1.5">
              <Label htmlFor="storage-name">{t("addStorageDialog.id")}</Label>
              <Input
                id="storage-name"
                value={storageName}
                onChange={(e) => {
                  const id = storageID(e.target.value);
                  setStorageName(id);
                  setIdTyped(id !== "");
                }}
                placeholder="my-storage"
                autoFocus
              />
              <p className="text-xs text-muted-foreground">
                {t("addStorageDialog.lettersDigitsDotsDashesAnd")}
              </p>
              {isPBS &&
                datastore !== "" &&
                storageName !== "" &&
                storageName !== datastore && (
                  <p className="text-xs text-muted-foreground">
                    {t("addStorageDialog.backupCoverageTiesAPbs", {
                      datastore,
                    })}
                  </p>
                )}
            </div>

            {/* Storage Type */}
            <div className="space-y-1.5">
              <Label htmlFor="storage-type">{t("addStorageDialog.type")}</Label>
              <Select
                value={storageType}
                onValueChange={(v) => {
                  handleTypeChange(v);
                }}
              >
                <SelectTrigger id="storage-type">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {offeredTypes.map((type) => (
                    <SelectItem key={type} value={type}>
                      {isFormStorageType(type)
                        ? STORAGE_TYPE_LABELS[type]
                        : t("addStorageDialog.namePlugin", {
                            name:
                              customPlugins?.find((p) => p.type === type)
                                ?.display_name ?? type,
                          })}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            {isPBS && (
              <PBSServerSource
                value={pbsSource}
                onChange={(next) => {
                  // A datastore picked for one server is not another's,
                  // nor its namespace.
                  if (next?.server.id !== pbsSource?.server.id) {
                    handleParamChange("datastore", "");
                    setParams((prev) =>
                      Object.fromEntries(
                        Object.entries(prev).filter(([k]) => k !== "namespace"),
                      ),
                    );
                  }
                  setPbsSource(next);
                }}
                clusterId={clusterId}
                canManagePBS={hasPermission("manage", "pbs")}
              />
            )}

            {/* Type-specific fields */}
            {typeFields
              .filter(
                (field) =>
                  !supplied.has(field.key) && fieldShown(field, params),
              )
              .map((field) => (
                <div key={field.key} className="space-y-1.5">
                  <Label htmlFor={`field-${field.key}`}>
                    {field.label}
                    {field.required && (
                      <span className="ml-1 text-destructive">*</span>
                    )}
                  </Label>
                  {source !== null && field.key === "datastore" ? (
                    <PBSDatastoreField
                      id={`field-${field.key}`}
                      serverId={source.server.id}
                      value={datastore}
                      onChange={(v) => {
                        handleParamChange(field.key, v);
                      }}
                    />
                  ) : source !== null && field.key === "namespace" ? (
                    // The picked datastore's namespaces, read from the server;
                    // typed when they cannot be, as Proxmox's field always is.
                    <PBSNamespaceSelect
                      id={`field-${field.key}`}
                      pbsId={source.server.id}
                      store={datastore}
                      value={own(params, field.key) ?? ""}
                      onChange={(v) => {
                        handleParamChange(field.key, v);
                      }}
                    />
                  ) : field.pick !== undefined && pickFromCeph ? (
                    <CephPickField
                      id={`field-${field.key}`}
                      clusterId={clusterId}
                      kind={field.pick}
                      value={own(params, field.key) ?? ""}
                      onChange={(v, picked) => {
                        handleParamChange(field.key, v, picked);
                      }}
                      placeholder={field.placeholder}
                    />
                  ) : field.scan === "iscsi" ? (
                    <ISCSITargetField
                      id={`field-${field.key}`}
                      clusterId={clusterId}
                      portal={params[field.scanFrom ?? "portal"] ?? ""}
                      value={own(params, field.key) ?? ""}
                      onChange={(v) => {
                        handleParamChange(field.key, v);
                      }}
                      placeholder={field.placeholder}
                    />
                  ) : field.scan !== undefined ? (
                    <ScanField
                      id={`field-${field.key}`}
                      clusterId={clusterId}
                      kind={field.scan}
                      params={params}
                      restrictNodes={nodes}
                      value={own(params, field.key) ?? ""}
                      onChange={(v) => {
                        handleParamChange(field.key, v);
                      }}
                      placeholder={field.placeholder}
                    />
                  ) : field.type === "select" && field.options ? (
                    <Select
                      value={
                        own(params, field.key) ||
                        (field.options.some((o) => o.value === "")
                          ? "_empty"
                          : "")
                      }
                      onValueChange={(v) => {
                        // "Default" is no value: the key is left out, since Proxmox
                        // takes an omitted one as its default and 400s on "_empty".
                        if (v === "_empty") {
                          setParams((prev) =>
                            Object.fromEntries(
                              Object.entries(prev).filter(
                                ([k]) => k !== field.key,
                              ),
                            ),
                          );
                        } else {
                          handleParamChange(field.key, v);
                        }
                      }}
                    >
                      <SelectTrigger id={`field-${field.key}`}>
                        <SelectValue
                          placeholder={t("addStorageDialog.select")}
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
                        id={`field-${field.key}`}
                        checked={checkboxChecked(field, own(params, field.key))}
                        onCheckedChange={(checked) => {
                          handleParamChange(
                            field.key,
                            checkboxValue(field, checked === true),
                          );
                        }}
                      />
                      <Label
                        htmlFor={`field-${field.key}`}
                        className="text-sm font-normal"
                      >
                        {field.help ?? t("addStorageDialog.enable")}
                      </Label>
                    </div>
                  ) : (
                    <Input
                      id={`field-${field.key}`}
                      type={
                        field.type === "password"
                          ? "password"
                          : field.type === "number"
                            ? "number"
                            : "text"
                      }
                      value={own(params, field.key) ?? ""}
                      onChange={(e) => {
                        handleParamChange(field.key, e.target.value);
                      }}
                      // A storage credential, never the Nexara login a browser
                      // would otherwise offer to fill in.
                      autoComplete={
                        field.type === "password" ? "new-password" : undefined
                      }
                      placeholder={field.placeholder}
                    />
                  )}
                  {field.help !== undefined && field.type !== "checkbox" && (
                    <p className="text-xs text-muted-foreground">
                      {field.help}
                    </p>
                  )}
                  <FieldNotes
                    field={field}
                    nodes={clusterNodes}
                    editing={false}
                  />
                </div>
              ))}

            {cephSecretDef && showCephSecret && (
              <CephSecretField
                id="field-ceph-secret"
                def={cephSecretDef}
                value={cephSecret}
                onChange={setCephSecret}
                editing={false}
                required
              />
            )}

            {isPBS && (
              <PBSEncryptionField
                idPrefix="add"
                storage={storageName}
                value={encryption}
                onChange={setEncryption}
              />
            )}

            {/* Content Types (iSCSI and NVMe-oF express their single choice as a toggle) */}
            {direct !== undefined ? (
              <div className="space-y-1.5">
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="storage-luns"
                    checked={useLuns}
                    onCheckedChange={(checked) => {
                      setUseLuns(checked === true);
                    }}
                  />
                  <Label htmlFor="storage-luns" className="text-sm font-normal">
                    {direct.label}
                  </Label>
                </div>
                <p className="text-xs text-muted-foreground">{direct.help}</p>
              </div>
            ) : (
              <ContentTypePicker
                available={availableContent}
                selected={selectedContent}
                onToggle={toggleContent}
                nodes={clusterNodes}
                withVolumeTypes={builtin !== undefined}
                excluded={STORAGE_TYPE_NO_VOLUME_TYPES[storageType]}
              />
            )}

            {/* Nodes restriction */}
            <div className="space-y-1.5">
              <Label htmlFor="storage-nodes">
                {t("addStorageDialog.nodesOptional")}
              </Label>
              <NodeRestrictionField
                id="storage-nodes"
                clusterId={clusterId}
                value={nodes}
                onChange={setNodes}
              />
              <p className="text-xs text-muted-foreground">
                {t("addStorageDialog.restrictStorageToSpecificCluster")}
              </p>
            </div>

            {/* Enabled */}
            <div className="space-y-1.5">
              <div className="flex items-center gap-2">
                <Checkbox
                  id="storage-enabled"
                  checked={enabled}
                  onCheckedChange={(checked) => {
                    setEnabled(checked === true);
                  }}
                />
                <Label
                  htmlFor="storage-enabled"
                  className="text-sm font-normal"
                >
                  {t("addStorageDialog.enable")}
                </Label>
              </div>
              <p className="text-xs text-muted-foreground">
                {t("addStorageDialog.disabledStorageStaysConfiguredBut")}
              </p>
            </div>
          </TabsContent>
          <TabsContent value="retention">
            <StorageRetentionTab
              value={retention}
              onChange={setRetention}
              errors={retentionErrors}
              idPrefix="storage-retention"
              isPBS={isPBS}
            />
          </TabsContent>

          {/* Error */}
          {error && <p className="text-sm text-destructive">{error}</p>}

          {/* Submit */}
          <div className="flex justify-end gap-2 pt-2">
            {/* Not disabled while the create runs: closing then is safe,
                as it is by Escape or the close button — the key Proxmox
                generates still reaches the must-save dialog. */}
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false);
                forgetSecrets();
              }}
            >
              {t("addStorageDialog.cancel")}
            </Button>
            <Button
              onClick={handleSubmit}
              disabled={
                !hasAllRequired ||
                createMutation.isPending ||
                sourceCertificate.isLoading
              }
            >
              {createMutation.isPending
                ? t("addStorageDialog.creating")
                : t("addStorageDialog.createStorage")}
            </Button>
          </div>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
