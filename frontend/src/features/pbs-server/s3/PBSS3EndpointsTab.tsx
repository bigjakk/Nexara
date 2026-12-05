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
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import { PBSS3EndpointDialog } from "./PBSS3EndpointDialog";
import {
  useDeletePBSS3Endpoint,
  usePBSS3Endpoints,
  type PBSS3Endpoint,
} from "./pbs-s3-queries";

/** A column folded away below md. */
const FOLD = "hidden md:table-cell";

/**
 * PBS's S3 Endpoints tab (www/config/S3ClientView.js): the endpoints in s3.cfg
 * with Add, Edit and Remove. The keys are never read.
 */
export function PBSS3EndpointsTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-s3");
  const can = usePBSServerCan(pbsId);
  const endpoints = usePBSS3Endpoints(pbsId);
  const remove = useDeletePBSS3Endpoint(pbsId);
  // The endpoint an edit opened for, its save token with it; "new" is an add.
  const [editing, setEditing] = useState<PBSS3Endpoint | "new" | null>(null);
  const [removing, setRemoving] = useState<PBSS3Endpoint | null>(null);
  const canChange = can.server("manage", "pbs");
  const canRemove = can.server("delete", "pbs");
  const rows = endpoints.data ?? [];

  if (endpoints.isError && isPBSRefusal(endpoints.error)) {
    return <PBSPrivilegeNotice error={endpoints.error} />;
  }
  return (
    <Panel
      flush
      title={t("title")}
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
            {t("endpoints.add")}
          </Button>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={endpoints}
            subject={t("endpoints.readFailed")}
            empty={t("endpoints.empty")}
          />
        </div>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>{t("endpoints.id")}</TableHead>
              <TableHead>{t("endpoints.endpoint")}</TableHead>
              <TableHead className={FOLD}>{t("endpoints.port")}</TableHead>
              <TableHead className={FOLD}>{t("endpoints.region")}</TableHead>
              <TableHead className={FOLD}>
                {t("endpoints.fingerprint")}
              </TableHead>
              {(canChange || canRemove) && <TableHead className="w-0" />}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.id}>
                <TableCell className="font-medium">{row.id}</TableCell>
                <TableCell className="font-mono text-[13px]">
                  {row.endpoint}
                </TableCell>
                <TableCell className={`${FOLD} tabular-nums`}>
                  {row.port ?? "—"}
                </TableCell>
                <TableCell className={FOLD}>{row.region ?? "—"}</TableCell>
                <TableCell
                  className={`${FOLD} max-w-[18rem] truncate font-mono text-[12.5px] text-muted-foreground`}
                  title={row.fingerprint}
                >
                  {row.fingerprint ?? "—"}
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
                        aria-label={t("endpoints.removeAria", { name: row.id })}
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
        <PBSS3EndpointDialog
          pbsId={pbsId}
          endpoint={editing === "new" ? null : editing}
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
        onConfirm={(endpoint) => {
          remove.mutate(endpoint);
        }}
        title={(endpoint) => t("endpoints.removeTitle", { name: endpoint.id })}
        description={() => t("endpoints.removeDescription")}
        confirmLabel={t("common:remove")}
      />
    </Panel>
  );
}
