import { useState } from "react";
import { Pencil, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { DateTime } from "@/components/DateTime";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { CheckField, Field } from "@/components/page/Field";
import { Panel } from "@/components/page/Panel";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { tfaEntryLocked } from "@/lib/tfa";
import {
  useDeletePBSTFAEntry,
  usePBSTFA,
  useUpdatePBSTFAEntry,
  type PBSTFAEntry,
} from "./api/pbs-access-queries";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isEnabled, userOfAuthId } from "./lib/pbs-access";

interface TFARow extends PBSTFAEntry {
  userid: string;
  locked: boolean;
}

/**
 * PBS's Two Factor Authentication view. PBS asks the password of the caller's
 * user to change an entry unless the caller is root@pam, and Nexara holds no
 * password, so Edit and Remove are for a root@pam token only. There is no Add:
 * a second factor's secret would pass through Nexara.
 */
export function PBSTFATab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const query = usePBSTFA(pbsId);
  const update = useUpdatePBSTFAEntry(pbsId);
  const del = useDeletePBSTFAEntry(pbsId);
  const settle = useSaveOutcome(null);
  const ownTokenId =
    usePBSServers().data?.find((s) => s.id === pbsId)?.token_id ?? "";
  const [editing, setEditing] = useState<TFARow | null>(null);
  const [removing, setRemoving] = useState<TFARow | null>(null);
  const [description, setDescription] = useState("");
  const [enabled, setEnabled] = useState(true);

  const isRoot = userOfAuthId(ownTokenId) === "root@pam";
  const writable = isRoot && can.server("manage", "pbs") && can.server("manage", "access");
  const removable = isRoot && can.server("delete", "pbs") && can.server("manage", "access");
  const nowSeconds = Date.now() / 1000;
  const rows: TFARow[] = (query.data ?? []).flatMap((u) =>
    u.entries.map((e) => ({
      ...e,
      userid: u.userid,
      locked: tfaEntryLocked(u, e.type, nowSeconds),
    })),
  );

  return (
    <div className="space-y-4">
      <Panel title={t("tfa.title")} flush>
        {!isRoot && (
          <p className="px-4 pb-3 text-sm text-muted-foreground">
            {t("tfa.needsRoot")}
          </p>
        )}
        {rows.length === 0 ? (
          <div className="space-y-3 px-4 pb-4">
            {query.isError && <PBSPrivilegeNotice error={query.error} />}
            <QueryStateNotice
              query={query}
              subject={t("tfa.title").toLowerCase()}
              empty={t("tfa.empty")}
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("tfa.user")}</TableHead>
                <TableHead>{t("common.enabled")}</TableHead>
                <TableHead>{t("tfa.type")}</TableHead>
                <TableHead>{t("tfa.created")}</TableHead>
                <TableHead>{t("tfa.description")}</TableHead>
                <TableHead className="w-0" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={`${row.userid}|${row.id}`}>
                  <TableCell className="font-mono text-[12.5px]">
                    {row.userid}
                  </TableCell>
                  <TableCell>
                    {row.locked
                      ? t("tfa.locked")
                      : isEnabled(row)
                        ? t("common:yes")
                        : t("common:no")}
                  </TableCell>
                  <TableCell>{row.type}</TableCell>
                  <TableCell>
                    <DateTime value={row.created * 1000} />
                  </TableCell>
                  <TableCell>{row.description}</TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-1">
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`${t("tfa.edit")} ${row.userid} ${row.description}`}
                        disabled={!writable}
                        onClick={() => {
                          setDescription(row.description);
                          setEnabled(isEnabled(row));
                          setEditing(row);
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`${t("tfa.remove")} ${row.userid} ${row.description}`}
                        disabled={!removable}
                        onClick={() => {
                          setRemoving(row);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {editing !== null && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) setEditing(null);
          }}
        >
          <DialogContent className="max-w-md">
            <DialogHeader>
              <DialogTitle>
                {t("tfa.editTitle", { userid: editing.userid })}
              </DialogTitle>
              <DialogDescription className="sr-only">
                {t("tfa.title")}
              </DialogDescription>
            </DialogHeader>
            <Field label={t("tfa.description")} htmlFor="pbs-tfa-description">
              <Input
                id="pbs-tfa-description"
                value={description}
                onChange={(e) => {
                  setDescription(e.target.value);
                }}
              />
            </Field>
            <CheckField
              id="pbs-tfa-enable"
              label={t("common.enabled")}
              checked={enabled}
              onCheckedChange={setEnabled}
            />
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  setEditing(null);
                }}
              >
                {t("common:cancel")}
              </Button>
              <Button
                disabled={update.isPending}
                onClick={() => {
                  const row = editing;
                  settle(
                    update.mutateAsync({
                      userid: row.userid,
                      id: row.id,
                      description,
                      enable: enabled,
                    }),
                    {
                      action: t("tfa.saving", { userid: row.userid }),
                      onSuccess: () => {
                        setEditing(null);
                      },
                      onError: (err) => {
                        toast.error(describeError(err) || t("tfa.saveFailed"));
                      },
                    },
                  );
                }}
              >
                {t("common:save")}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        title={() => t("tfa.removeTitle")}
        description={(r) =>
          t("tfa.removeBody", {
            type: r.type,
            description: r.description,
            userid: r.userid,
          })
        }
        confirmLabel={t("tfa.remove")}
        onConfirm={(r) => {
          settle(del.mutateAsync({ userid: r.userid, id: r.id }), {
            action: t("tfa.removing", { userid: r.userid }),
            onError: (err) => {
              toast.error(describeError(err) || t("tfa.saveFailed"));
            },
          });
        }}
      />
    </div>
  );
}
