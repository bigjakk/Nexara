import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Segmented } from "@/components/ui/segmented";
import { PBSACMEAccountsPanel } from "./PBSACMEAccountsPanel";
import { PBSACMEDomainsPanel } from "./PBSACMEDomainsPanel";
import { PBSACMEPluginsPanel } from "./PBSACMEPluginsPanel";
import { PBSCertificatesPanel } from "./PBSCertificatesPanel";

type View = "certificates" | "accounts";

/**
 * PBS's Certificates tab (config/CertificateView.js): the certificate with its
 * ACME domains, and, as a second view, the ACME accounts and plugins. Each panel
 * is its own component taking the server's id; only the view on show is mounted.
 */
export function PBSCertificatesTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-certificates");
  const [view, setView] = useState<View>("certificates");
  return (
    <div className="space-y-4">
      <Segmented
        aria-label={t("subtabs.label")}
        size="md"
        value={view}
        onValueChange={setView}
        options={[
          { value: "certificates", label: t("subtabs.certificates") },
          { value: "accounts", label: t("subtabs.accounts") },
        ]}
      />
      {view === "certificates" ? (
        <>
          <PBSCertificatesPanel pbsId={pbsId} />
          <PBSACMEDomainsPanel pbsId={pbsId} />
        </>
      ) : (
        <>
          <PBSACMEAccountsPanel pbsId={pbsId} />
          <PBSACMEPluginsPanel pbsId={pbsId} />
        </>
      )}
    </div>
  );
}
