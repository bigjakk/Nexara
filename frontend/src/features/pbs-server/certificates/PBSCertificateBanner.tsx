import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { formatDate } from "@/lib/format";
import {
  usePBSNodeStatus,
  usePBSServers,
} from "@/features/backup/api/backup-queries";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { usePBSPinnedCertificate } from "./api/pbs-certificate-queries";
import { needsTrust } from "./lib/trust";
import { PBSTrustCertificateDialog } from "./PBSTrustCertificateDialog";

const DAY_MS = 86_400_000;
/** PBS's own Certificates panel warns from the same lead (the renewal window is longer). */
const EXPIRY_WARNING_DAYS = 30;

/**
 * The line under a PBS server's title when its certificate needs attention:
 * changed (Nexara still pins the old one, or, with no pin, the trusted CAs no
 * longer vouch for it, so every call fails until it is trusted), about to
 * expire, or expired. Nothing when all is well, and nothing when the
 * certificate cannot be read: the server's status says so.
 */
export function PBSCertificateBanner({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-certificates");
  const pinned = usePBSPinnedCertificate(pbsId);
  const nodeStatus = usePBSNodeStatus(pbsId);
  const server = usePBSServers().data?.find((srv) => srv.id === pbsId);
  const canTrust = usePBSServerCan(pbsId).server("manage", "pbs");
  const [trustOpen, setTrustOpen] = useState(false);

  // A failing status read is when the certificate most likely changed: ask again.
  const { refetch } = pinned;
  const statusFailed = nodeStatus.isError;
  useEffect(() => {
    if (statusFailed) void refetch();
  }, [statusFailed, refetch]);

  const cert = pinned.data;
  if (cert === undefined || server === undefined) return null;
  const name = server.name;
  const changed = needsTrust(cert);
  const expiresAt = cert.live.not_after * 1000;
  const daysLeft = (expiresAt - Date.now()) / DAY_MS;
  if (!changed && daysLeft > EXPIRY_WARNING_DAYS) return null;

  const message = changed
    ? t(cert.pinned ? "banner.changed" : "banner.untrusted", { name })
    : daysLeft < 0
      ? t("banner.expired", { name, date: formatDate(expiresAt) })
      : t("banner.expires", { name, date: formatDate(expiresAt) });

  return (
    <>
      <div
        role="alert"
        className={
          changed || daysLeft < 0
            ? "rounded-[10px] bg-destructive/10 px-[18px] py-3"
            : "rounded-[10px] bg-amber-500/10 px-[18px] py-3"
        }
      >
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <ShieldAlert
            className={
              changed || daysLeft < 0
                ? "h-4 w-4 shrink-0 text-destructive"
                : "h-4 w-4 shrink-0 text-amber-500"
            }
            aria-hidden="true"
          />
          <p className="min-w-0 flex-[1_1_320px] text-sm">{message}</p>
          {changed && canTrust && (
            <Button
              size="sm"
              onClick={() => {
                setTrustOpen(true);
              }}
            >
              {t("banner.compareAndTrust")}
            </Button>
          )}
        </div>
      </div>
      {changed && canTrust && (
        <PBSTrustCertificateDialog
          pbsId={pbsId}
          serverName={name}
          open={trustOpen}
          onOpenChange={setTrustOpen}
        />
      )}
    </>
  );
}
