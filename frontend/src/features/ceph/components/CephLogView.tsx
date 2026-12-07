import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ChevronLeft,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
} from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { useCephLog } from "../api/ceph-queries";

const PAGE_SIZE = 500;
const ANY_NODE = "__any__";

/**
 * Proxmox's Ceph Log: the cluster log of one node, newest page first, with
 * paging. As the node syslog's reader does, `start` null means "the newest
 * page" (the server's start of -1), so new lines are not skipped by a total
 * that grew since the last read.
 */
export function CephLogView({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("ceph");
  const nodes = useClusterNodes(clusterId);
  const [node, setNode] = useState(ANY_NODE);
  // The first line wanted, 0-based; null is the newest page, which holds the
  // last PAGE_SIZE lines whatever the total (the server's start of -1).
  // A page that stops short of the one after it (the first lines of a log
  // shorter than two pages) asks for fewer lines, so no line is shown twice.
  const [{ start, limit }, setPage] = useState<{
    start: number | null;
    limit: number;
  }>({ start: null, limit: PAGE_SIZE });
  const setStart = (s: number | null) => {
    setPage({ start: s, limit: PAGE_SIZE });
  };
  const query = useCephLog(clusterId, {
    node: node === ANY_NODE ? undefined : node,
    start: start ?? undefined,
    limit,
  });
  const { data, isFetching } = query;
  const lines = data?.lines ?? [];
  const total = data?.total ?? 0;
  // The page is labelled and stepped from the line numbers the server sent.
  const firstN = lines[0]?.n ?? 1;
  const lastN = lines[lines.length - 1]?.n ?? 0;
  const goTo = (offset: number) => {
    setStart(offset + PAGE_SIZE >= total ? null : Math.max(0, offset));
  };
  const goPrevious = () => {
    const offset = Math.max(0, firstN - 1 - PAGE_SIZE);
    setPage({ start: offset, limit: firstN - 1 - offset });
  };

  return (
    <Panel
      flush
      title={t("log.title")}
      aside={data ? t("log.from", { node: data.node }) : undefined}
      actions={
        <Select
          value={node}
          onValueChange={(v) => {
            setNode(v);
            setStart(null);
          }}
        >
          <SelectTrigger aria-label={t("log.node")} className="h-8 w-48">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ANY_NODE}>{t("log.anyNode")}</SelectItem>
            {(nodes.data ?? []).map((n) => (
              <SelectItem key={n.name} value={n.name}>
                {n.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      }
    >
      {lines.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={query}
            subject={t("log.subject")}
            empty={t("log.empty")}
            identity={node}
            skeletonClassName="h-64 w-full"
          />
        </div>
      ) : (
        <>
          <div className="max-h-[600px] overflow-auto border-y bg-foreground/[0.03] px-[18px] py-3">
            <pre className="text-xs leading-relaxed">
              {lines.map((line) => (
                <div key={line.n} className="hover:bg-foreground/[0.06]">
                  {line.t}
                </div>
              ))}
            </pre>
          </div>
          {total > PAGE_SIZE && (
            <div className="flex flex-wrap items-center justify-between gap-2 px-[18px] py-3">
              <span className="text-[12.5px] text-muted-foreground">
                {t("log.range", {
                  from: firstN.toLocaleString(),
                  to: lastN.toLocaleString(),
                  total: total.toLocaleString(),
                })}
              </span>
              <div className="flex items-center gap-1">
                <Button
                  aria-label={t("log.first")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={firstN <= 1 || isFetching}
                  onClick={() => {
                    goTo(0);
                  }}
                >
                  <ChevronsLeft className="h-4 w-4" />
                </Button>
                <Button
                  aria-label={t("log.previous")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={firstN <= 1 || isFetching}
                  onClick={() => {
                    goPrevious();
                  }}
                >
                  <ChevronLeft className="h-4 w-4" />
                </Button>
                <Button
                  aria-label={t("log.next")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={lastN >= total || isFetching}
                  onClick={() => {
                    goTo(lastN);
                  }}
                >
                  <ChevronRight className="h-4 w-4" />
                </Button>
                <Button
                  aria-label={t("log.last")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={start === null || isFetching}
                  onClick={() => {
                    setStart(null);
                  }}
                >
                  <ChevronsRight className="h-4 w-4" />
                </Button>
              </div>
            </div>
          )}
        </>
      )}
    </Panel>
  );
}
