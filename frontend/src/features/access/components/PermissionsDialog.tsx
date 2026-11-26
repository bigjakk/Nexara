import { useTranslation } from "react-i18next";

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

import { useAccessPermissionsOf } from "../api/access-queries";
import { errorMessage } from "./accessSaves";

/**
 * What a user or an API token may do, path by path, as Proxmox's Permissions
 * window shows it (PermissionView.js): read live from the cluster for `id`, a
 * user id or a full token id.
 */
export function PermissionsDialog({
  clusterId,
  id,
  onClose,
}: {
  clusterId: string;
  id: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const query = useAccessPermissionsOf(clusterId, id);
  const data = query.data;
  const paths = Object.keys(data ?? {}).sort();

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("permissions.title", { id })}</DialogTitle>
          <DialogDescription>{t("permissions.description")}</DialogDescription>
        </DialogHeader>
        {data !== undefined ? (
          paths.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {t("permissions.none")}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="pl-0">
                    {t("permissions.path")}
                  </TableHead>
                  <TableHead>{t("permissions.privilege")}</TableHead>
                  <TableHead>{t("permissions.propagate")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {paths.flatMap((path) => {
                  const privs = data[path] ?? {};
                  const names = Object.keys(privs).sort();
                  if (names.length === 0) {
                    return [
                      <TableRow key={path}>
                        <TableCell className="pl-0 font-mono text-[12.5px]">
                          {path}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          —
                        </TableCell>
                        <TableCell />
                      </TableRow>,
                    ];
                  }
                  return names.map((priv, i) => (
                    <TableRow key={`${path} ${priv}`}>
                      <TableCell className="pl-0 font-mono text-[12.5px]">
                        {i === 0 ? path : ""}
                      </TableCell>
                      <TableCell className="font-mono text-[12.5px]">
                        {priv}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {privs[priv] ? t("common:yes") : t("common:no")}
                      </TableCell>
                    </TableRow>
                  ));
                })}
              </TableBody>
            </Table>
          )
        ) : query.isError ? (
          <p role="alert" className="text-sm text-destructive">
            {errorMessage(query.error, t("permissions.loadFailed"))}
          </p>
        ) : (
          <Skeleton className="h-32 w-full" />
        )}
      </DialogContent>
    </Dialog>
  );
}
