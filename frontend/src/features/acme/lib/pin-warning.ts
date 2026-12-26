import { toast } from "sonner";
import type { CustomCertificateAnswer } from "../api/acme-queries";

/**
 * Said by the upload's and the delete's confirmation: what follows for the pin. A
 * single-node cluster and an api_url that is a host name show no TLS banner, so
 * the other way back, Edit cluster, is named too.
 */
export const PIN_SENTENCE =
  "If this node is Nexara's address for the cluster, live calls fail until you approve the new certificate: Verify certificate on the TLS banner, or Edit cluster → Re-fetch certificate. A cluster that is not pinned needs that only when no CA Nexara trusts issued it. Nexara never re-pins by itself, but its failover trusts the certificate the collector next reads from this node.";

/** What the answer says about the pins, said once; nothing re-pins. */
export function warnPin(node: string, answer: CustomCertificateAnswer) {
  if (answer.affects_pin === "ca") {
    toast.warning(
      `${node} now serves a different certificate. If no CA Nexara trusts issued it, live calls fail until you use Edit cluster → Re-fetch certificate.`,
    );
  } else if (answer.affects_pin !== "no") {
    toast.warning(
      `${node} now serves a different certificate. Nexara's pinned one ${answer.affects_pin === "yes" ? "no longer matches" : "may no longer match"}: use Verify certificate on the TLS banner, or Edit cluster → Re-fetch certificate.`,
    );
  } else if (answer.affects_failover) {
    toast.warning(
      `${node} now serves a different certificate, which Nexara trusts for failover as the collector next reads it.`,
    );
  }
}
