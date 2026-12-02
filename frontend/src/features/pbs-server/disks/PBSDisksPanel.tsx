import { useState } from "react";
import { MoreHorizontal, RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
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
import {
  DiskSMARTPanel,
  type DiskSMARTView,
} from "@/features/clusters/components/node/NodeDisksTab";
import {
  NoValue,
  StateText,
} from "@/features/clusters/components/node/StateText";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { formatBytes } from "@/lib/format";
import { cn } from "@/lib/utils";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import {
  canInitGpt,
  diskRows,
  wearoutUsed,
  wipeIsInUse,
  type DiskRow,
} from "./disk-rules";
import {
  useInitPBSDiskGPT,
  usePBSDiskSMART,
  usePBSDisks,
  useWipePBSDisk,
  type PBSSmartData,
} from "./pbs-disks-queries";
import { useDiskTask } from "./useDiskTask";

/** A column folded away below md. */
const FOLD = "hidden md:table-cell";

type Pending = { row: DiskRow; action: "gpt" | "wipe" };

/** PBS's verdict as the PVE panel draws one: its own words, upper case. */
function smartView(data: PBSSmartData | undefined): DiskSMARTView | undefined {
  if (!data) return undefined;
  return {
    health: data.status,
    attributes: data.attributes.map((a) => ({
      id: a.id ?? "",
      // The GUI's real-value and real-normalized: the field that is not the
      // duplicate PBS keeps for API stability (window/DiskSmart.js).
      name: a.name,
      value: a.normalized ?? a.value,
      worst: a.worst,
      threshold: a.threshold,
      raw: a.raw,
    })),
  };
}

/**
 * PBS's Disks panel (widget-toolkit panel/DiskList.js): the disks and their
 * partitions, with S.M.A.R.T., Initialize Disk with GPT and Wipe Disk.
 */
export function PBSDisksPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-disks");
  const { t: tc } = useTranslation("common");
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  const disksQuery = usePBSDisks(pbsId, { includePartitions: true });
  const initGpt = useInitPBSDiskGPT(pbsId);
  const wipe = useWipePBSDisk(pbsId);
  const task = useDiskTask(pbsId);
  const [smartDisk, setSmartDisk] = useState<string | null>(null);
  const smartQuery = usePBSDiskSMART(pbsId, smartDisk ?? "");
  const [pending, setPending] = useState<Pending | null>(null);

  const rows = diskRows(disksQuery.data ?? []);
  const diskCount = rows.filter((r) => r.partition === null).length;
  const canInit = can.server("manage", "pbs");
  const canWipe =
    can.server("delete", "pbs") && pbsOffers(version, PBS_FEATURES.WIPE_DISK);
  const showActions = canInit || canWipe;
  // Widget-toolkit's Usage column: PBS's usage, a partition's filesystem named
  // when it has one, and the words PBS gives a few of them.
  const usageText = (row: DiskRow): string => {
    const used = row.partition?.used ?? row.disk.used;
    const value =
      row.partition !== null && used === "filesystem"
        ? (row.partition.filesystem ?? used)
        : used;
    return t(`disks.usages.${value}`, { defaultValue: value });
  };

  const confirmWipe = (target: Pending) => {
    wipe.mutate(target.row.name, {
      onSuccess: (started) => {
        task.follow(
          started.upid,
          t("disks.wipeTask", { device: target.row.devpath }),
        );
      },
    });
  };

  const wipeDetails = (target: Pending) => {
    const { disk } = target.row;
    const usage =
      target.row.partition === null && (disk.partitions?.length ?? 0) > 0
        ? `${t("disks.usages.partitions")} (${(disk.partitions ?? [])
            .map((p) => usageText({ ...target.row, partition: p }))
            .join(", ")})`
        : usageText(target.row);
    return (
      <div className="space-y-1 text-sm text-muted-foreground">
        <p>
          {t("disks.wipeType", {
            value:
              target.row.partition !== null
                ? t("disks.types.partition")
                : t(`disks.types.${disk["disk-type"]}`, {
                    defaultValue: disk["disk-type"],
                  }),
          })}
        </p>
        <p>{t("disks.wipeUsage", { value: usage })}</p>
        <p>
          {t("disks.wipeSize", {
            value: formatBytes(target.row.partition?.size ?? disk.size),
          })}
        </p>
        {/* A partition has no serial of its own; the disk's is not its. */}
        {target.row.partition === null && (
          <p>{t("disks.wipeSerial", { value: disk.serial ?? "" })}</p>
        )}
        {target.row.devpath !== "" &&
          wipeIsInUse(target.row) &&
          !can.server("delete", "backup") && (
            <p className="text-amber-700 dark:text-amber-400">
              {t("disks.wipeNeedsBackupPerm")}
            </p>
          )}
      </div>
    );
  };

  if (disksQuery.isError && isPBSRefusal(disksQuery.error)) {
    return <PBSPrivilegeNotice error={disksQuery.error} />;
  }

  return (
    <div className="space-y-4">
      <Panel
        flush
        title={t("disks.title")}
        aside={
          diskCount > 0 ? t("disks.count", { count: diskCount }) : undefined
        }
        actions={
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            onClick={() => {
              void disksQuery.refetch();
            }}
          >
            <RefreshCw className="h-3.5 w-3.5" />
            {t("common.reload")}
          </Button>
        }
      >
        {rows.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={disksQuery}
              subject={t("common.readFailed")}
              empty={t("disks.empty")}
              skeletonClassName="h-48 w-full"
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead>{t("disks.device")}</TableHead>
                <TableHead>{t("disks.type")}</TableHead>
                <TableHead>{t("disks.usage")}</TableHead>
                <TableHead>{t("disks.size")}</TableHead>
                <TableHead className={FOLD}>{t("disks.gpt")}</TableHead>
                <TableHead className={FOLD}>{t("disks.model")}</TableHead>
                <TableHead className={FOLD}>{t("disks.serial")}</TableHead>
                <TableHead>{t("disks.smart")}</TableHead>
                <TableHead>{t("disks.wearout")}</TableHead>
                {showActions && <TableHead className="w-12" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => {
                const isPartition = row.partition !== null;
                const { disk } = row;
                const gpt = row.partition?.gpt ?? disk.gpt;
                const size = row.partition?.size ?? disk.size;
                return (
                  <TableRow
                    key={row.name}
                    data-state={
                      smartDisk === row.name && !isPartition
                        ? "selected"
                        : undefined
                    }
                  >
                    <TableCell
                      className={cn(
                        "font-mono text-[13px]",
                        isPartition && "pl-8",
                      )}
                    >
                      {isPartition ? (
                        row.devpath
                      ) : (
                        <button
                          type="button"
                          aria-expanded={smartDisk === row.name}
                          className="text-primary underline-offset-4 hover:underline"
                          onClick={() => {
                            setSmartDisk(
                              smartDisk === row.name ? null : row.name,
                            );
                          }}
                        >
                          {row.devpath}
                        </button>
                      )}
                    </TableCell>
                    <TableCell>
                      {isPartition
                        ? t("disks.types.partition")
                        : t(`disks.types.${disk["disk-type"]}`, {
                            defaultValue:
                              disk["disk-type"] || t("disks.types.unknown"),
                          })}
                    </TableCell>
                    <TableCell>{usageText(row)}</TableCell>
                    <TableCell className="tabular-nums">
                      {formatBytes(size)}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {gpt ? tc("yes") : tc("no")}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {isPartition ? <NoValue /> : (disk.model ?? <NoValue />)}
                    </TableCell>
                    <TableCell
                      className={cn(
                        FOLD,
                        "font-mono text-[12.5px] text-muted-foreground",
                      )}
                    >
                      {isPartition ? <NoValue /> : (disk.serial ?? <NoValue />)}
                    </TableCell>
                    <TableCell>
                      {isPartition ? (
                        <NoValue />
                      ) : (
                        <StateText
                          tone={
                            disk.status === "passed"
                              ? "ok"
                              : disk.status === "failed"
                                ? "bad"
                                : "off"
                          }
                        >
                          {disk.status === "passed"
                            ? "Passed"
                            : disk.status === "failed"
                              ? "Failed"
                              : tc("unknown")}
                        </StateText>
                      )}
                    </TableCell>
                    <TableCell className="tabular-nums">
                      {isPartition ? (
                        <NoValue />
                      ) : (
                        (wearoutUsed(disk.wearout) ?? <NoValue />)
                      )}
                    </TableCell>
                    {showActions && (
                      <TableCell>
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              aria-label={t("disks.actions", {
                                device: row.devpath,
                              })}
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7 text-muted-foreground"
                            >
                              <MoreHorizontal />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            {canInit && canInitGpt(row) && (
                              <DropdownMenuItem
                                onClick={() => {
                                  setPending({ row, action: "gpt" });
                                }}
                              >
                                {t("disks.initGpt")}
                              </DropdownMenuItem>
                            )}
                            {canWipe && (
                              <DropdownMenuItem
                                onClick={() => {
                                  setPending({ row, action: "wipe" });
                                }}
                              >
                                {t("disks.wipe")}
                              </DropdownMenuItem>
                            )}
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Panel>

      {smartDisk !== null && (
        <DiskSMARTPanel
          disk={smartDisk}
          smart={smartView(smartQuery.data)}
          query={smartQuery}
          onClose={() => {
            setSmartDisk(null);
          }}
        />
      )}

      <ConfirmDeleteDialog
        target={pending?.action === "gpt" ? pending : null}
        onClose={() => {
          setPending(null);
        }}
        onConfirm={(target) => {
          initGpt.mutate(target.row.name, {
            onSuccess: (started) => {
              task.follow(
                started.upid,
                t("disks.initTask", { device: target.row.devpath }),
              );
            },
          });
        }}
        title={(target) => t("disks.initTitle", { device: target.row.devpath })}
        description={() => t("disks.initBody")}
        confirmLabel={t("disks.initConfirm")}
        destructive={false}
      />
      <ConfirmDeleteDialog
        target={
          pending?.action === "wipe" && !wipeIsInUse(pending.row)
            ? pending
            : null
        }
        onClose={() => {
          setPending(null);
        }}
        onConfirm={confirmWipe}
        title={(target) => t("disks.wipeTitle", { device: target.row.devpath })}
        description={(target) => (
          <>
            <span className="block">
              {t("disks.wipeBody", { device: target.row.devpath })}
            </span>
            {wipeDetails(target)}
          </>
        )}
        confirmLabel={t("disks.wipeConfirm")}
      />
      <TypeToConfirmDialog
        target={
          pending?.action === "wipe" && wipeIsInUse(pending.row)
            ? pending
            : null
        }
        onClose={() => {
          setPending(null);
        }}
        onConfirm={confirmWipe}
        title={(target) => t("disks.wipeTitle", { device: target.row.devpath })}
        description={(target) =>
          t("disks.wipeBody", { device: target.row.devpath })
        }
        details={wipeDetails}
        name={(target) => target.row.devpath}
        confirmLabel={t("disks.wipeConfirm")}
      />
      {task.dialog}
    </div>
  );
}
