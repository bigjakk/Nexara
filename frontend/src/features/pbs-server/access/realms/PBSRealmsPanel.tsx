import { useState } from "react";
import {
  Check,
  ChevronDown,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Panel } from "@/components/page/Panel";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { PBSPrivilegeNotice } from "../../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../../hooks/usePBSServerCan";
import { usePBSRealms, type PBSRealm } from "../api/pbs-access-queries";
import { useDeletePBSRealm, type PBSRealmKind } from "./api/pbs-realm-queries";
import { PBSLDAPRealmDialog } from "./PBSLDAPRealmDialog";
import { PBSOpenIDRealmDialog } from "./PBSOpenIDRealmDialog";
import { PBSRealmSyncDialog } from "./PBSRealmSyncDialog";
import { PBSSimpleRealmDialog } from "./PBSSimpleRealmDialog";

/** What the editor opened is: a realm of a kind, or a new realm of one. */
type Editor =
  | { kind: "pam" | "pbs" }
  | { kind: "openid"; realm: string | null }
  | { kind: "ldap" | "ad"; realm: string | null }
  | { kind: "sync"; directory: "ldap" | "ad"; realm: string };

function isKnownKind(type: string): type is PBSRealmKind {
  return ["pam", "pbs", "openid", "ldap", "ad"].includes(type);
}

/** PBS's Realms (widget-toolkit panel/AuthView.js): Realm, Type, Default and Comment; Add, Edit and Remove. */
export function PBSRealmsPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const query = usePBSRealms(pbsId);
  const del = useDeletePBSRealm(pbsId);
  const settle = useSaveOutcome(null);
  const version = usePBSVersion(pbsId);
  const [editor, setEditor] = useState<Editor | null>(null);
  const [removing, setRemoving] = useState<PBSRealm | null>(null);

  const writable =
    can.server("manage", "pbs") && can.server("manage", "access");
  const removable =
    can.server("delete", "pbs") && can.server("manage", "access");
  const simpleEditable = pbsOffers(version, PBS_FEATURES.SIMPLE_REALM_CONFIG);
  const offersAd = pbsOffers(version, PBS_FEATURES.AD_REALM);
  const realms = query.data ?? [];

  const editable = (realm: PBSRealm) =>
    realm.type === "openid" ||
    realm.type === "ldap" ||
    realm.type === "ad" ||
    ((realm.type === "pam" || realm.type === "pbs") && simpleEditable);

  const open = (realm: PBSRealm) => {
    if (realm.type === "pam" || realm.type === "pbs") {
      setEditor({ kind: realm.type });
    } else if (realm.type === "openid") {
      setEditor({ kind: "openid", realm: realm.realm });
    } else if (realm.type === "ldap" || realm.type === "ad") {
      setEditor({ kind: realm.type, realm: realm.realm });
    }
  };

  return (
    <div className="space-y-4">
      <Panel
        title={t("realms.title")}
        flush
        actions={
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button size="sm" disabled={!writable}>
                <Plus className="mr-1.5 h-4 w-4" />
                {t("realms.addMenu")}
                <ChevronDown className="ml-1 h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                onSelect={() => {
                  setEditor({ kind: "openid", realm: null });
                }}
              >
                {t("realms.types.openid")}
              </DropdownMenuItem>
              <DropdownMenuItem
                onSelect={() => {
                  setEditor({ kind: "ldap", realm: null });
                }}
              >
                {t("realms.types.ldap")}
              </DropdownMenuItem>
              {offersAd && (
                <DropdownMenuItem
                  onSelect={() => {
                    setEditor({ kind: "ad", realm: null });
                  }}
                >
                  {t("realms.types.ad")}
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        }
      >
        {query.isError ? (
          <div className="space-y-3 px-4 pb-4">
            <PBSPrivilegeNotice error={query.error} />
            <QueryStateNotice
              query={query}
              subject={t("realms.title").toLowerCase()}
              empty={t("realms.empty")}
            />
          </div>
        ) : realms.length === 0 ? (
          <div className="px-4 pb-4">
            <QueryStateNotice
              query={query}
              subject={t("realms.title").toLowerCase()}
              empty={t("realms.empty")}
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("realms.realm")}</TableHead>
                <TableHead>{t("realms.type")}</TableHead>
                <TableHead>{t("realms.defaultColumn")}</TableHead>
                <TableHead>{t("common.comment")}</TableHead>
                <TableHead className="w-0" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {realms.map((realm) => (
                <TableRow key={realm.realm}>
                  <TableCell className="font-mono text-[12.5px]">
                    {realm.realm}
                  </TableCell>
                  <TableCell>
                    {isKnownKind(realm.type)
                      ? t(`realms.types.${realm.type}`)
                      : realm.type}
                  </TableCell>
                  <TableCell>
                    {realm.default === true && (
                      <Check
                        className="h-4 w-4"
                        aria-label={t("realms.default")}
                      />
                    )}
                  </TableCell>
                  <TableCell className="max-w-[20rem] truncate">
                    {realm.comment}
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-1">
                      {editable(realm) && (
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("realms.edit")} ${realm.realm}`}
                          disabled={!writable}
                          onClick={() => {
                            open(realm);
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                      )}
                      {(realm.type === "ldap" || realm.type === "ad") && (
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("realms.sync")} ${realm.realm}`}
                          disabled={!writable}
                          onClick={() => {
                            setEditor({
                              kind: "sync",
                              directory: realm.type as "ldap" | "ad",
                              realm: realm.realm,
                            });
                          }}
                        >
                          <RefreshCw className="h-4 w-4" />
                        </Button>
                      )}
                      {realm.type !== "pam" && realm.type !== "pbs" && (
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("realms.remove")} ${realm.realm}`}
                          disabled={!removable}
                          onClick={() => {
                            setRemoving(realm);
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {editor?.kind === "openid" && (
        <PBSOpenIDRealmDialog
          pbsId={pbsId}
          realm={editor.realm}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      {(editor?.kind === "pam" || editor?.kind === "pbs") && (
        <PBSSimpleRealmDialog
          pbsId={pbsId}
          kind={editor.kind}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      {(editor?.kind === "ldap" || editor?.kind === "ad") && (
        <PBSLDAPRealmDialog
          pbsId={pbsId}
          kind={editor.kind}
          realm={editor.realm}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      {editor?.kind === "sync" && (
        <PBSRealmSyncDialog
          pbsId={pbsId}
          kind={editor.directory}
          realm={editor.realm}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        title={(r) => t("realms.removeTitle", { realm: r.realm })}
        description={() => t("realms.removeBody")}
        confirmLabel={t("realms.remove")}
        onConfirm={(r) => {
          if (!isKnownKind(r.type)) return;
          settle(del.mutateAsync({ kind: r.type, realm: r.realm }), {
            action: t("realms.removing", { realm: r.realm }),
            onError: (err) => {
              toast.error(describeError(err) || t("realms.saveFailed"));
            },
          });
        }}
      />
    </div>
  );
}
