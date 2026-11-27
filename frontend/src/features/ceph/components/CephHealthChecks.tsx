import { BellOff } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { cephSeverity, severityDotClass } from "../lib/ceph-health";
import type { CephHealthCheckItem } from "../types/ceph";

interface CephHealthChecksProps {
  checks: CephHealthCheckItem[];
  className?: string;
}

/**
 * Renders the list of Ceph health checks (the reasons behind a warning/error).
 * A muted one is faded and says so, as Proxmox's Status panel has it.
 */
export function CephHealthChecks({ checks, className }: CephHealthChecksProps) {
  const { t } = useTranslation("ceph");
  if (checks.length === 0) return null;

  return (
    <ul className={cn("space-y-2.5", className)}>
      {checks.map((c) => {
        const sev = cephSeverity(c.severity);
        const muted = c.muted === true;
        return (
          <li key={c.type} className={cn("text-sm", muted && "opacity-75")}>
            <div className="flex items-start gap-2.5">
              {muted ? (
                <BellOff
                  aria-hidden="true"
                  className="mt-[3px] h-3.5 w-3.5 shrink-0 text-muted-foreground"
                />
              ) : (
                <span
                  className={cn(
                    "mt-[7px] h-1.5 w-1.5 shrink-0 rounded-full",
                    severityDotClass[sev],
                  )}
                />
              )}
              <span className="min-w-0 [overflow-wrap:anywhere]">
                <span className="font-medium">{c.message}</span>
                <span className="ml-2 font-mono text-[12px] text-muted-foreground">
                  {c.type}
                </span>
                {muted && (
                  <span
                    className="ml-2 text-[12px] text-muted-foreground"
                    title={t("mutedHint")}
                  >
                    {t("muted")}
                  </span>
                )}
              </span>
            </div>
            {c.detail.length > 0 && (
              <ul className="ml-4 mt-1 space-y-0.5 text-[12.5px] leading-relaxed text-muted-foreground">
                {c.detail.map((d, i) => (
                  <li key={`${c.type}:${String(i)}`}>{d}</li>
                ))}
              </ul>
            )}
          </li>
        );
      })}
    </ul>
  );
}
