import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { usePBSRemotes } from "@/features/backup/api/pbs-sync-queries";
import type { PBSRemote } from "@/features/backup/types/pbs-sync";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import { joinHostPort } from "../metrics/host-port";
import { PBSRemoteDialog } from "./PBSRemoteDialog";
import { DEFAULT_REMOTE_PORT } from "./remote-form";
import { useDeletePBSRemote } from "./pbs-remote-queries";

/** A column folded away below md. */
const FOLD = "hidden md:table-cell";

/** `host[:port]` as PBS's list shows it: the port only when it is not 8007. */
function hostLabel(r: PBSRemote): string {
  return r.port === undefined || r.port === DEFAULT_REMOTE_PORT
    ? r.host
    : joinHostPort(r.host, String(r.port));
}

/**
 * PBS's Remotes tab (www/config/RemoteView.js): the remotes in remote.cfg with
 * Add, Edit and Remove. The password is never read.
 */
export function PBSRemotesTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-remotes");
  const can = usePBSServerCan(pbsId);
  const remotes = usePBSRemotes(pbsId);
  const remove = useDeletePBSRemote(pbsId);
  // "new" is an add; a remote opens an edit, which reads it again for its save token.
  const [editing, setEditing] = useState<PBSRemote | "new" | null>(null);
  const [removing, setRemoving] = useState<PBSRemote | null>(null);
  const canChange = can.server("manage", "pbs");
  const canRemove = can.server("delete", "pbs");
  const rows = remotes.data ?? [];

  if (remotes.isError && isPBSRefusal(remotes.error)) {
    return <PBSPrivilegeNotice error={remotes.error} />;
  }
  return (
    <Panel
      flush
      title={t("tabs.remotes")}
      actions={
        canChange ? (
          <Button
            size="sm"
            variant="outline"
            className="gap-1.5"
            onClick={() => {
              setEditing("new");
            }}
          >
            <Plus className="h-4 w-4" />
            {t("add")}
          </Button>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={remotes}
            subject={t("readFailed")}
            empty={t("empty")}
          />
        </div>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>{t("name")}</TableHead>
              <TableHead>{t("host")}</TableHead>
              <TableHead className={FOLD}>{t("authId")}</TableHead>
              <TableHead className={FOLD}>{t("fingerprint")}</TableHead>
              <TableHead className={FOLD}>{t("comment")}</TableHead>
              {(canChange || canRemove) && <TableHead className="w-0" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.name}>
                <TableCell className="font-medium">{row.name}</TableCell>
                <TableCell className="font-mono text-[13px]">
                  {hostLabel(row)}
                </TableCell>
                <TableCell className={FOLD}>{row["auth-id"]}</TableCell>
                <TableCell
                  className={`${FOLD} max-w-[18rem] truncate font-mono text-[12.5px] text-muted-foreground`}
                  title={row.fingerprint}
                >
                  {row.fingerprint ?? "—"}
                </TableCell>
                <TableCell className={`${FOLD} max-w-[18rem] truncate`}>
                  {row.comment ?? "—"}
                </TableCell>
                {(canChange || canRemove) && (
                  <TableCell className="py-1 text-right">
                    {canChange && (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          setEditing(row);
                        }}
                      >
                        {t("common:edit")}
                      </Button>
                    )}
                    {canRemove && (
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        aria-label={t("removeAria", { name: row.name })}
                        onClick={() => {
                          setRemoving(row);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    )}
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {editing !== null && (
        <PBSRemoteDialog
          pbsId={pbsId}
          name={editing === "new" ? null : editing.name}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(remote) => {
          remove.mutate(remote);
        }}
        title={(remote) => t("removeTitle", { name: remote.name })}
        description={() => t("removeDescription")}
        confirmLabel={t("common:remove")}
      />
    </Panel>
  );
}
