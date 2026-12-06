import { useState } from "react";
import { Pencil, Trash2 } from "lucide-react";
import { Trans, useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { Panel } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useAccessCapabilities, useAccessDomains } from "../api/access-queries";
import { useDeleteAccessRealm } from "../api/realm-queries";
import { RealmDetailsDialog } from "./RealmDetailsDialog";
import { RealmSyncDialog } from "./realms/RealmSyncDialog";
import { SimpleRealmDialog } from "./realms/SimpleRealmDialog";
import { SelfCredentialConfirm } from "./SelfCredentialConfirm";
import { isOverridable } from "./selfCredentialRefusal";

/** What the editor opened is: a realm of a kind, or a new realm of one. */
type Editor = { kind: "simple"; realm: string };

/** The realms Proxmox's own window offers no Remove for: its built-in ones. */
const BUILT_IN = new Set(["pam", "pve"]);

/**
 * Authentication realms (Proxmox's Datacenter > Permissions > Realms): Add, Edit
 * and Remove, and Sync on LDAP and AD realms. Changing a realm needs the
 * Realm.Allocate privilege, which only the Administrator role carries: without
 * it the list is read-only (Details).
 */
export function AccessRealmsSection({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("access");
  const domainsQuery = useAccessDomains(clusterId);
  const count = domainsQuery.data?.length ?? 0;
  const { canManage } = useAuth();
  const { canModifyRealms } = useAccessCapabilities(clusterId);
  const writable = canManage("access") && canModifyRealms;
  const del = useDeleteAccessRealm(clusterId);
  const settle = useSaveOutcome();
  const [shown, setShown] = useState<string | null>(null);
  const [syncing, setSyncing] = useState<string | null>(null);
  const [editor, setEditor] = useState<Editor | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);
  const [conflict, setConflict] = useState<{
    realm: string;
    message: string;
  } | null>(null);

  const remove = (realm: string, force: boolean) => {
    settle(del.mutateAsync({ realm, force }), {
      action: t("realms.form.removing", { realm }),
      onSuccess: () => {
        setConflict(null);
      },
      onError: (err) => {
        if (!force && isOverridable(err)) {
          setConflict({ realm, message: err.message });
          return;
        }
        setConflict(null);
        toast.error(describeError(err) || t("realms.form.removeFailed"));
      },
    });
  };

  return (
    <Panel
      flush
      title={t("realms.title")}
      aside={count === 0 ? undefined : t("realms.aside", { count })}
    >
      <p className="max-w-[75ch] px-[18px] pb-3 text-sm text-muted-foreground">
        <Trans
          t={t}
          i18nKey={writable ? "realms.introWrite" : "realms.intro"}
          components={{
            code: <code className="font-mono text-[12.5px]" />,
            em: <em />,
          }}
        />
      </p>

      {domainsQuery.isLoading ? (
        <div className="px-[18px] pb-1">
          <Skeleton className="h-20 w-full" />
        </div>
      ) : !domainsQuery.data || domainsQuery.data.length === 0 ? (
        <p className="px-[18px] pb-1 text-sm text-muted-foreground">
          {t("realms.none")}
        </p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("realms.realm")}</TableHead>
              <TableHead>{t("realms.type")}</TableHead>
              <TableHead>{t("realms.twoFactor")}</TableHead>
              <TableHead>{t("realms.comment")}</TableHead>
              <TableHead className="w-0">
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {domainsQuery.data.map((domain) => (
              <TableRow key={domain.realm}>
                <TableCell className="font-medium">
                  <span className="flex items-center gap-2">
                    {domain.realm}
                    {domain.default && (
                      <span className="text-[12.5px] font-normal text-muted-foreground">
                        {t("realms.default")}
                      </span>
                    )}
                  </span>
                </TableCell>
                <TableCell className="font-mono text-[12.5px]">
                  {domain.type || "—"}
                </TableCell>
                <TableCell className="text-muted-foreground">
                  {domain.tfa || "—"}
                </TableCell>
                <TableCell className="text-muted-foreground">
                  {domain.comment || "—"}
                </TableCell>
                <TableCell className="py-1 text-right whitespace-nowrap">
                  {canManage("access") &&
                    (domain.type === "ldap" || domain.type === "ad") && (
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-label={t("realms.sync.open", {
                          realm: domain.realm,
                        })}
                        onClick={() => {
                          setSyncing(domain.realm);
                        }}
                      >
                        {t("realms.sync.action")}
                      </Button>
                    )}
                  {writable &&
                    (domain.type === "pam" || domain.type === "pve") && (
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("realms.form.edit", {
                          realm: domain.realm,
                        })}
                        onClick={() => {
                          setEditor({ kind: "simple", realm: domain.realm });
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                    )}
                  {writable && !BUILT_IN.has(domain.realm) && (
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label={t("realms.form.remove", {
                        realm: domain.realm,
                      })}
                      onClick={() => {
                        setRemoving(domain.realm);
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  )}
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-label={t("realms.details.open", {
                      realm: domain.realm,
                    })}
                    onClick={() => {
                      setShown(domain.realm);
                    }}
                  >
                    {t("common:details")}
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {syncing !== null && (
        <RealmSyncDialog
          clusterId={clusterId}
          realm={syncing}
          onClose={() => {
            setSyncing(null);
          }}
        />
      )}
      {editor?.kind === "simple" && (
        <SimpleRealmDialog
          clusterId={clusterId}
          realm={editor.realm}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      <TypeToConfirmDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        title={(realm) => t("realms.form.removeTitle", { realm })}
        description={() => t("realms.form.removeBody")}
        name={(realm) => realm}
        confirmLabel={t("realms.form.removeAction")}
        onConfirm={(realm) => {
          remove(realm, false);
        }}
      />
      {conflict !== null && (
        <SelfCredentialConfirm
          key={conflict.realm}
          title={t("realms.form.removeConflictTitle")}
          message={conflict.message}
          confirmValue={conflict.realm}
          actionLabel={t("realms.form.removeAction")}
          pending={del.isPending}
          onCancel={() => {
            setConflict(null);
          }}
          onConfirm={() => {
            remove(conflict.realm, true);
          }}
        />
      )}
      {shown !== null && (
        <RealmDetailsDialog
          clusterId={clusterId}
          realm={shown}
          onClose={() => {
            setShown(null);
          }}
        />
      )}
    </Panel>
  );
}
