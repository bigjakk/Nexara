import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Box, Server } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import type { PortalMachine } from "@/types/api";
import { stateOf } from "../lib/machine-state";
import { RestoreBanner } from "./RestoreBanner";
import { UsageBars } from "./UsageBars";

/** One machine on the landing page: name, state, and its CPU and memory. */
export function MachineCard({ machine }: { machine: PortalMachine }) {
  const { t } = useTranslation("portal");
  const state = stateOf(machine);
  const Icon = machine.kind === "container" ? Box : Server;
  return (
    <Link
      to={`/portal/machines/${encodeURIComponent(machine.id)}`}
      className="block rounded-xl bg-card p-4 transition hover:bg-accent/40 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring"
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2">
          <Icon
            aria-label={t(`kind.${machine.kind}`)}
            className="h-4 w-4 shrink-0 text-muted-foreground"
          />
          <span className="min-w-0 truncate font-medium">
            {machine.name.trim() === "" ? t("unnamed") : machine.name}
          </span>
        </div>
        <Badge variant={state.tone}>{t(`state.${state.key}`)}</Badge>
      </div>
      {!machine.is_owner && (
        <p className="mt-1 text-xs text-muted-foreground">
          {t("sharedWithYou")}
        </p>
      )}
      {machine.available &&
        machine.suspended !== true &&
        machine.state === "running" && (
          <div className="mt-3">
            <UsageBars usage={machine.usage} />
          </div>
        )}
      {machine.gone != null && (
        <div className="mt-3">
          <RestoreBanner restore={machine.gone} />
        </div>
      )}
    </Link>
  );
}
