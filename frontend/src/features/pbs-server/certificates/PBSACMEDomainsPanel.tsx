import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { describeError } from "@/lib/api-error";
import { Plus, ShieldCheck, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Panel } from "@/components/page/Panel";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  accountWrite,
  buildDomainEntry,
  nodeACMEAccount,
  nodeACMEDomains,
  parseDomainEntry,
  type NodeACMEDomain,
} from "@/features/acme/lib/node-acme";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import {
  PBS_ACME_DOMAIN_KEYS,
  useOrderPBSCertificate,
  usePBSACMEAccounts,
  usePBSACMEPlugins,
  usePBSNodeACMEConfig,
  useSavePBSNodeACMEConfig,
  type PBSNodeACMEConfig,
} from "./api/pbs-acme-queries";
import { usePBSPinnedCertificate } from "./api/pbs-certificate-queries";
import { needsTrust } from "./lib/trust";
import { PBSTrustCertificateDialog } from "./PBSTrustCertificateDialog";

/** A domain slot an edit opened for; "" is a new one in the first free slot. */
interface DomainEdit {
  key: (typeof PBS_ACME_DOMAIN_KEYS)[number];
  value: string;
  /** node.cfg's save token as read when the dialog opened. */
  token: string;
}

/**
 * PBS's ACME domains panel (widget-toolkit panel/ACMEDomains.js): the account
 * the certificate is ordered with, the domains (up to five slots), and Order
 * Certificates Now. An order replaces the certificate, which changes the
 * fingerprint Nexara pins, so it ends in the Trust step.
 */
