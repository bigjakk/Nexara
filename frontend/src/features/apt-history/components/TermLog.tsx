import { useTranslation } from "react-i18next";

import { QueryStateNotice } from "@/components/QueryStateNotice";
import type { HostRef } from "@/lib/host-ref";
import { cn } from "@/lib/utils";
import { useTransactionTermlog } from "../api/apt-history-queries";
import { renderTermLog, type TermStyle } from "../lib/term-log";
import type { AptHistoryEntry } from "../types/apt-history";

const STYLE_CLASS: Record<TermStyle, string> = {
  bold: "font-bold",
  dim: "opacity-60",
  red: "text-red-600 dark:text-red-400",
  green: "text-green-600 dark:text-green-400",
  yellow: "text-yellow-600 dark:text-yellow-400",
  blue: "text-blue-600 dark:text-blue-400",
  magenta: "text-fuchsia-600 dark:text-fuchsia-400",
  cyan: "text-cyan-600 dark:text-cyan-400",
};

/** One transaction's terminal output, with the styles Proxmox keeps. */
export function TermLog({
  host,
  entry,
}: {
  host: HostRef;
  entry: AptHistoryEntry;
}) {
  const { t } = useTranslation("apt-history");
  const query = useTransactionTermlog(host, entry, true);
  if (!query.data) {
    return (
      <QueryStateNotice
        query={query}
        subject={t("termlog.subject")}
        empty={t("termlog.empty")}
        skeletonClassName="h-24 w-full"
      />
    );
  }
  if (query.data.text === "") {
    return (
      <p className="text-sm text-muted-foreground">{t("termlog.empty")}</p>
    );
  }
  return (
    <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-foreground/[0.04] p-3 font-mono text-xs">
      {renderTermLog(query.data.text).map((segment, i) => (
        <span key={i} className={cn(segment.styles.map((s) => STYLE_CLASS[s]))}>
          {segment.text}
        </span>
      ))}
    </pre>
  );
}
