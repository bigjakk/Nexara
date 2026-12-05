import { useState } from "react";
import { Archive, ArchiveRestore, Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import { PBSEncryptionKeyDialog } from "./PBSEncryptionKeyDialog";
import {
  ShowEncryptionKeyDialog,
  type ShownKey,
} from "./ShowEncryptionKeyDialog";
import {
  useDeletePBSEncryptionKey,
  usePBSEncryptionKeys,
  useSetPBSKeyArchived,
  type PBSSyncKey,
} from "./pbs-key-queries";

/** A column folded away below md. */
const FOLD = "hidden md:table-cell";

/**
 * PBS's Encryption Keys tab (www/config/EncryptionKeysView.js), sync keys only:
 * Add, Toggle Archived and Remove (an archived key only). A key is returned
 * once, by the Add, and lives in this component's state until it is closed.
 */
export function PBSEncryptionKeysTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-encryption-keys");
  const can = usePBSServerCan(pbsId);
  const keys = usePBSEncryptionKeys(pbsId);
  const archive = useSetPBSKeyArchived(pbsId);
  const remove = useDeletePBSEncryptionKey(pbsId);
  const [adding, setAdding] = useState(false);
  const [shown, setShown] = useState<ShownKey | null>(null);
  const [toggling, setToggling] = useState<PBSSyncKey | null>(null);
  const [removing, setRemoving] = useState<PBSSyncKey | null>(null);
  const canChange = can.server("manage", "pbs");
  // Backups encrypted with a removed key become unreadable (the server asks too).
  const canRemove =
    can.server("delete", "pbs") && can.server("delete", "backup");
  const rows = keys.data ?? [];

  if (keys.isError && isPBSRefusal(keys.error)) {
    return <PBSPrivilegeNotice error={keys.error} />;
  }
  return (
    <Panel
      flush
      title={t("tabs.encryptionKeys")}
      actions={
        canChange ? (
          <Button
            size="sm"
            variant="outline"
            className="gap-1.5"
            onClick={() => {
              setAdding(true);
            }}
          >
            <Plus className="h-4 w-4" />
            {t("common:add")}
          </Button>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={keys}
            subject={t("readFailed")}
            empty={t("empty")}
          />
        </div>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>{t("keyId")}</TableHead>
              <TableHead className={FOLD}>{t("hint")}</TableHead>
              <TableHead className={FOLD}>{t("fingerprint")}</TableHead>
              <TableHead className={FOLD}>{t("created")}</TableHead>
              <TableHead>{t("archived")}</TableHead>
              {(canChange || canRemove) && <TableHead className="w-0" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => {
              const isArchived = row["archived-at"] !== undefined;
              return (
                <TableRow key={row.id}>
                  <TableCell className="font-medium">{row.id}</TableCell>
                  <TableCell className={`${FOLD} max-w-[14rem] truncate`}>
                    {row.hint ?? "—"}
                  </TableCell>
                  <TableCell
                    className={`${FOLD} max-w-[22rem] truncate font-mono text-[12.5px] text-muted-foreground`}
                    title={row.fingerprint}
                  >
                    {row.fingerprint ?? "—"}
                  </TableCell>
                  <TableCell className={FOLD}>
                    {formatDateTime(row.created * 1000)}
                  </TableCell>
                  <TableCell>
                    {isArchived
                      ? formatDateTime((row["archived-at"] ?? 0) * 1000)
                      : "—"}
                  </TableCell>
                  {(canChange || canRemove) && (
                    <TableCell className="py-1 text-right">
                      {canChange && (
                        <Button
                          size="icon"
                          variant="ghost"
                          className="h-8 w-8"
                          aria-label={t(
                            isArchived ? "restoreAria" : "archiveAria",
                            { id: row.id },
                          )}
                          onClick={() => {
                            setToggling(row);
                          }}
                        >
                          {isArchived ? (
                            <ArchiveRestore className="h-4 w-4" />
                          ) : (
                            <Archive className="h-4 w-4" />
                          )}
                        </Button>
                      )}
                      {canRemove && isArchived && (
                        <Button
                          size="icon"
                          variant="ghost"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          aria-label={t("removeAria", { id: row.id })}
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
              );
            })}
          </TableBody>
        </Table>
      )}
      {adding && (
        <PBSEncryptionKeyDialog
          pbsId={pbsId}
          onClose={() => {
            setAdding(false);
          }}
          onKey={setShown}
        />
      )}
      {shown !== null && (
        <ShowEncryptionKeyDialog
          shown={shown}
          onClose={() => {
            setShown(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={toggling}
        onClose={() => {
          setToggling(null);
        }}
        onConfirm={(key) => {
          archive.mutate({ key, archived: key["archived-at"] === undefined });
        }}
        destructive={false}
        title={(key) =>
          t(
            key["archived-at"] === undefined ? "archiveTitle" : "restoreTitle",
            {
              id: key.id,
            },
          )
        }
        description={(key) =>
          t(
            key["archived-at"] === undefined
              ? "archiveDescription"
              : "restoreDescription",
          )
        }
        confirmLabel={t("toggleArchived")}
      />
      <TypeToConfirmDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(key) => {
          remove.mutate(key);
        }}
        title={(key) => t("removeTitle", { id: key.id })}
        description={() => t("removeDescription")}
        name={(key) => key.id}
        confirmLabel={t("common:remove")}
      />
    </Panel>
  );
}