export function PBSACMEDomainsPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-certificates");
  const can = usePBSServerCan(pbsId);
  const canWrite =
    can.server("manage", "pbs") && can.server("manage", "certificate");
  const server = usePBSServers().data?.find((srv) => srv.id === pbsId);
  const config = usePBSNodeACMEConfig(pbsId);
  const plugins = usePBSACMEPlugins(pbsId);
  const accounts = usePBSACMEAccounts(pbsId);
  const pinned = usePBSPinnedCertificate(pbsId);
  const save = useSavePBSNodeACMEConfig(pbsId);
  const settle = useSaveOutcome();
  const order = useOrderPBSCertificate(pbsId);
  const [edit, setEdit] = useState<DomainEdit | null>(null);
  const [removing, setRemoving] = useState<NodeACMEDomain | null>(null);
  const [accountEdit, setAccountEdit] = useState<PBSNodeACMEConfig | null>(
    null,
  );
  const [ordering, setOrdering] = useState<true | null>(null);
  const [task, setTask] = useState<string | null>(null);
  const [trust, setTrust] = useState(false);

  const read = config.data;
  const domains = nodeACMEDomains(read, plugins.data, PBS_ACME_DOMAIN_KEYS);
  const account = nodeACMEAccount(read);
  const free = PBS_ACME_DOMAIN_KEYS.find((key) => !read?.[key]);

  // The task ended: the certificate may have changed, and with it the pin.
  const taskClosed = () => {
    setTask(null);
    void pinned.refetch().then((res) => {
      if (res.data !== undefined && needsTrust(res.data)) setTrust(true);
    });
  };

  return (
    <Panel
      title={t("domains.title")}
      aside={
        read === undefined
          ? undefined
          : t("domains.using", { account, count: domains.length })
      }
      actions={
        canWrite && read !== undefined ? (
          <>
            {(accounts.data?.length ?? 0) > 0 && (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setAccountEdit(read);
                }}
              >
                {t("domains.changeAccount")}
              </Button>
            )}
            {free !== undefined && (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setEdit({ key: free, value: "", token: read.save_token });
                }}
              >
                <Plus className="h-4 w-4" />
                {t("domains.add")}
              </Button>
            )}
            <Button
              size="sm"
              variant="outline"
              disabled={domains.length === 0 || order.isPending}
              onClick={() => {
                setOrdering(true);
              }}
            >
              <ShieldCheck className="h-4 w-4" />
              {t("domains.order")}
            </Button>
          </>
        ) : undefined
      }
    >
      {config.isLoading ? (
        <Skeleton className="h-16 w-full" />
      ) : config.isError ? (
        isPBSRefusal(config.error) ? (
          <PBSPrivilegeNotice error={config.error} />
        ) : (
          <p className="text-sm text-destructive">{config.error.message}</p>
        )
      ) : domains.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("domains.none")}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("domains.domain")}</TableHead>
              <TableHead>{t("domains.type")}</TableHead>
              <TableHead>{t("domains.plugin")}</TableHead>
              <TableHead>{t("domains.alias")}</TableHead>
              {canWrite && (
                <TableHead className="w-0">
                  <span className="sr-only">{t("common:actions")}</span>
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {domains.map((d) => (
              <TableRow key={d.configKey + d.domain}>
                <TableCell className="font-medium">{d.domain}</TableCell>
                <TableCell>{d.type}</TableCell>
                <TableCell>{d.plugin || t("domains.standalone")}</TableCell>
                <TableCell className="text-muted-foreground">
                  {d.alias || "—"}
                </TableCell>
                {canWrite && (
                  <TableCell className="whitespace-nowrap py-1 text-right">
                    {read !== undefined && d.configKey !== "acme" && (
                      <>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => {
                            const key = d.configKey as DomainEdit["key"];
                            setEdit({
                              key,
                              value: read[key] ?? "",
                              token: read.save_token,
                            });
                          }}
                        >
                          {t("common:edit")}
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          aria-label={t("domains.removeAria", {
                            name: d.domain,
                          })}
                          onClick={() => {
                            setRemoving(d);
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </>
                    )}
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      {edit !== null && (
        <DomainDialog
          pbsId={pbsId}
          edit={edit}
          plugins={(plugins.data ?? [])
            .filter((p) => p.type === "dns")
            .map((p) => p.plugin)}
          onClose={() => {
            setEdit(null);
          }}
        />
      )}
      {accountEdit !== null && (
        <AccountDialog
          pbsId={pbsId}
          config={accountEdit}
          accounts={(accounts.data ?? []).map((a) => a.name)}
          onClose={() => {
            setAccountEdit(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(d) => {
          settle(
            save.mutateAsync({
              delete: [d.configKey],
              ...(read !== undefined ? { save_token: read.save_token } : {}),
            }),
            {
              action: t("domains.removeAction", { name: d.domain }),
              onError: (error) => {
                toast.error(
                  `${t("domains.removeAction", { name: d.domain })} failed: ${describeError(error)}`,
                );
              },
            },
          );
        }}
        title={(d) => t("domains.removeTitle", { name: d.domain })}
        description={() => t("domains.removeDescription")}
        confirmLabel={t("common:remove")}
      />
      <ConfirmDeleteDialog
        target={ordering}
        onClose={() => {
          setOrdering(null);
        }}
        onConfirm={() => {
          order.mutate(true, {
            onSuccess: (result) => {
              setTask(result.upid);
            },
          });
        }}
        title={() => t("domains.orderTitle")}
        description={() => t("domains.orderDescription")}
        confirmLabel={t("domains.order")}
        destructive={false}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task}
        title={t("domains.orderTask")}
        canStop={can.server("manage", "backup")}
        onClose={taskClosed}
      />
      {trust && (
        <PBSTrustCertificateDialog
          pbsId={pbsId}
          serverName={server?.name ?? ""}
          open
          onOpenChange={(open) => {
            if (!open) setTrust(false);
          }}
        />
      )}
    </Panel>
  );
}

/** PBS's domain editor (window/ACMEDomains.js): the domain, how it is validated, an alias. */
function DomainDialog({
  pbsId,
  edit,
  plugins,
  onClose,
}: {
  pbsId: string;
  edit: DomainEdit;
  plugins: string[];
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-certificates");
  const save = useSavePBSNodeACMEConfig(pbsId);
  const settle = useSaveOutcome();
  const entry = parseDomainEntry(edit.value);
  const [domain, setDomain] = useState(entry.domain);
  const [plugin, setPlugin] = useState(entry.plugin || "standalone");
  const [alias, setAlias] = useState(entry.alias);

  const submit = () => {
    settle(
      save.mutateAsync({
        [edit.key]: buildDomainEntry(
          domain.trim(),
          plugin === "standalone" ? "" : plugin,
          alias.trim(),
        ),
        save_token: edit.token,
      }),
      {
        action: t("domains.saveAction", { name: domain }),
        onSuccess: onClose,
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {edit.value === "" ? t("domains.addTitle") : t("domains.editTitle")}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-1.5">
          <Label htmlFor="pbs-acme-domain">{t("domains.domain")}</Label>
          <Input
            id="pbs-acme-domain"
            value={domain}
            placeholder="pbs01.example.com"
            onChange={(e) => {
              setDomain(e.target.value);
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label>{t("domains.challenge")}</Label>
          <Select value={plugin} onValueChange={setPlugin}>
            <SelectTrigger aria-label={t("domains.challenge")}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="standalone">
                {t("domains.standaloneHttp")}
              </SelectItem>
              {plugins.map((id) => (
                <SelectItem key={id} value={id}>
                  {t("domains.dnsPlugin", { id })}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="pbs-acme-alias">{t("domains.alias")}</Label>
          <Input
            id="pbs-acme-alias"
            value={alias}
            onChange={(e) => {
              setAlias(e.target.value);
            }}
          />
        </div>
        {save.error !== null && (
          <p className="text-sm text-destructive">{save.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={submit}
            disabled={domain.trim() === "" || save.isPending}
          >
            {save.isPending ? t("domains.saving") : t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** PBS's "Using Account" editor: which account certificates are ordered with. */
function AccountDialog({
  pbsId,
  config,
  accounts,
  onClose,
}: {
  pbsId: string;
  config: PBSNodeACMEConfig;
  accounts: string[];
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-certificates");
  const save = useSavePBSNodeACMEConfig(pbsId);
  const settle = useSaveOutcome();
  const [chosen, setChosen] = useState(nodeACMEAccount(config));
  const write = accountWrite(config, chosen);

  const submit = () => {
    if (write === null) return;
    settle(save.mutateAsync({ ...write, save_token: config.save_token }), {
      action: t("domains.accountAction"),
      onSuccess: onClose,
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-sm">
        <DialogHeader>
          <DialogTitle>{t("domains.changeAccount")}</DialogTitle>
        </DialogHeader>
        <Select value={chosen} onValueChange={setChosen}>
          <SelectTrigger aria-label={t("domains.account")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {accounts.map((name) => (
              <SelectItem key={name} value={name}>
                {name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {save.error !== null && (
          <p className="text-sm text-destructive">{save.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={submit} disabled={write === null || save.isPending}>
            {t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
