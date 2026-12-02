import { PBSCertificatesPanel } from "./PBSCertificatesPanel";

/**
 * PBS's Certificates tab (config/CertificateView.js): the server's certificate
 * and, under it, its ACME settings. The panels are stacked, each its own
 * component taking the server's id.
 */
export function PBSCertificatesTab({ pbsId }: { pbsId: string }) {
  return (
    <div className="space-y-4">
      <PBSCertificatesPanel pbsId={pbsId} />
    </div>
  );
}
