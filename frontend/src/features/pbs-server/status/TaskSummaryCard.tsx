import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { Panel } from "@/components/page/Panel";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useSummaryDays } from "./days-store";
import { useTaskSummary } from "./status-queries";
import { SUMMARY_TYPES, tasksLink, type SummaryCount } from "./summary";

const RESULTS = ["error", "warning", "ok"] as const;

/** PBS's Task Summary: the last N days' tasks by type and result; a count opens the Tasks tab on them. */
export function TaskSummaryCard({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const days = useSummaryDays();
  const { data, isLoading, isError } = useTaskSummary(pbsId, days);

  return (
    <Panel flush title={t("dashboard.taskSummary", { count: days })}>
      {isError ? (
        <p className="px-[18px] pb-4 text-sm text-muted-foreground">
          {t("dashboard.summaryFailed")}
        </p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("dashboard.type")}</TableHead>
              {RESULTS.map((result) => (
                <TableHead key={result} className="text-right">
                  {t(`dashboard.results.${result}`)}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody className={isLoading ? "opacity-60" : undefined}>
            {SUMMARY_TYPES.map(({ type, filter }) => {
              const count = data?.counts[type];
              return (
                <TableRow key={type}>
                  <TableCell>{t(`dashboard.types.${type}`)}</TableCell>
                  {RESULTS.map((result) => (
                    <TableCell key={result} className="text-right tabular-nums">
                      <CountLink
                        pbsId={pbsId}
                        filter={filter}
                        result={result}
                        count={count}
                        since={data?.since ?? 0}
                      />
                    </TableCell>
                  ))}
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
      {data?.truncated === true && (
        <p className="px-[18px] py-3 text-xs text-muted-foreground">
          {t("dashboard.truncated")}
        </p>
      )}
    </Panel>
  );
}

function CountLink({
  pbsId,
  filter,
  result,
  count,
  since,
}: {
  pbsId: string;
  filter: string;
  result: keyof SummaryCount;
  count: SummaryCount | undefined;
  since: number;
}) {
  if (count === undefined)
    return <span className="text-muted-foreground">-</span>;
  const n = count[result];
  if (n === 0) return <span className="text-muted-foreground">0</span>;
  return (
    <Link to={tasksLink(pbsId, filter, result, since)} className="underline">
      {n}
    </Link>
  );
}
