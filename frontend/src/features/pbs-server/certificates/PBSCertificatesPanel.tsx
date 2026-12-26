import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Trash2, Upload } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DetailField } from "@/components/DetailField";
import { DefGrid, Panel } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { formatDate } from "@/lib/format";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import { ViewCertificateButton } from "@/features/acme/components/ViewCertificateButton";
import { publicKeyText } from "@/features/acme/lib/public-key-text";
import type { NodeCertificate } from "@/features/acme/api/acme-queries";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import {
  useDeletePBSCertificate,
  usePBSCertificates,
  usePBSPinnedCertificate,
  type PBSCertificate,
} from "./api/pbs-certificate-queries";
import { needsTrust } from "./lib/trust";
import { PBSTrustCertificateDialog } from "./PBSTrustCertificateDialog";
import { PBSUploadCertificateDialog } from "./PBSUploadCertificateDialog";

const DAY_MS = 86_400_000;
const EXPIRY_WARNING_DAYS = 30;

/** The certificate in the shape the shared View Certificate window reads. */
function asNodeCertificate(cert: PBSCertificate): NodeCertificate {
  return { ...cert, san: cert.san.join(", ") };
}

/**
 * The server's Certificates grid, as PBS's own panel (config/CertificateView.js):
 * the certificate, Upload Custom Certificate and Delete Custom Certificate.
 * Either changes the certificate's fingerprint, and Nexara pins it, so each ends
 * in the Trust step instead of leaving the server unreachable.
 */
export function PBSCertificatesPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-certificates");
  const can = usePBSServerCan(pbsId);
  const canWrite =
    can.server("manage", "pbs") && can.server("manage", "certificate");
  const server = usePBSServers().data?.find((srv) => srv.id === pbsId);
  const certs = usePBSCertificates(pbsId);
  const pinned = usePBSPinnedCertificate(pbsId);
  const remove = useDeletePBSCertificate(pbsId);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState<true | null>(null);
  // Set once a change went through: the Trust step, with what PBS attested ("" for none).
  const [trust, setTrust] = useState<string | null>(null);
  const name = server?.name ?? "";

  // A server verified by the trusted CAs has no pin to move, unless they no
  // longer vouch for the certificate it serves now.
  const changed = (attested: string) => {
    if (pinned.data?.pinned !== false) {
      setTrust(attested);
      return;
    }
    void pinned.refetch().then((res) => {
      if (res.data !== undefined && needsTrust(res.data)) setTrust(attested);
    });
  };

  return (
    <Panel
      title={t("panel.title")}
      actions={
        canWrite ? (
          <>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setUploadOpen(true);
              }}
            >
              <Upload className="h-4 w-4" />
              {t("panel.upload")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setDeleteOpen(true);
              }}
            >
              <Trash2 className="h-4 w-4" />
              {t("panel.delete")}
            </Button>
          </>
        ) : undefined
      }
    >
      {certs.isLoading ? (
        <Skeleton className="h-24 w-full" />
      ) : certs.isError ? (
        isPBSRefusal(certs.error) ? (
          <PBSPrivilegeNotice error={certs.error} />
        ) : (
          <p className="text-sm text-destructive">{certs.error.message}</p>
        )
      ) : (
        <ul className="divide-y">
          {(certs.data ?? []).map((cert) => {
            const daysLeft =
              cert.notafter === undefined
                ? undefined
                : (cert.notafter * 1000 - Date.now()) / DAY_MS;
            return (
              <li key={cert.filename} className="py-4 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="font-mono text-sm font-semibold">
                    {cert.filename}
                  </span>
                  {daysLeft !== undefined && daysLeft < 0 ? (
                    <Badge variant="destructive">{t("panel.expired")}</Badge>
                  ) : daysLeft !== undefined &&
                    daysLeft < EXPIRY_WARNING_DAYS ? (
                    <Badge variant="warning">{t("panel.expiring")}</Badge>
                  ) : (
                    <Badge variant="healthy">{t("panel.valid")}</Badge>
                  )}
                  <ViewCertificateButton cert={asNodeCertificate(cert)} />
                </div>
                <DefGrid className="mt-2.5 grid-cols-[repeat(auto-fit,minmax(min(11rem,100%),1fr))] [&_dd]:[overflow-wrap:anywhere]">
                  <DetailField label={t("panel.subject")}>
                    {cert.subject}
                  </DetailField>
                  <DetailField label={t("panel.issuer")}>
                    {cert.issuer}
                  </DetailField>
                  <DetailField label={t("panel.san")}>
                    {cert.san.length > 0 ? cert.san.join(", ") : "—"}
                  </DetailField>
                  <DetailField label={t("panel.validSince")}>
                    {cert.notbefore === undefined
                      ? "—"
                      : formatDate(cert.notbefore * 1000)}
                  </DetailField>
                  <DetailField label={t("panel.expires")}>
                    {cert.notafter === undefined
                      ? "—"
                      : formatDate(cert.notafter * 1000)}
                  </DetailField>
                  <DetailField label={t("panel.fingerprint")} variant="mono">
                    {cert.fingerprint ?? "—"}
                  </DetailField>
                  <DetailField label={t("panel.publicKey")}>
                    {publicKeyText(asNodeCertificate(cert))}
                  </DetailField>
                </DefGrid>
              </li>
            );
          })}
        </ul>
      )}

      {uploadOpen && (
        <PBSUploadCertificateDialog
          pbsId={pbsId}
          serverName={name}
          open
          onOpenChange={setUploadOpen}
          onUploaded={changed}
        />
      )}
      <ConfirmDeleteDialog
        target={deleteOpen}
        onClose={() => {
          setDeleteOpen(null);
        }}
        onConfirm={() => {
          remove.mutate(undefined, {
            onSuccess: () => {
              changed("");
            },
          });
        }}
        title={() => t("panel.deleteTitle")}
        description={() => t("panel.deleteDescription")}
        confirmLabel={t("panel.delete")}
      />
      {trust !== null && (
        <PBSTrustCertificateDialog
          pbsId={pbsId}
          serverName={name}
          open
          onOpenChange={(open) => {
            if (!open) setTrust(null);
          }}
          {...(trust !== "" ? { attested: trust } : {})}
        />
      )}
    </Panel>
  );
}
