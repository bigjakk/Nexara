import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { WarningCallout } from "@/components/WarningCallout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Panel } from "@/components/page/Panel";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { formatDateTime } from "@/lib/format";
import type { StaffPortal, StaffPortalRestore } from "@/types/api";
import { useResolvePortalRestore } from "../api/portal-admin-queries";

const RESOLVE_ERRORS = [
  "restore_running",
  "not_flagged",
  "before_unreadable",
  "identity_changed",
];

/** A restore has ended once it is done or failed; the others are open. */
const ended = (r: StaffPortalRestore) =>
  r.state === "done" || r.state === "failed";

/**
 * The machine's last customer restores, and the box that asks staff to look at
 * one that left the machine needing it.
 */
export function RestoresPanel({
  clusterId,
  vmid,
  kind,
  portal,
}: {
  clusterId: string;
  vmid: number;
  kind: "vm" | "container";
  portal: StaffPortal;
}) {
  const { t } = useTranslation("portal-admin");
  const { hasPermission } = usePermissions();
  const resolve = useResolvePortalRestore(clusterId, vmid);
  const settle = useSaveOutcome();
  const [error, setError] = useState<unknown>(null);
  const [confirmFirewall, setConfirmFirewall] = useState<true | null>(null);

  const restores = portal.restores ?? [];
  const attention = portal.machine?.restore_attention_at ?? null;
  // The route resolves only the machine's newest restore, once it has ended.
  const newest = restores[0];
  if (restores.length === 0 && attention === null) return null;

  const canResolve =
    hasPermission("manage", "portal") && hasPermission("manage", kind);
  // The box says what set the flag: the newest restore that has ended, not a retry under way.
  const lastEnded = restores.find(ended);
  const canFirewall = hasPermission("manage", "network");
  const open = newest !== undefined && !ended(newest);
  const code = error instanceof ApiClientError ? error.body.error : "";
  const firewallDiffers = code === "firewall_differs";

  const send = (restoreFirewall: boolean) => {
    if (newest === undefined) return;
    setError(null);
    settle(
      resolve.mutateAsync({
        restoreId: newest.id,
        body: restoreFirewall ? { restore_firewall: true } : {},
      }),
      {
        action: `Resolving the restore of guest ${String(vmid)}`,
        onSuccess: (r) => {
          toast.success(
            t(
              r.firewall_restored ? "guest.resolvedFirewall" : "guest.resolved",
            ),
          );
        },
        onError: setError,
      },
    );
  };

  return (
    <>
      {attention !== null && (
        <WarningCallout title={t("guest.attentionTitle")}>
          {lastEnded !== undefined && (
            <p>
              {t("guest.attentionBody", {
                outcome: outcomeText(t, lastEnded),
                volid: lastEnded.volid,
                when: formatDateTime(lastEnded.backup_time),
              })}
            </p>
          )}
          <p className="mt-1">{t("guest.attentionAdvice")}</p>
          {open && <p className="mt-1.5">{t("guest.resolveRunning")}</p>}
          {firewallDiffers && (
            <p role="alert" className="mt-1.5">
              {t("guest.firewallDiffers")}
              {!canFirewall && ` ${t("guest.firewallNeedsPermission")}`}
            </p>
          )}
          {error !== null && !firewallDiffers && (
            <p role="alert" className="mt-1.5 text-destructive">
              {RESOLVE_ERRORS.includes(code)
                ? t(`guest.resolveErrors.${code}`)
                : describeError(error)}
            </p>
          )}
          {canResolve && (
            <div className="mt-1.5 flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={open || resolve.isPending || newest === undefined}
                onClick={() => {
                  send(false);
                }}
              >
                {resolve.isPending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : null}
                {t("guest.resolve")}
              </Button>
              {firewallDiffers && canFirewall && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={resolve.isPending}
                  onClick={() => {
                    setConfirmFirewall(true);
                  }}
                >
                  {t("guest.putFirewallBack")}
                </Button>
              )}
            </div>
          )}
        </WarningCallout>
      )}
      {restores.length > 0 && (
        <Panel title={t("guest.restores")}>
          <ul className="divide-y">
            {restores.map((r) => (
              <li
                key={r.id}
                className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2.5"
              >
                <div className="min-w-0">
                  <div className="text-sm">
                    {t("guest.restoreBackup", {
                      when: formatDateTime(r.backup_time),
                    })}
                  </div>
                  <div className="text-[12.5px] text-muted-foreground">
                    {t("guest.restoreStarted", {
                      when: formatDateTime(r.created_at),
                    })}
                    {r.finished_at !== null &&
                      ` · ${t("guest.restoreFinished", { when: formatDateTime(r.finished_at) })}`}
                  </div>
                  <div className="break-all font-mono text-[11.5px] text-muted-foreground">
                    {r.volid}
                  </div>
                </div>
                <Badge variant={badgeOf(r)}>{outcomeText(t, r)}</Badge>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <ConfirmDeleteDialog
        target={confirmFirewall}
        onClose={() => {
          setConfirmFirewall(null);
        }}
        onConfirm={() => {
          send(true);
        }}
        title={() => t("guest.putFirewallBackTitle")}
        description={() => t("guest.putFirewallBackBody")}
        confirmLabel={t("guest.putFirewallBack")}
      />
    </>
  );
}

function badgeOf(r: StaffPortalRestore) {
  if (!ended(r)) return "secondary" as const;
  return r.outcome === "restored" ? ("healthy" as const) : ("warning" as const);
}

/** The outcome of an ended restore, else the state of an open one. */
function outcomeText(
  t: (key: string) => string,
  r: StaffPortalRestore,
): string {
  return r.outcome !== ""
    ? t(`guest.restoreOutcome.${r.outcome}`)
    : t(`guest.restoreState.${r.state}`);
}
