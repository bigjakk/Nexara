import { useState } from "react";
import { MoreHorizontal, Plug, Plus, RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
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
import { NoValue } from "@/features/clusters/components/node/StateText";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import { CreateDirectoryDialog } from "./CreateDirectoryDialog";
import {
  useDeletePBSDirectory,
  usePBSDirectories,
  type PBSDirectoryMount,
} from "./pbs-disks-queries";
import { useDiskTask } from "./useDiskTask";

const FOLD = "hidden md:table-cell";

/** The name of a directory: its path under /mnt/datastore, as PBS's own panel reads it. */
function dirName(mount: PBSDirectoryMount): string {
  return mount.path.replace("/mnt/datastore/", "");
}

/**
 * PBS's Directory panel (www/DirectoryList.js): the datastore mount units and
 * removable devices, Create: Directory and Remove.
 */
export function PBSDirectoryPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-disks");
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  const query = usePBSDirectories(pbsId);
  const remove = useDeletePBSDirectory(pbsId);
  const task = useDiskTask(pbsId);
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState<PBSDirectoryMount | null>(null);
  const canCreate = can.server("manage", "pbs");
  // A removable datastore has no mount unit of its own to remove.
  const canRemove =
    can.server("delete", "pbs") &&
    pbsOffers(version, PBS_FEATURES.DIRECTORY_DELETE);
  const mounts = query.data ?? [];

  if (query.isError && isPBSRefusal(query.error)) {
    return <PBSPrivilegeNotice error={query.error} />;
  }

  return (
    <>
      <Panel
        flush
        title={t("directory.title")}
        actions={
          <>
            <Button
              variant="outline"
              size="sm"
              className="gap-1.5"
              onClick={() => {
                void query.refetch();
              }}
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("common.reload")}
            </Button>
            {canCreate && (
              <Button
                size="sm"
                className="gap-1.5"
                onClick={() => {
                  setCreating(true);
                }}
              >
                <Plus className="h-3.5 w-3.5" />
                {t("directory.create")}
              </Button>
            )}
          </>
        }
      >
        {mounts.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={query}
              subject={t("directory.subject")}
              empty={t("directory.empty")}
              skeletonClassName="h-24 w-full"
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">
                  <span className="sr-only">{t("directory.removable")}</span>
                </TableHead>
                <TableHead>{t("directory.path")}</TableHead>
                <TableHead>{t("directory.device")}</TableHead>
                <TableHead>{t("directory.filesystem")}</TableHead>
                <TableHead className={FOLD}>{t("directory.options")}</TableHead>
                <TableHead className={FOLD}>
                  {t("directory.unitFile")}
                </TableHead>
                {canRemove && <TableHead className="w-12" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {mounts.map((mount) => (
                <TableRow key={`${mount.unitfile}:${mount.path}`}>
                  <TableCell>
                    {mount.removable && (
                      <Plug
                        className="h-3.5 w-3.5 text-muted-foreground"
                        aria-label={t("directory.removable")}
                      />
                    )}
                  </TableCell>
                  <TableCell className="font-mono text-[13px]">
                    {mount.path}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {mount.device}
                  </TableCell>
                  <TableCell>{mount.filesystem ?? <NoValue />}</TableCell>
                  <TableCell className={FOLD}>
                    {mount.options ?? <NoValue />}
                  </TableCell>
                  <TableCell
                    className={`${FOLD} font-mono text-[12.5px] text-muted-foreground`}
                  >
                    {mount.unitfile}
                  </TableCell>
                  {canRemove && (
                    <TableCell>
                      {!mount.removable && (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              aria-label={t("directory.actions", {
                                name: dirName(mount),
                              })}
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7 text-muted-foreground"
                            >
                              <MoreHorizontal />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            <DropdownMenuItem
                              onClick={() => {
                                setRemoving(mount);
                              }}
                            >
                              {t("directory.remove")}
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      )}
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {creating && (
        <CreateDirectoryDialog
          pbsId={pbsId}
          onClose={() => {
            setCreating(false);
          }}
          onStarted={(upid, name) => {
            task.follow(upid, t("directory.createTask", { name }));
          }}
        />
      )}
      <TypeToConfirmDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(target) => {
          remove.mutate(dirName(target));
        }}
        title={(target) =>
          t("directory.removeTitle", { name: dirName(target) })
        }
        description={(target) =>
          t("directory.removeBody", { name: dirName(target) })
        }
        name={dirName}
        confirmLabel={t("directory.removeConfirm")}
      />
      {task.dialog}
    </>
  );
}
