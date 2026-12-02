import { useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { PropertyList, PropertyRow } from "@/components/page/Panel";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { copyText } from "@/lib/clipboard";
import { DateTime } from "@/components/DateTime";
import type { NodeCertificate } from "@/features/acme/api/acme-queries";

/**
 * Proxmox's View Certificate (node/Certificates.js, CertificateViewer): the
 * certificate's fields and its PEM, read-only, with Copy.
 */
export function ViewCertificateButton({ cert }: { cert: NodeCertificate }) {
  const [open, setOpen] = useState(false);
  const pemField = useRef<HTMLTextAreaElement>(null);
  const pem = cert.pem ?? "";
  const when = (ts?: number) => (
    <DateTime value={ts === undefined ? null : ts * 1000} />
  );
  const rows: [string, React.ReactNode][] = [
    ["Name", cert.filename ?? "—"],
    ["Fingerprint", cert.fingerprint ?? "—"],
    ["Issuer", cert.issuer ?? "—"],
    ["Subject", cert.subject ?? "—"],
    ["Public Key Type", cert["public-key-type"] ?? "—"],
    ["Public Key Size", cert["public-key-bits"] ?? "—"],
    ["Valid Since", when(cert.notbefore)],
    ["Expires", when(cert.notafter)],
    ["Subject Alternative Names", cert.san ?? "—"],
  ];

  function handleCopy() {
    // From the field itself when the clipboard API is out of reach: the dialog
    // traps focus, which a field outside it would lose.
    void copyText(pem, pemField.current ?? undefined).then((ok) => {
      if (ok) toast.success("Certificate copied.");
      else toast.error("Could not copy. Select the text and copy it.");
    });
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" variant="ghost" className="h-7">
          View certificate
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] max-w-3xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Certificate {cert.filename}</DialogTitle>
          <DialogDescription>
            As the node reads it, read-only.
          </DialogDescription>
        </DialogHeader>
        <PropertyList>
          {rows.map(([label, value]) => (
            <PropertyRow key={label} label={label}>
              {value}
            </PropertyRow>
          ))}
        </PropertyList>
        <div className="space-y-2">
          <Label htmlFor={`pem-${cert.filename ?? ""}`}>Raw Certificate</Label>
          <Textarea
            id={`pem-${cert.filename ?? ""}`}
            ref={pemField}
            readOnly
            value={pem}
            className="h-48 font-mono text-xs"
          />
        </div>
        <DialogFooter>
          <Button variant="outline" disabled={pem === ""} onClick={handleCopy}>
            Copy
          </Button>
          <Button
            onClick={() => {
              setOpen(false);
            }}
          >
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
