import { useState } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";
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
import { StateText } from "@/features/clusters/components/node/StateText";
import { formatBytes } from "@/lib/format";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import { CreateZFSDialog } from "./CreateZFSDialog";
import { usePBSZpools } from "./pbs-disks-queries";
import { useDiskTask } from "./useDiskTask";
import { ZpoolDetailDialog } from "./ZpoolDetailDialog";
import { zfsHealthTone } from "@/lib/zfs-health";

const FOLD = "hidden md:table-cell";

/** PBS's ZFS panel (www/ZFSList.js): the pools, Create: ZFS and a pool's Detail. */
export function PBSZFSPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-disks");
  const can = usePBSServerCan(pbsId);
  const query = usePBSZpools(pbsId);
  const task = useDiskTask(pbsId);
  const [creating, setCreating] = useState(false);
  const [detail, setDetail] = useState<string | null>(null);
  const pools = query.data ?? [];

  if (query.isError && isPBSRefusal(query.error)) {
    return <PBSPrivilegeNotice error={query.error} />;
  }

  return (
    <>
      <Panel
        flush
        title={t("zfs.title")}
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
            {can.server("manage", "pbs") && (
              <Button
                size="sm"
                className="gap-1.5"
                onClick={() => {
                  setCreating(true);
                }}
              >
                <Plus className="h-3.5 w-3.5" />
                {t("zfs.create")}
              </Button>
            )}
          </>
        }
      >
        {pools.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={query}
              subject={t("zfs.subject")}
              empty={t("zfs.empty")}
              skeletonClassName="h-24 w-full"
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead>{t("zfs.name")}</TableHead>
                <TableHead>{t("zfs.size")}</TableHead>
                <TableHead>{t("zfs.free")}</TableHead>
                <TableHead>{t("zfs.allocated")}</TableHead>
                <TableHead className={FOLD}>{t("zfs.fragmentation")}</TableHead>
                <TableHead>{t("zfs.health")}</TableHead>
                <TableHead className={FOLD}>{t("zfs.dedup")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pools.map((pool) => (
                <TableRow key={pool.name}>
                  <TableCell>
                    <button
                      type="button"
                      aria-label={t("zfs.detailOf", { name: pool.name })}
                      className="font-mono text-[13px] text-primary underline-offset-4 hover:underline"
                      onClick={() => {
                        setDetail(pool.name);
                      }}
                    >
                      {pool.name}
                    </button>
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(pool.size)}
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(pool.free)}
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(pool.alloc)}
                  </TableCell>
                  <TableCell className={`${FOLD} tabular-nums`}>
                    {`${String(pool.frag)}%`}
                  </TableCell>
                  <TableCell>
                    <StateText tone={zfsHealthTone(pool.health)}>
                      {pool.health}
                    </StateText>
                  </TableCell>
                  <TableCell className={`${FOLD} tabular-nums`}>
                    {`${pool.dedup.toFixed(2)}x`}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {creating && (
        <CreateZFSDialog
          pbsId={pbsId}
          onClose={() => {
            setCreating(false);
          }}
          onStarted={(upid, name) => {
            task.follow(upid, t("zfs.createTask", { name }));
          }}
        />
      )}
      <ZpoolDetailDialog
        pbsId={pbsId}
        name={detail}
        onClose={() => {
          setDetail(null);
        }}
      />
      {task.dialog}
    </>
  );
}
