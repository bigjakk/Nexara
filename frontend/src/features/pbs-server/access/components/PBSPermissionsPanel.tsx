import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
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
import { SelfCredentialConfirm } from "@/features/access/components/SelfCredentialConfirm";
import { isOverridable } from "@/features/access/components/selfCredentialRefusal";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { PBSPrivilegeNotice } from "../../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../../hooks/usePBSServerCan";
import {
  usePBSACL,
  useUpdatePBSACL,
  type PBSACLEntry,
} from "../api/pbs-access-queries";
import { affectsPath } from "../lib/acl-paths";
import { PBSACLDialog } from "./PBSACLDialog";

/**
 * PBS's Permissions view (www/config/ACLView.js): every ACL entry the token may
 * audit, or, with aclPath, those that can affect that path (a datastore's own
 * Permissions tab).
 */
export function PBSPermissionsPanel({
  pbsId,
  aclPath,
}: {
  pbsId: string;
  aclPath?: string | undefined;
}) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const query = usePBSACL(pbsId);
  const update = useUpdatePBSACL(pbsId);
  const settle = useSaveOutcome(null);
  const [adding, setAdding] = useState<"user" | "token" | null>(null);
  const [removing, setRemoving] = useState<PBSACLEntry | null>(null);
  const [override, setOverride] = useState<PBSACLEntry | null>(null);
  const [message, setMessage] = useState("");

  const writable = can.server("manage", "pbs") && can.server("manage", "access");
  const removable =
    writable && can.server("delete", "pbs");
  const entries = (query.data ?? []).filter(
    (e) => aclPath === undefined || affectsPath(e.path, aclPath),
  );

  const remove = (entry: PBSACLEntry, force: boolean) => {
    settle(
      update.mutateAsync({
        path: entry.path,
        role: entry.roleid,
        authId: entry.ugid,
        remove: true,
        force,
      }),
      {
        action: t("permissions.removing", {
          role: entry.roleid,
          authId: entry.ugid,
        }),
        onSuccess: () => {
          setOverride(null);
        },
        onError: (err) => {
          if (isOverridable(err)) {
            setMessage(err.message);
            setOverride(entry);
            return;
          }
          setOverride(null);
          toast.error(describeError(err) || t("permissions.saveFailed"));
        },
      },
    );
  };

  return (
    <div className="space-y-4">
      <Panel
        title={t("permissions.tabTitle")}
        flush
        actions={
          <>
            <Button
              size="sm"
              variant="outline"
              disabled={!writable}
              onClick={() => {
                setAdding("user");
              }}
            >
              <Plus className="mr-1.5 h-4 w-4" />
              {t("permissions.addUser")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={!writable}
              onClick={() => {
                setAdding("token");
              }}
            >
              <Plus className="mr-1.5 h-4 w-4" />
              {t("permissions.addToken")}
            </Button>
          </>
        }
      >
        {entries.length === 0 ? (
          <div className="space-y-3 px-4 pb-4">
            {query.isError && <PBSPrivilegeNotice error={query.error} />}
            <QueryStateNotice
              query={query}
              subject={t("permissions.tabTitle").toLowerCase()}
              empty={t("permissions.emptyAcl")}
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("permissions.path")}</TableHead>
                <TableHead>{t("permissions.user")}</TableHead>
                <TableHead>{t("permissions.role")}</TableHead>
                <TableHead>{t("permissions.propagate")}</TableHead>
                <TableHead className="w-0" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((e) => (
                <TableRow key={`${e.path}|${e.ugid}|${e.roleid}`}>
                  <TableCell className="font-mono text-[12.5px]">
                    {e.path}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {e.ugid}
                  </TableCell>
                  <TableCell>{e.roleid}</TableCell>
                  <TableCell>
                    {e.propagate ? t("common:yes") : t("common:no")}
                  </TableCell>
                  <TableCell>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label={`${t("permissions.remove")} ${e.roleid} ${e.ugid} ${e.path}`}
                      disabled={!removable}
                      onClick={() => {
                        setRemoving(e);
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>
      {adding !== null && (
        <PBSACLDialog
          pbsId={pbsId}
          kind={adding}
          path={aclPath}
          onClose={() => {
            setAdding(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        title={() => t("permissions.removeTitle")}
        description={(e) =>
          t("permissions.removeBody", {
            role: e.roleid,
            authId: e.ugid,
            path: e.path,
          })
        }
        confirmLabel={t("permissions.remove")}
        onConfirm={(e) => {
          remove(e, false);
        }}
      />
      {override !== null && (
        <SelfCredentialConfirm
          title={t("permissions.ownTitle")}
          message={message}
          warning={t("common.ownCredentialWarning")}
          confirmValue={override.ugid}
          actionLabel={t("permissions.remove")}
          pending={update.isPending}
          onCancel={() => {
            setOverride(null);
          }}
          onConfirm={() => {
            remove(override, true);
          }}
        />
      )}
    </div>
  );
}
