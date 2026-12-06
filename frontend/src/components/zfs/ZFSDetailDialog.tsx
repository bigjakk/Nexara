import { useTranslation } from "react-i18next";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { DefGrid } from "@/components/page/Panel";
import { DetailField } from "@/components/DetailField";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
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
import { StateText } from "@/features/clusters/components/node/StateText";
import { zfsHealthTone } from "@/lib/zfs-health";

/** One device of a pool's tree, as both Proxmox products answer it. */
export interface ZFSVdev {
  name: string;
  state: string | null;
  read: number | null;
  write: number | null;
  cksum: number | null;
  msg: string | null;
  children: ZFSVdev[] | null;
}

/** `zpool status` of one pool and its device tree. */
export interface ZFSPoolDetail {
  name: string;
  state: string | null;
  scan: string | null;
  status: string | null;
  action: string | null;
  errors: string | null;
  children: ZFSVdev[] | null;
}

/** The tree as rows, each with its depth, the way the Detail window expands it. */
function flatten(
  nodes: readonly ZFSVdev[] | null,
  depth = 0,
): { node: ZFSVdev; depth: number }[] {
  return (nodes ?? []).flatMap((node) => [
    { node, depth },
    ...flatten(node.children, depth + 1),
  ]);
}

/**
 * The pool Status window both products share (widget-toolkit window/ZFSDetail.js):
 * health, scan, status, action, errors, devices. The caller owns the query.
 */
export function ZFSDetailDialog({
  name,
  query,
  onClose,
}: {
  /** The pool shown; null keeps the dialog closed. */
  name: string | null;
  query: Parameters<typeof QueryStateNotice>[0]["query"] & {
    data: ZFSPoolDetail | undefined;
    refetch: () => unknown;
    isFetching: boolean;
  };
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-disks");
  const detail = query.data;
  return (
    <Dialog
      open={name !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {t("zfs.detailTitle", { name: name ?? "" })}
          </DialogTitle>
        </DialogHeader>
        {detail ? (
          <div className="space-y-4">
            <DefGrid>
              <DetailField label={t("zfs.health")}>
                {detail.state !== null ? (
                  <StateText tone={zfsHealthTone(detail.state)}>
                    {detail.state}
                  </StateText>
                ) : (
                  "-"
                )}
              </DetailField>
              <DetailField label={t("zfs.scan")}>
                {detail.scan ?? "-"}
              </DetailField>
              <DetailField label={t("zfs.status")}>
                {detail.status ?? "-"}
              </DetailField>
              <DetailField label={t("zfs.action")}>
                {detail.action ?? "-"}
              </DetailField>
              <DetailField label={t("zfs.errors")}>
                {detail.errors ?? "-"}
              </DetailField>
            </DefGrid>
            <div className="max-h-72 overflow-auto">
              <Table className="whitespace-nowrap">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("zfs.vdevName")}</TableHead>
                    <TableHead>{t("zfs.health")}</TableHead>
                    <TableHead className="text-right">
                      {t("zfs.read")}
                    </TableHead>
                    <TableHead className="text-right">
                      {t("zfs.write")}
                    </TableHead>
                    <TableHead className="text-right">
                      {t("zfs.cksum")}
                    </TableHead>
                    <TableHead>{t("zfs.message")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {flatten(detail.children).map(({ node, depth }, i) => (
                    <TableRow key={`${node.name}:${String(i)}`}>
                      <TableCell
                        className="font-mono text-[13px]"
                        style={{ paddingLeft: `${String(depth * 20 + 16)}px` }}
                      >
                        {node.name}
                      </TableCell>
                      <TableCell>
                        {node.state !== null ? (
                          <StateText tone={zfsHealthTone(node.state)}>
                            {node.state}
                          </StateText>
                        ) : null}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {node.read}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {node.write}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {node.cksum}
                      </TableCell>
                      <TableCell>{node.msg}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </div>
        ) : (
          <QueryStateNotice
            query={query}
            subject={t("zfs.detailSubject")}
            empty={t("zfs.empty")}
            identity={name ?? ""}
            skeletonClassName="h-32 w-full"
          />
        )}
        <DialogFooter>
          <Button
            variant="outline"
            disabled={query.isFetching}
            onClick={() => {
              void query.refetch();
            }}
          >
            {t("common.reload")}
          </Button>
          <Button variant="outline" onClick={onClose}>
            {t("common:close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
