import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DetailField } from "@/components/DetailField";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { DefGrid, Panel } from "@/components/page/Panel";
import { Segmented } from "@/components/ui/segmented";
import { Tabs, TabsContent } from "@/components/ui/tabs";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  DialogDescription,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
  ShieldCheck,
  Upload,
} from "lucide-react";
import { toast } from "sonner";
import { ApiClientError, sessionScope } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { Textarea } from "@/components/ui/textarea";
import { useTaskLogStore } from "@/stores/task-log-store";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  useACMEAccounts,
  useACMEPlugins,
  useACMEChallengeSchema,
  useCreateACMEPlugin,
  useDeleteACMEPlugin,
  useDeleteNodeCertificate,
  useNodeCertificates,
  useOrderNodeCertificate,
  useRenewNodeCertificate,
  useNodeACMEConfig,
  useSetNodeACMEConfig,
} from "@/features/acme/api/acme-queries";
import type { NodeACMEConfig } from "@/features/acme/api/acme-queries";
import {
  ACME_DOMAIN_KEYS,
  type NodeACMEDomain,
  accountWrite,
  buildDomainEntry,
  nodeACMEAccount,
  nodeACMEDomains,
  parseDomainEntry,
  removeDomainWrite,
} from "@/features/acme/lib/node-acme";
import { EditACMEPluginDialog } from "@/features/acme/components/EditACMEPluginDialog";
import { CustomCertificateDialog } from "@/features/acme/components/CustomCertificateDialog";
import { PIN_SENTENCE, warnPin } from "@/features/acme/lib/pin-warning";
import { ViewCertificateButton } from "@/features/acme/components/ViewCertificateButton";
import { publicKeyText } from "@/features/acme/lib/public-key-text";
import { getSchemaDataFields } from "@/features/acme/lib/schema-fields";
import { useClusterNodes } from "../api/cluster-queries";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { HistoryTabContent } from "@/features/history/components/HistoryTab";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { DateTime } from "@/components/DateTime";
import { useTranslation } from "react-i18next";

interface ClusterACMETabProps {
  clusterId: string;
}

export function ClusterACMETab({ clusterId }: ClusterACMETabProps) {
  // The panels are Radix tab panels, so only the view on show is mounted and
  // reads its data; the switch above them is what picks it.
  const [view, setView] = useState("certificates");
  const history = clusterHistories.certificates(clusterId);
  const canHistory = useCanViewHistory(
    history.permission,
    history.target.clusterId === null,
  );
  const shown = view === "history" && !canHistory ? "certificates" : view;

  return (
    <Tabs value={shown} onValueChange={setView}>
      <Segmented
        aria-label="Certificates view"
        size="md"
        value={shown}
        onValueChange={setView}
        options={[
          { value: "certificates", label: "Node certificates" },
          { value: "accounts", label: "Accounts" },
          { value: "plugins", label: "Plugins" },
          ...(canHistory ? [{ value: "history", label: "History" }] : []),
        ]}
      />
      <TabsContent
        value="certificates"
        aria-label="Node certificates"
        aria-labelledby={undefined}
      >
        <CertificatesTab clusterId={clusterId} />
      </TabsContent>
      <TabsContent
        value="accounts"
        aria-label="Accounts"
        aria-labelledby={undefined}
      >
        <AccountsTab clusterId={clusterId} />
      </TabsContent>
      <TabsContent
        value="plugins"
        aria-label="Plugins"
        aria-labelledby={undefined}
      >
        <PluginsTab clusterId={clusterId} />
      </TabsContent>
      <HistoryTabContent history={history} label="History" />
    </Tabs>
  );
}

/** A notice in place of a table, inside a flush panel's gutters. */
const FLUSH_NOTE = "px-[18px] pb-1 text-sm text-muted-foreground";

/** What the Node certificates view says when it has no node to read from. */
const NODES_UNREAD =
  "The list of this cluster's nodes could not be read, so there is no node to show certificates for.";

function countLabel(count: number, one: string, many: string): string {
  return `${String(count)} ${count === 1 ? one : many}`;
}

// --- Accounts Tab ---

