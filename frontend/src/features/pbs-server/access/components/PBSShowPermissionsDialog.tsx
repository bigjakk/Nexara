import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { usePBSAccessPermissions } from "../api/pbs-access-queries";
import { PBSPrivilegeNotice } from "../../components/PBSPrivilegeNotice";

/**
 * PBS's Show Permissions (www/window/PermissionView.js): the privileges a user
 * or token holds, on every path with an ACL entry or on one, and whether each
 * propagates. PBS answers its own for the token itself, and another's only to a
 * caller with Sys.Audit on /access.
 */
export function PBSShowPermissionsDialog({
  pbsId,
  authId,
  path = "",
  onClose,
}: {
  pbsId: string;
  authId: string;
  path?: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const query = usePBSAccessPermissions(pbsId, authId, path);
  const rows = Object.entries(query.data ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .flatMap(([aclPath, privs]) =>
      Object.entries(privs)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([privilege, propagate]) => ({ aclPath, privilege, propagate })),
    );
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("permissions.showTitle", { authId })}</DialogTitle>
          <DialogDescription>
            {path === "" ? t("permissions.anyPath") : path}
          </DialogDescription>
        </DialogHeader>
        {query.isError && <PBSPrivilegeNotice error={query.error} />}
        {rows.length === 0 ? (
          <QueryStateNotice
            query={query}
            subject={t("permissions.title", { authId })}
            empty={t("permissions.empty")}
          />
        ) : (
          <div className="max-h-[50vh] overflow-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("permissions.path")}</TableHead>
                  <TableHead>{t("permissions.privilege")}</TableHead>
                  <TableHead>{t("permissions.propagate")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((row) => (
                  <TableRow key={`${row.aclPath}|${row.privilege}`}>
                    <TableCell className="font-mono text-[12.5px]">
                      {row.aclPath}
                    </TableCell>
                    <TableCell className="font-mono text-[12.5px]">
                      {row.privilege}
                    </TableCell>
                    <TableCell>
                      {row.propagate ? t("common:yes") : t("common:no")}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
        <DialogFooter>
          <Button onClick={onClose}>{t("common:close")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