function AccountsTab({ clusterId }: { clusterId: string }) {
  // Proxmox's list carries each account's name and nothing else, and its
  // account read is root@pam's (ACMEAccount.pm), so Name is the one column, as
  // in Proxmox's own view (panel/ACMEAccount.js).
  const accountsQuery = useACMEAccounts(clusterId);

  return (
    <Panel
      flush
      title="ACME accounts"
      aside={
        accountsQuery.data && accountsQuery.data.length > 0
          ? countLabel(accountsQuery.data.length, "account", "accounts")
          : undefined
      }
    >
      <>
        <p className="max-w-[75ch] px-[18px] pb-3 text-sm text-muted-foreground">
          Proxmox allows adding, editing and deleting ACME accounts only for
          root@pam, and Nexara connects with an API token. Manage them in the
          Proxmox web UI (Datacenter &gt; ACME).
        </p>
        {accountsQuery.isLoading ? (
          <div className="px-[18px] pb-1">
            <Skeleton className="h-20 w-full" />
          </div>
        ) : !accountsQuery.data || accountsQuery.data.length === 0 ? (
          <p className={FLUSH_NOTE}>No ACME accounts configured.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {accountsQuery.data.map((acc) => {
                const name = acc.name ?? "default";
                return (
                  <TableRow key={name}>
                    <TableCell className="font-medium">
                      {name}
                      <ClusterHistoryButton
                        history={clusterHistories.acmeAccount(clusterId, name)}
                        title={name}
                      />
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </>
    </Panel>
  );
}

// --- Plugins Tab ---

function PluginsTab({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("clusters");
  const { canManage } = useAuth();
  const pluginsQuery = useACMEPlugins(clusterId);
  const deletePlugin = useDeleteACMEPlugin(clusterId);
  const [createOpen, setCreateOpen] = useState(false);
  const [deleteConfirm, setDeleteConfirm] = useState<string | null>(null);
  const [editing, setEditing] = useState<string | null>(null);

  return (
    <Panel
      flush
      title="ACME plugins"
      aside={
        pluginsQuery.data && pluginsQuery.data.length > 0
          ? `${countLabel(pluginsQuery.data.length, "plugin", "plugins")}. A plugin answers the challenge that proves a domain is yours.`
          : undefined
      }
      actions={
        canManage("certificate") ? (
          <Dialog open={createOpen} onOpenChange={setCreateOpen}>
            <DialogTrigger asChild>
              <Button size="sm">
                <Plus className="h-4 w-4" />
                Add plugin
              </Button>
            </DialogTrigger>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Add ACME plugin</DialogTitle>
              </DialogHeader>
              <CreatePluginForm
                clusterId={clusterId}
                onSuccess={() => {
                  setCreateOpen(false);
                }}
              />
            </DialogContent>
          </Dialog>
        ) : undefined
      }
    >
      <>
        {pluginsQuery.isLoading ? (
          <div className="px-[18px] pb-1">
            <Skeleton className="h-20 w-full" />
          </div>
        ) : !pluginsQuery.data || pluginsQuery.data.length === 0 ? (
          <p className={FLUSH_NOTE}>No ACME plugins configured.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Plugin</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>API</TableHead>
                <TableHead>Validation delay</TableHead>
                <TableHead>Nodes</TableHead>
                {canManage("certificate") && (
                  <TableHead className="w-0">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {pluginsQuery.data.map((p) => (
                <TableRow key={p.plugin}>
                  <TableCell className="font-medium">
                    {p.plugin}
                    {p.disable === true && (
                      <Badge variant="outline" className="ml-2">
                        Disabled
                      </Badge>
                    )}
                    <ClusterHistoryButton
                      history={clusterHistories.acmePlugin(clusterId, p.plugin)}
                      title={p.plugin}
                    />
                  </TableCell>
                  <TableCell>{p.type}</TableCell>
                  <TableCell>{p.api ?? "—"}</TableCell>
                  {/* Proxmox's own default when none is stored (ACMEPluginEdit.js). */}
                  <TableCell className="whitespace-nowrap">
                    {p["validation-delay"] === undefined
                      ? "Default (30 s)"
                      : `${String(p["validation-delay"])} s`}
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {p.nodes || "—"}
                  </TableCell>
                  {canManage("certificate") && (
                    <TableCell className="py-1 text-right">
                      {p.type === "dns" && (
                        <Button
                          aria-label={`Edit plugin ${p.plugin}`}
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground"
                          onClick={() => {
                            setEditing(p.plugin);
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                      )}
                      <Button
                        aria-label={`Delete plugin ${p.plugin}`}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        onClick={() => {
                          setDeleteConfirm(p.plugin);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}

        <Dialog
          open={editing !== null}
          onOpenChange={(v) => {
            if (!v) setEditing(null);
          }}
        >
          <DialogContent>
            <DialogHeader>
              <DialogTitle>{t("editACMEPluginDialog.title")}</DialogTitle>
            </DialogHeader>
            {editing !== null && (
              <EditACMEPluginDialog
                key={editing}
                clusterId={clusterId}
                id={editing}
                onClose={() => {
                  setEditing(null);
                }}
              />
            )}
          </DialogContent>
        </Dialog>

        <Dialog
          open={deleteConfirm !== null}
          onOpenChange={(v) => {
            if (!v) setDeleteConfirm(null);
          }}
        >
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Delete plugin</DialogTitle>
              <DialogDescription>
                Are you sure you want to delete plugin &quot;{deleteConfirm}
                &quot;?
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  setDeleteConfirm(null);
                }}
              >
                Cancel
              </Button>
              <Button
                variant="destructive"
                onClick={() => {
                  if (deleteConfirm) {
                    deletePlugin.mutate(deleteConfirm, {
                      onSuccess: () => {
                        setDeleteConfirm(null);
                      },
                    });
                  }
                }}
                disabled={deletePlugin.isPending}
              >
                Delete
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </>
    </Panel>
  );
}

function CreatePluginForm({
  clusterId,
  onSuccess,
}: {
  clusterId: string;
  onSuccess: () => void;
}) {
  const { t } = useTranslation("clusters");
  const createPlugin = useCreateACMEPlugin(clusterId);
  const settle = useSaveOutcome();
  const schemaQuery = useACMEChallengeSchema(clusterId);

  const [id, setId] = useState("");
  const [type, setType] = useState("standalone");
  const [api, setApi] = useState("");
  const [dataFields, setDataFields] = useState<Record<string, string>>({});
  const [validationDelay, setValidationDelay] = useState("30");

  const dnsSchemas = (schemaQuery.data ?? [])
    .filter((s) => s.type === "dns")
    .sort((a, b) => a.name.localeCompare(b.name));
  const selectedSchema = dnsSchemas.find((s) => s.id === api);
  const fields = selectedSchema ? getSchemaDataFields(selectedSchema) : [];

  const handleApiChange = (newApi: string) => {
    setApi(newApi);
    setDataFields({});
  };

  const handleFieldChange = (key: string, value: string) => {
    setDataFields((prev) => ({ ...prev, [key]: value }));
  };

  const buildDataString = (): string => {
    return Object.entries(dataFields)
      .filter(([, v]) => v.length > 0)
      .map(([k, v]) => `${k}=${v}`)
      .join("\n");
  };

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (!id || !type) return;
    const dataStr = buildDataString();
    const delay = parseInt(validationDelay, 10);
    settle(
      createPlugin.mutateAsync({
        id,
        type,
        ...(api ? { api } : {}),
        ...(dataStr ? { data: dataStr } : {}),
        ...(type === "dns" && !isNaN(delay) && delay !== 30
          ? { "validation-delay": delay }
          : {}),
      }),
      {
        action: t("clusterACMETabActions.creatingACMEPluginId", { id }),
        onSuccess,
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  return (
    <form
      onSubmit={handleSubmit}
      className="space-y-4 max-h-[calc(85vh-6rem)] overflow-y-auto pr-1"
    >
      <div className="space-y-2">
        <Label htmlFor="acme-plugin-id">Plugin ID</Label>
        <Input
          id="acme-plugin-id"
          value={id}
          onChange={(e) => {
            setId(e.target.value);
          }}
          placeholder="myplugin"
          required
        />
      </div>
      <div className="space-y-2">
        <Label>Validation type</Label>
        <Select
          value={type}
          onValueChange={(v) => {
            setType(v);
            setApi("");
            setDataFields({});
          }}
        >
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="standalone">Standalone (HTTP)</SelectItem>
            <SelectItem value="dns">DNS</SelectItem>
          </SelectContent>
        </Select>
      </div>

      {type === "dns" && (
        <>
          <div className="space-y-2">
            <Label>DNS provider</Label>
            {schemaQuery.isLoading ? (
              <Skeleton className="h-9 w-full" />
            ) : (
              <Select value={api} onValueChange={handleApiChange}>
                <SelectTrigger>
                  <SelectValue placeholder="Select DNS provider..." />
                </SelectTrigger>
                <SelectContent className="max-h-[300px]">
                  {dnsSchemas.map((s) => (
                    <SelectItem key={s.id} value={s.id}>
                      {s.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </div>

          {api && fields.length > 0 && (
            <div className="panel space-y-3 rounded-[8px] px-3.5 py-3">
              <p className="text-sm font-medium">
                {selectedSchema?.schema?.name ?? selectedSchema?.name ?? api}
              </p>
              {selectedSchema?.schema?.description && (
                <p className="text-xs text-muted-foreground">
                  {selectedSchema.schema.description}
                </p>
              )}
              {fields.map((f) => (
                <div key={f.key} className="space-y-1">
                  <Label className="text-xs">{f.key}</Label>
                  <Input
                    value={dataFields[f.key] ?? ""}
                    onChange={(e) => {
                      handleFieldChange(f.key, e.target.value);
                    }}
                    placeholder={f.description}
                  />
                </div>
              ))}
            </div>
          )}

          {api && fields.length === 0 && !schemaQuery.isLoading && (
            <div className="space-y-2">
              <Label>API credentials (KEY=VALUE, one per line)</Label>
              <Textarea
                value={Object.entries(dataFields)
                  .map(([k, v]) => `${k}=${v}`)
                  .join("\n")}
                onChange={(e) => {
                  const parsed: Record<string, string> = {};
                  for (const line of e.target.value.split("\n")) {
                    const idx = line.indexOf("=");
                    if (idx > 0) {
                      parsed[line.substring(0, idx)] = line.substring(idx + 1);
                    }
                  }
                  setDataFields(parsed);
                }}
                placeholder={"KEY=value\nKEY2=value2"}
                rows={4}
              />
            </div>
          )}

          <div className="space-y-2">
            <Label htmlFor="acme-plugin-delay">
              Validation delay (seconds)
            </Label>
            <Input
              id="acme-plugin-delay"
              type="number"
              min={0}
              max={172800}
              value={validationDelay}
              onChange={(e) => {
                setValidationDelay(e.target.value);
              }}
            />
            <p className="text-xs text-muted-foreground">
              Time to wait for DNS propagation before validation (default 30)
            </p>
          </div>
        </>
      )}

      {createPlugin.isError && (
        <p className="text-sm text-destructive">{createPlugin.error.message}</p>
      )}
      {createPlugin.isSuccess && (
        <p className="text-sm text-muted-foreground">Plugin created.</p>
      )}

      <DialogFooter>
        <Button
          type="submit"
          disabled={!id || (type === "dns" && !api) || createPlugin.isPending}
        >
          {createPlugin.isPending ? "Creating..." : "Create"}
        </Button>
      </DialogFooter>
    </form>
  );
}

// --- Certificates Tab ---

/**
 * What a save that never got an answer reads as. describeError returns "" for
 * a TypeError, which is how a dropped connection rejects fetch, and the hook
 * has opted out of the global toast — so without a floor that failure renders
 * as nothing at all, in the dialog, on the card and in the toast alike.
 */
const CONNECTION_FAILED =
  "The save request failed — check your connection and try again.";

function CertificatesTab({ clusterId }: { clusterId: string }) {
  const { canManage } = useAuth();
  const nodesQuery = useClusterNodes(clusterId);
  const [selectedNode, setSelectedNode] = useState("");
  const orderCert = useOrderNodeCertificate(clusterId);
  const renewCert = useRenewNodeCertificate(clusterId);
  const deleteCustomCert = useDeleteNodeCertificate(clusterId);
  // The node and whether it serves a certificate of its own, read when Upload is
  // pressed: certNode follows the node list, which must not retarget the dialog.
  const [uploadTarget, setUploadTarget] = useState<{
    node: string;
    replaces: boolean;
  } | null>(null);
  const [pendingDeleteCert, setPendingDeleteCert] = useState<{
    node: string;
  } | null>(null);
  const { setFocusedTask, setPanelOpen } = useTaskLogStore();
  // Order Certificate and Renew only set this; the request goes from the
  // confirmation, for the node the button was pressed on.
  const [pendingCert, setPendingCert] = useState<{
    kind: "order" | "renew";
    node: string;
    /** An order that replaces the certificate installed, so sent with force. */
    replaces?: true;
    /** For an order, the account the node names when the cluster has none by that name. */
    missingAccount?: string;
  } | null>(null);

  const firstNode = nodesQuery.data?.[0]?.name ?? "";
  const certNode = selectedNode || firstNode;
  const certsQuery = useNodeCertificates(clusterId, certNode);
  const acmeConfigQuery = useNodeACMEConfig(clusterId, certNode);
  const setAcmeConfig = useSetNodeACMEConfig(clusterId);
  const pluginsQuery = useACMEPlugins(clusterId);
  const accountsQuery = useACMEAccounts(clusterId);

  const [domainDialogOpen, setDomainDialogOpen] = useState(false);
  const [editDomain, setEditDomain] = useState("");
  const [editPlugin, setEditPlugin] = useState("");
  const [editAlias, setEditAlias] = useState("");
  // null while adding: an add has no slot until saveDomain picks one.
  const [editIndex, setEditIndex] = useState<number | null>(null);
  // The digest an edit saves with, pinned when its dialog opened. Undefined
  // for an add, which reads the live config at save time instead.
  const [editDigest, setEditDigest] = useState<string | undefined>(undefined);
  const [domainError, setDomainError] = useState("");

  const acmeConfig = acmeConfigQuery.data;
  const domainKeys = ACME_DOMAIN_KEYS;
  // The slots taken, which an add picks a free one of.
  const configuredDomains = domainKeys
    .map((k, i) => ({ index: i, key: k, value: acmeConfig?.[k] ?? "" }))
    .filter((d) => d.value.length > 0);
  // Every domain the node orders for: the slots and `acme`'s own list, which
  // Proxmox reads as well (NodeConfig.pm get_acme_conf).
  const domains = nodeACMEDomains(acmeConfig, pluginsQuery.data);
  const account = nodeACMEAccount(acmeConfig);

  const hasDomains = domains.length > 0;
  const addingDomain = editIndex === null;

  // A domain's Remove and an account change wait on a confirmation, holding
  // the node and the read they are based on: the write carries that read's
  // digest, so a config that moved since answers 409 instead of being
  // overwritten. Each has its own instance of the hook, whose failure it
  // reports itself (the hook opts out of the app's toast).
  const [pendingRemove, setPendingRemove] = useState<{
    node: string;
    domain: NodeACMEDomain;
    config: NodeACMEConfig;
  } | null>(null);
  const removeWrite = useSetNodeACMEConfig(clusterId);
  const settleRemove = useSaveOutcome();
  const [accountDialog, setAccountDialog] = useState<{
    node: string;
    config: NodeACMEConfig;
  } | null>(null);
  const [chosenAccount, setChosenAccount] = useState("");
  const [accountError, setAccountError] = useState("");
  const accountSave = useSetNodeACMEConfig(clusterId);
  const settleAccount = useSaveOutcome(accountDialog?.node ?? null);

  // Bumped on every open, and whenever the node the tab shows changes — chosen
  // in the selector, or followed from the node list (see shownNode; a change
  // while a dialog is open is judged when it closes) — so an async callback can
  // tell that a DIFFERENT dialog has opened, or a different node is on show,
  // since it started. (Not that its own is still open — a close without a
  // reopen leaves this unchanged, which is harmless: both openers set the pin
  // themselves, so nothing stale can survive into one.)
  const domainDialogGen = useRef(0);

  // Whether this tab is still mounted. The hook opts out of the global error
  // toast because the tab reports a failure itself, but TanStack runs the
  // callbacks given to mutate() only while the component is mounted, so
  // saveDomain reads the outcome from the promise instead and toasts a failure
  // nobody is looking at. A layout effect, so that it clears in the commit that
  // removes the tab and not in the passive flush after it: a navigation runs in
  // a transition (React Router), React can run that flush a task after such a
  // commit, and a request settling in between would find the tab still live and
  // leave its failure in state no one can see. (Radix's unmount schedules a
  // sync update, which today makes React run the passive effects inside the
  // commit; nothing here should lean on that.)
  const live = useRef(false);
  useLayoutEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  // The generation of the dialog whose save is out, or null. isPending — and the
  // Save button that reads it — trails a click by a task, since TanStack tells
  // its observers on a timer, and two clicks inside that task send two requests
  // carrying the same digest: the second is refused as stale because of the
  // first, a conflict the operator caused, and the tab, attached to the second,
  // would show that refusal over the first's outcome. Scoped to the generation
  // rather than a bare flag: forgetSave leaves a newer dialog's Save open while
  // an older dialog's save is still out, and that Save has to be able to go.
  const sendingGen = useRef<number | null>(null);

  // The node the open dialog was opened for. certNode follows the node list
  // while the selector is unused (the first node is the default), and the list
  // can change under an open dialog — a node that sorts before the first joins
  // the cluster — so certNode at save time is not necessarily the node whose
  // values, slot and digest the dialog holds. saveDomain refuses to send them
  // anywhere else.
  //
  // Refuse, rather than stabilise certNode so that it cannot move: the tab
  // should keep following the list (a first node that leaves the cluster), and
  // it is the dialog that must not follow it. And refuse, rather than redirect
  // the save to the node the dialog was opened for: an add reads its slot and
  // digest from the node on show, so aiming it at another would pair them with
  // the wrong read. An edit could safely go to its own node, but one rule for
  // both is simpler, and the case is rare.
  const dialogNode = useRef("");

  // Where the tab lets go of a save that may still be in flight: a dialog
  // opening and the node changing both come through here. reset() detaches
  // setAcmeConfig from the request, so the tab stops showing it and TanStack
  // skips its per-call callbacks; the generation moves with it, so that
  // saveDomain's own handlers know the save is no longer the tab's to show and
  // report it themselves. (reset is bound to the mutation's observer, so it is
  // one function for the life of the tab, and so is forgetSave.)
  const { reset: resetSave } = setAcmeConfig;
  const forgetSave = useCallback(() => {
    domainDialogGen.current += 1;
    resetSave();
  }, [resetSave]);

  // The node the tab last showed with no dialog open. certNode follows the node
  // list while the selector is unused, so it can change without anyone choosing
  // — a node that sorts before the first joins the cluster — and a save still
  // out to the node left behind is then no longer what the card shows. It is
  // let go of the way a dialog opening lets go of it, whichever way the node
  // changed: the generation moves, so its answer is toasted, naming the node it
  // was sent to, and the new node's card is not given its error.
  //
  // An effect, not a step of the render: it resets a mutation and moves the
  // generation the settle handlers read. A layout effect, so that this happens
  // in the commit that shows the new node, before it is painted.
  //
  // Not while a dialog is open. It is the surface for what it sent, and its pin
  // (dialogNode) already refuses a send to another node; forgetting under it
  // would take its answer away, so that a failure only toasted and a success
  // did not close it. When it closes the card is the surface again, and what
  // the dialog left behind is judged then — which is why domainDialogOpen is a
  // dependency.
  const shownNode = useRef(certNode);
  useLayoutEffect(() => {
    if (domainDialogOpen || shownNode.current === certNode) return;
    shownNode.current = certNode;
    forgetSave();
  }, [certNode, domainDialogOpen, forgetSave]);

  const openDomainDialog = () => {
    forgetSave();
    dialogNode.current = certNode;
    setDomainError("");
    setDomainDialogOpen(true);
  };

  // Every close goes through here. Radix calls onOpenChange only for closes it
  // initiates — Escape, the overlay, the X — so a Cancel button that sets the
  // open prop directly would skip the clear and leave a dialog-scoped message
  // stranded on the card behind it.
  const closeDomainDialog = () => {
    setDomainDialogOpen(false);
    setDomainError("");
  };

  const openAddDomain = () => {
    setEditDomain("");
    setEditPlugin("");
    setEditAlias("");
    setEditIndex(null);
    setEditDigest(undefined);
    // Refetch, because an add is based on nothing the operator can already see
    // being out of date: saveDomain picks the slot from whatever this returns,
    // so slot and digest still come from one read. Queries here hold for five
    // minutes and do not refetch on window focus, so a tab left open all
    // afternoon is the normal case rather than the unlucky one.
    void acmeConfigQuery.refetch();
    openDomainDialog();
  };

  const openEditDomain = (index: number, value: string) => {
    const parsed = parseDomainEntry(value);
    setEditDomain(parsed.domain);
    setEditPlugin(parsed.plugin);
    setEditAlias(parsed.alias);
    setEditIndex(index);
    // Pin the digest to the same read these fields came from, and do not
    // refetch. Reading it live at save time instead would let ANY refetch
    // landing while this dialog is open swap the digest under values that
    // never move with it — and plenty do: a WebSocket reconnect invalidates
    // every active query (stores/websocket-store.ts), ordering or renewing a
    // certificate invalidates this cluster, and refetchOnReconnect is on. The
    // save would then carry a digest matching a version of this slot the
    // operator never saw, and the compare-and-swap would wave through exactly
    // the overwrite it exists to catch. Pinned, a slot that moved since this
    // read answers 409, which is the whole point.
    setEditDigest(acmeConfig?.digest);
    openDomainDialog();
  };

  const saveDomain = () => {
    if (!editDomain) return;
    // One save at a time for a dialog: see sendingGen.
    if (sendingGen.current === domainDialogGen.current) return;
    // Only to the node the dialog was opened for: see dialogNode.
    if (certNode !== dialogNode.current) {
      setDomainError(
        `This dialog was opened for ${dialogNode.current}, which is no longer the node shown. Close it and try again.`,
      );
      return;
    }
    // The rule both branches serve: the digest must come from the same read as
    // whatever the save is based on. An edit is based on the values the dialog
    // was opened with, so it keeps that read's digest and its slot. An add is
    // based on nothing but the operator's typing, so it takes the newest read
    // — and therefore has to pick its slot HERE rather than at open time,
    // because the refetch can reveal a slot someone else filled in between. A
    // save aimed at the slot number chosen back then would carry a digest that
    // now matches and land on top of their domain.
    const index = editIndex ?? domainKeys.findIndex((k) => !acmeConfig?.[k]);
    if (index < 0) {
      setDomainError(
        "All six ACME domain slots are in use. Remove one before adding another.",
      );
      return;
    }
    const key = domainKeys[index];
    if (!key) return;
    setDomainError("");
    const config: NodeACMEConfig = {
      [key]: buildDomainEntry(editDomain, editPlugin, editAlias),
    };
    // Deliberately no `acme` key. It carries the ACME account, this dialog
    // cannot change it, and sending the cached copy back wrote whatever the
    // last read happened to see over whatever Proxmox actually had — on every
    // domain save. PVE's set_options only assigns the keys present in the
    // request, so omitting it leaves the account untouched.

    // An add takes the live digest, read in the same breath as the slot above
    // so the two cannot disagree; an edit takes the one pinned to the values
    // it is showing.
    const digest = addingDomain ? acmeConfig?.digest : editDigest;
    if (digest) {
      // Turns the write into a compare-and-swap. The digest covers the WHOLE
      // node config, not just the ACME keys, so editing the node's Notes in
      // the Proxmox UI conflicts with a pending save here too — which is why
      // the 409 copy talks about the node's configuration rather than ACME.
      config.digest = digest;
    }
    // No else. An add cannot get here without a config read, so a read with no
    // digest means one of two things. The node has no config file yet, or an
    // empty one, so there is nothing to compare against: this is then an
    // unconditional write, as every save was before this, since the check
    // degrades rather than locking the operator out of their own node. Or the
    // caller may not write: the server gives the digest only to callers with
    // manage:certificate, and refuses that caller's save anyway.
    const gen = domainDialogGen.current;
    // What a late failure names. Taken here, from what is being sent: by the
    // time it lands the dialog may be on another row, or the tab on another node.
    const node = certNode;
    const domain = editDomain;
    // The session this save is sent in, checked first by whatever settles it,
    // ahead of `live` and the generation. Those say whether this tab and this
    // dialog are still the ones on screen; this says whether the session Save was
    // pressed in is still the current one, which the same person signing in again
    // ends too. A sign-out, an expiry or another user signing in leaves nobody to
    // tell: a toast raised after any of the three is shown to whoever is signed in
    // by then, with the node's name and the server's words in it. An ended
    // session's save does nothing at all — no toast, no state, no read of the node
    // (a request that would go out as the next user, or as nobody).
    const ended = sessionScope();
    sendingGen.current = gen;
    // mutateAsync, not mutate with per-call callbacks: those run only while this
    // tab is mounted AND still attached to this save (see `live` and forgetSave),
    // and a save that settles after either has ended has nowhere else to be
    // reported — the hook has opted out of the global toast.
    setAcmeConfig.mutateAsync({ node, config }).then(
      () => {
        // Released as the answer comes, before the button is: the observers are
        // told on a timer, which runs after this. Only if it is still this
        // dialog's — a newer dialog's save may have taken it since. Whatever the
        // session: the guard only holds Save shut.
        if (sendingGen.current === gen) sendingGen.current = null;
        if (ended()) return;
        // Not once the tab has moved on: closeDomainDialog would close whichever
        // dialog has been opened in this one's place. No `live` check, unlike
        // the failure below: closeDomainDialog only sets this tab's own state,
        // which is inert once the tab is gone.
        if (domainDialogGen.current === gen) closeDomainDialog();
      },
      (err: unknown) => {
        if (sendingGen.current === gen) sendingGen.current = null;
        // Before anything else: see `ended`, above.
        if (ended()) return;
        if (!live.current || domainDialogGen.current !== gen) {
          // The tab is not showing this save any more — it was left, or its
          // dialog replaced, or its node changed — so it is just a late
          // failure: say so, naming what it was, since it can land on another
          // page or over another row's open dialog. The server's own words:
          // with the dialog gone, "reload and try again" is just what to do.
          // And nothing is read or re-pinned on its behalf: the config query
          // is the current node's, and the pin is the open dialog's.
          toast.error(
            `Saving the ACME domain ${domain} on ${node} failed: ${describeError(err) || CONNECTION_FAILED}`,
          );
          return;
        }
        // Refetch so a deliberate retry carries the current digest, and
        // re-pin it: a conflict this dialog was shown is the one thing that
        // moves its pinned digest, or an edit could never be retried at all.
        // Still not an automatic retry — when the conflict is another
        // operator writing this same slot, retrying on their behalf performs
        // exactly the overwrite that was just prevented.
        if (!(err instanceof ApiClientError) || err.status !== 409) return;
        void acmeConfigQuery.refetch().then((res) => {
          // isSuccess, not res.data: a failed refetch RETAINS the last
          // successful data, so testing the data alone is a guard that can
          // never fail — it would move the pin onto a digest belonging to a
          // change the operator has not seen, which is the overwrite the pin
          // exists to prevent, reintroduced through the failure path.
          if (!res.isSuccess || !res.data.digest) return;
          // And only for the dialog that hit the conflict. Cancelling and
          // opening another row while this refetch is in flight would
          // otherwise land this digest on a pin that was just set to match
          // different values. Nor once the session has ended: whatever it read
          // is not for whoever is signed in now.
          if (ended() || domainDialogGen.current !== gen) return;
          setEditDigest(res.data.digest);
        });
      },
    );
  };

  // Change account rewrites `acme` from the read its dialog opened on, the
  // domains kept, and with that read's digest.
  const openAccountDialog = () => {
    if (acmeConfig === undefined) return;
    setChosenAccount(account);
    setAccountError("");
    setAccountDialog({ node: certNode, config: acmeConfig });
  };

  // A write refused as stale: the node's config moved since the read it was
  // based on. Read it again, so the rows show it and a retry carries its
  // digest; an open account dialog rewrites that read from now on, while the
  // tab still shows its node (the refetch reads the node on show).
  const rereadAfterConflict = (err: unknown, node: string) => {
    if (!(err instanceof ApiClientError) || err.status !== 409) return;
    const ended = sessionScope();
    void acmeConfigQuery.refetch().then((res) => {
      if (ended() || !res.isSuccess || shownNode.current !== node) return;
      setAccountDialog((open) =>
        open?.node === node ? { node, config: res.data } : open,
      );
    });
  };

  const saveAccount = () => {
    if (accountDialog === null || accountSave.isPending) return;
    const { node, config: read } = accountDialog;
    const write = accountWrite(read, chosenAccount);
    if (write === null) {
      setAccountError(
        `The ACME setting of ${node} could not be read, so it is not rewritten. Change the account in Proxmox.`,
      );
      return;
    }
    setAccountError("");
    const config: NodeACMEConfig = {
      ...write,
      ...(read.digest ? { digest: read.digest } : {}),
    };
    settleAccount(accountSave.mutateAsync({ node, config }), {
      action: `Changing the ACME account of ${node}`,
      onSuccess: () => {
        setAccountDialog(null);
      },
      onError: (err) => {
        setAccountError(describeError(err) || CONNECTION_FAILED);
        rereadAfterConflict(err, node);
      },
    });
  };

  // A domain's Remove, from the read its row showed, with that read's digest.
  const removeDomain = (p: {
    node: string;
    domain: NodeACMEDomain;
    config: NodeACMEConfig;
  }) => {
    const action = `Removing the ACME domain ${p.domain.domain} from ${p.node}`;
    const write = removeDomainWrite(p.config, p.domain);
    if (write === null) {
      toast.error(`${action} failed: its ACME setting could not be read.`);
      return;
    }
    const config: NodeACMEConfig = {
      ...write,
      ...(p.config.digest ? { digest: p.config.digest } : {}),
    };
    settleRemove(removeWrite.mutateAsync({ node: p.node, config }), {
      action,
      // A row action has nothing open to show its failure in.
      onError: (err) => {
        toast.error(
          `${action} failed: ${describeError(err) || CONNECTION_FAILED}`,
        );
        rereadAfterConflict(err, p.node);
      },
    });
  };

  // Rendered in the dialog while it is open and in the card once it closes —
  // the card sits behind the open dialog rather than being unmounted by it, so
  // an ungated second copy shows the same message twice.
  //
  // The fallback is load-bearing, not politeness: see CONNECTION_FAILED. A save
  // the tab has stopped showing (forgetSave) is not this one's to render, and
  // reports itself with a toast.
  const domainSaveError =
    domainError ||
    (setAcmeConfig.isError
      ? describeError(setAcmeConfig.error) || CONNECTION_FAILED
      : "");

  // The server's 409 copy says to reload and try again, but the dialog's own
  // fields do not reload — only the table behind it does. Pressing Save again
  // therefore overwrites rather than retries, and the operator should be told
  // that rather than left to discover it.
  const domainSaveConflicted =
    setAcmeConfig.error instanceof ApiClientError &&
    setAcmeConfig.error.status === 409;

  // Only an add waits on the live config: it takes both its free slot and its
  // digest from it, and unread, the slot scan answers 0 and the write goes out
  // with no digest — a blind overwrite of acmedomain0, in precisely the state
  // where the compare-and-swap is most needed. isFetching holds it shut while
  // a refetch is in flight too, so a retry cannot re-send the digest it just
  // lost on.
  //
  // An edit carries its own pinned slot, values and digest, so it needs none
  // of that. Note this asks whether the data is THERE, not whether the query
  // is `isSuccess`: a background refetch that fails flips the status to error
  // while keeping the data, so gating on status would shut Save on an edit
  // that has everything it needs, until some later refetch happened to
  // succeed.
  const domainSaveBlocked =
    addingDomain && (!acmeConfig || acmeConfigQuery.isFetching);

  const formatDate = (ts?: number) => (
    <DateTime value={ts === undefined ? null : ts * 1000} kind="date" />
  );

  const isExpiringSoon = (ts?: number) => {
    if (!ts) return false;
    const daysLeft = (ts * 1000 - Date.now()) / (1000 * 60 * 60 * 24);
    return daysLeft < 30;
  };

  const certs = certsQuery.data ?? [];
  const expiringCount = certs.filter((c) => isExpiringSoon(c.notafter)).length;
  // The certificate the node serves in place of its self-signed one, custom
  // or ordered before (PVE/CertHelpers.pm cert_path_prefix): Proxmox refuses
  // an order without force while it is there (PVE/API2/ACME.pm).
  const replacesInstalled = certs.some(
    (c) => c.filename === "pveproxy-ssl.pem",
  );
  // Whether an order replaces a certificate is known only once the node's
  // certificates are read, and one sent without force over it is refused.
  const certsUnread = certsQuery.isPending || certsQuery.isError;
  // Proxmox's own view orders only with an account the cluster has.
  const accountMissing =
    accountsQuery.data !== undefined &&
    !accountsQuery.data.some((a) => (a.name ?? "default") === account);
  const canManageCerts = canManage("certificate");
  // Upload and Delete choose what a member serves, and with it the fingerprint
  // failover trusts: the routes need manage:cluster as well.
  const canChangeCustomCert = canManageCerts && canManage("cluster");
  // The certificates and the domains are a node's, read through it. With no
  // node list (a role that may view certificates but not list nodes) there is
  // no node to ask, and "none found" would be a statement nobody checked.
  const nodesUnread = nodesQuery.data === undefined && nodesQuery.isError;

  return (
    <div className="space-y-4">
      {/* The node's certificates. The node chosen here is also the one whose
          ACME domains the panel below lists. */}
      <Panel
        title="Certificates"
        aside={
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
            {nodesQuery.data && nodesQuery.data.length > 0 && (
              <>
                on
                <Select value={certNode} onValueChange={setSelectedNode}>
                  <SelectTrigger className="h-8 w-[200px] max-w-full text-foreground">
                    <SelectValue placeholder="Select node..." />
                  </SelectTrigger>
                  <SelectContent>
                    {nodesQuery.data.map((n) => (
                      <SelectItem key={n.name} value={n.name}>
                        {n.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </>
            )}
            {certNode !== "" && (
              <ClusterHistoryButton
                history={clusterHistories.nodeCertificate(clusterId, certNode)}
                title={certNode}
              />
            )}
            {certs.length > 0 && (
              <span>
                {countLabel(certs.length, "certificate", "certificates")}
                {expiringCount > 0 && (
                  <span className="font-semibold text-amber-700 dark:text-amber-400">
                    {`, ${String(expiringCount)} expiring within 30 days`}
                  </span>
                )}
              </span>
            )}
          </span>
        }
        actions={
          canManageCerts && certNode ? (
            <>
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setPendingCert({
                    kind: "order",
                    node: certNode,
                    ...(replacesInstalled ? { replaces: true } : {}),
                    ...(accountMissing ? { missingAccount: account } : {}),
                  });
                }}
                disabled={orderCert.isPending || !hasDomains || certsUnread}
                title={
                  !hasDomains
                    ? "Configure ACME domains first"
                    : certsQuery.isError
                      ? "The node's certificates could not be read"
                      : certsQuery.isPending
                        ? "Reading the node's certificates…"
                        : "Order new certificate via ACME"
                }
              >
                <ShieldCheck className="h-4 w-4" />
                {orderCert.isPending ? "Ordering..." : "Order certificate"}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setPendingCert({ kind: "renew", node: certNode });
                }}
                disabled={renewCert.isPending}
                title="Renew existing certificate (force)"
              >
                <RefreshCw className="h-4 w-4" />
                {renewCert.isPending ? "Renewing..." : "Renew"}
              </Button>
              {canChangeCustomCert && (
                <>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setUploadTarget({
                        node: certNode,
                        replaces: replacesInstalled,
                      });
                    }}
                    title="Upload a custom certificate and key"
                  >
                    <Upload className="h-4 w-4" />
                    Upload
                  </Button>
                  {replacesInstalled && (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        setPendingDeleteCert({ node: certNode });
                      }}
                      disabled={deleteCustomCert.isPending}
                      title="Delete the certificate the node serves in place of its own"
                    >
                      <Trash2 className="h-4 w-4" />
                      Delete
                    </Button>
                  )}
                </>
              )}
            </>
          ) : undefined
        }
      >
        {nodesUnread ? (
          <p role="status" className="text-sm text-muted-foreground">
            {NODES_UNREAD}
          </p>
        ) : certsQuery.isLoading ? (
          <Skeleton className="h-20 w-full" />
        ) : certs.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            No certificates found on this node.
          </p>
        ) : (
          // One block per certificate, not a table: a subject, an issuer and
          // a list of names are too long for columns, and a node has few.
          <ul className="divide-y">
            {certs.map((cert) => (
              <li key={cert.filename} className="py-4 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="font-mono text-sm font-semibold">
                    {cert.filename}
                  </span>
                  {isExpiringSoon(cert.notafter) ? (
                    <Badge variant="warning">Expiring</Badge>
                  ) : (
                    <Badge variant="healthy">Valid</Badge>
                  )}
                  <ViewCertificateButton cert={cert} />
                </div>
                <DefGrid className="mt-2.5 grid-cols-[repeat(auto-fit,minmax(min(11rem,100%),1fr))] [&_dd]:[overflow-wrap:anywhere]">
                  <DetailField label="Subject">
                    {cert.subject ?? "—"}
                  </DetailField>
                  <DetailField label="Issuer">{cert.issuer ?? "—"}</DetailField>
                  <DetailField label="Names (SANs)">
                    {cert.san ?? "—"}
                  </DetailField>
                  <DetailField label="Valid from">
                    {formatDate(cert.notbefore)}
                  </DetailField>
                  <DetailField label="Valid until">
                    {formatDate(cert.notafter)}
                  </DetailField>
                  <DetailField label="Fingerprint" variant="mono">
                    {cert.fingerprint ?? "—"}
                  </DetailField>
                  <DetailField label="Public key">
                    {publicKeyText(cert)}
                  </DetailField>
                </DefGrid>
              </li>
            ))}
          </ul>
        )}
      </Panel>

      {/* ACME domain configuration */}
      <Panel
        flush
        title="ACME domains"
        aside={
          certNode === "" || acmeConfig === undefined
            ? undefined
            : `${countLabel(domains.length, "domain", "domains")} on ${certNode}, using account ${account}`
        }
        actions={
          canManageCerts && certNode.length > 0 ? (
            <>
              {(accountsQuery.data?.length ?? 0) > 0 && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={acmeConfig === undefined}
                  onClick={openAccountDialog}
                >
                  Change account
                </Button>
              )}
              {configuredDomains.length < 6 && (
                <Button size="sm" variant="outline" onClick={openAddDomain}>
                  <Plus className="h-4 w-4" />
                  Add domain
                </Button>
              )}
            </>
          ) : undefined
        }
      >
        {nodesUnread ? (
          <p className={FLUSH_NOTE}>
            ACME domains are set per node, so none can be listed either.
          </p>
        ) : acmeConfigQuery.isLoading ? (
          <div className="px-[18px] pb-1">
            <Skeleton className="h-16 w-full" />
          </div>
        ) : domains.length === 0 ? (
          // Adding a domain takes manage:certificate: only then is it suggested.
          <p className={FLUSH_NOTE}>
            No ACME domains configured.
            {canManageCerts && " Add a domain before ordering certificates."}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Domain</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>Plugin</TableHead>
                <TableHead>Alias</TableHead>
                {canManageCerts && (
                  <TableHead className="w-0">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {domains.map((d, i) => {
                const slot = d.configKey === "acme" ? null : d.configKey;
                return (
                  <TableRow key={`${d.configKey}:${String(i)}`}>
                    <TableCell className="font-medium">{d.domain}</TableCell>
                    <TableCell>{d.type}</TableCell>
                    <TableCell>{d.plugin || "standalone"}</TableCell>
                    <TableCell className="text-muted-foreground">
                      {d.alias || "—"}
                    </TableCell>
                    {canManageCerts && (
                      <TableCell className="whitespace-nowrap py-1 text-right">
                        {/* A domain of `acme`'s list is removed and added again
                            rather than edited. */}
                        {slot !== null && (
                          <Button
                            variant="ghost"
                            size="sm"
                            onClick={() => {
                              openEditDomain(
                                domainKeys.indexOf(slot),
                                acmeConfig?.[slot] ?? "",
                              );
                            }}
                          >
                            Edit
                          </Button>
                        )}
                        <Button
                          aria-label={`Remove ${d.domain}`}
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          disabled={acmeConfig === undefined}
                          onClick={() => {
                            if (acmeConfig === undefined) return;
                            setPendingRemove({
                              node: certNode,
                              domain: d,
                              config: acmeConfig,
                            });
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
        {!domainDialogOpen && domainSaveError && (
          <p className="px-[18px] pt-2 text-sm text-destructive">
            {domainSaveError}
          </p>
        )}
      </Panel>

      {/* Domain add/edit dialog */}
      <Dialog
        open={domainDialogOpen}
        onOpenChange={(open) => {
          if (open) openDomainDialog();
          else closeDomainDialog();
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {addingDomain ? "Add ACME domain" : "Edit domain"}
            </DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="acme-domain">Domain</Label>
              <Input
                id="acme-domain"
                value={editDomain}
                onChange={(e) => {
                  setEditDomain(e.target.value);
                }}
                placeholder="node1.example.com"
              />
            </div>
            <div className="space-y-2">
              <Label>Challenge plugin (optional for standalone HTTP)</Label>
              <Select
                value={editPlugin || "__standalone__"}
                onValueChange={(v) => {
                  setEditPlugin(v === "__standalone__" ? "" : v);
                }}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__standalone__">
                    Standalone (HTTP-01)
                  </SelectItem>
                  {(pluginsQuery.data ?? [])
                    .filter((p) => p.type === "dns")
                    .map((p) => (
                      <SelectItem key={p.plugin} value={p.plugin}>
                        {p.plugin}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-2">
              <Label htmlFor="acme-domain-alias">DNS alias (optional)</Label>
              <Input
                id="acme-domain-alias"
                value={editAlias}
                onChange={(e) => {
                  setEditAlias(e.target.value);
                }}
                placeholder="acme-verify.example.com"
              />
              <p className="text-xs text-muted-foreground">
                For CNAME-based DNS-01 challenge delegation
              </p>
            </div>
            <div className="space-y-2">
              <Label>ACME account</Label>
              <Select
                value={account}
                onValueChange={() => {
                  // Read-only: shown for context, changed with Change account.
                  // Domain saves leave the `acme` key alone — see saveDomain.
                }}
                disabled
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(accountsQuery.data ?? []).map((a) => (
                    <SelectItem
                      key={a.name ?? "default"}
                      value={a.name ?? "default"}
                    >
                      {a.name ?? "default"}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {domainSaveError && (
              <p className="text-sm text-destructive">{domainSaveError}</p>
            )}
            {domainSaveConflicted && (
              <p className="text-sm text-muted-foreground">
                Saving again will overwrite the node's current configuration
                with the values shown here.
              </p>
            )}
            {domainSaveBlocked && (
              <p className="text-sm text-muted-foreground">
                {acmeConfigQuery.isError
                  ? "This node's current configuration could not be read, so saving would risk overwriting a setting Nexara cannot see."
                  : "Reading this node's current configuration…"}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={closeDomainDialog}>
              Cancel
            </Button>
            <Button
              onClick={saveDomain}
              disabled={
                !editDomain || setAcmeConfig.isPending || domainSaveBlocked
              }
            >
              {setAcmeConfig.isPending ? "Saving..." : "Save"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDeleteDialog
        target={pendingRemove}
        onClose={() => {
          setPendingRemove(null);
        }}
        onConfirm={removeDomain}
        title={(p) => `Remove ${p.domain.domain} from ${p.node}?`}
        description={(p) =>
          `The next certificate ordered or renewed for ${p.node} leaves ${p.domain.domain} out. The certificate installed now keeps it.`
        }
        confirmLabel="Remove"
      />

      {/* The account the node orders and renews with (`acme: account=`). */}
      <Dialog
        open={accountDialog !== null}
        onOpenChange={(open) => {
          if (!open) setAccountDialog(null);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>ACME account of {accountDialog?.node}</DialogTitle>
            <DialogDescription>
              Proxmox orders and renews this node's certificate with the account
              chosen here.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="acme-account">Using account</Label>
            <Select value={chosenAccount} onValueChange={setChosenAccount}>
              <SelectTrigger id="acme-account">
                <SelectValue placeholder="Select an account..." />
              </SelectTrigger>
              <SelectContent>
                {(accountsQuery.data ?? []).map((a) => (
                  <SelectItem
                    key={a.name ?? "default"}
                    value={a.name ?? "default"}
                  >
                    {a.name ?? "default"}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {accountError && (
            <p className="text-sm text-destructive">{accountError}</p>
          )}
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setAccountDialog(null);
              }}
            >
              Cancel
            </Button>
            <Button
              onClick={saveAccount}
              disabled={
                accountSave.isPending ||
                chosenAccount === "" ||
                chosenAccount === nodeACMEAccount(accountDialog?.config)
              }
            >
              {accountSave.isPending ? "Saving..." : "Use account"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <CustomCertificateDialog
        clusterId={clusterId}
        target={uploadTarget}
        onClose={() => {
          setUploadTarget(null);
        }}
      />
      {/* pve-manager PVE/API2/Certificates.pm remove_custom_cert: unlinks
          pveproxy-ssl.pem and its key, and the GUI reloads pveproxy. */}
      <ConfirmDeleteDialog
        target={pendingDeleteCert}
        onClose={() => {
          setPendingDeleteCert(null);
        }}
        onConfirm={(p) => {
          deleteCustomCert.mutate(
            { node: p.node, restart: true },
            {
              onSuccess: (answer) => {
                warnPin(p.node, answer);
              },
            },
          );
        }}
        title={(p) => `Delete the custom certificate of ${p.node}?`}
        description={(p) =>
          `This removes the certificate and key ${p.node} serves in place of its own, custom or ordered, and reloads pveproxy, which serves its web UI and API, so ${p.node} serves its self-signed certificate again. ${PIN_SENTENCE}`
        }
        confirmLabel="Delete certificate"
      />

      {/*
        pve-manager PVE/API2/ACME.pm: new_certificate and renew_certificate
        both install the certificate and run `systemctl reload-or-restart
        pveproxy`; renew then revokes the old one. An order is refused without
        force while pveproxy-ssl.pem exists, which every order also leaves, so
        one that replaces it says so and sends force, as Proxmox's view does.
      */}
      <ConfirmDeleteDialog
        target={pendingCert}
        onClose={() => {
          setPendingCert(null);
        }}
        onConfirm={(p) => {
          const onSuccess = (data: { upid: string }) => {
            setFocusedTask({
              clusterId,
              upid: data.upid,
              description: `${p.kind === "order" ? "Order" : "Renew"} ACME certificate — ${p.node}`,
            });
            setPanelOpen(true);
          };
          if (p.kind === "order") {
            orderCert.mutate(
              { node: p.node, ...(p.replaces ? { force: true } : {}) },
              { onSuccess },
            );
          } else {
            renewCert.mutate({ node: p.node, force: true }, { onSuccess });
          }
        }}
        title={(p) =>
          p.kind === "order"
            ? `Order a certificate for ${p.node}?`
            : `Renew the certificate of ${p.node} now?`
        }
        description={(p) =>
          `${
            p.kind === "order"
              ? `${p.replaces ? `This replaces the certificate installed on ${p.node}. ` : ""}Proxmox asks the certificate authority of the ACME account for a certificate for the domains of ${p.node}, installs it as the certificate ${p.node} serves, and reloads pveproxy, which serves its web UI and API, to use it.`
              : `Proxmox asks the certificate authority for a new certificate for the domains of ${p.node}, even if the current one is not due for renewal yet, installs it, reloads pveproxy to use it, and then revokes the old one.`
          } If Nexara reaches this cluster through ${p.node} and has pinned its certificate, Nexara's live calls to the cluster fail until you verify the new certificate on the cluster's page.${
            p.missingAccount === undefined
              ? ""
              : ` This cluster has no ACME account ${p.missingAccount}, which ${p.node} orders with, so Proxmox would fail the order.`
          }`
        }
        confirmLabel={(p) =>
          p.kind === "order" ? "Order certificate" : "Renew"
        }
      />
    </div>
  );
}
