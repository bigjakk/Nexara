import { useId, useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { PIN_SENTENCE, warnPin } from "../lib/pin-warning";
import { FromFile } from "@/features/pbs-server/certificates/PBSUploadCertificateDialog";
import { useUploadNodeCertificate } from "../api/acme-queries";

interface CustomCertificateDialogProps {
  clusterId: string;
  /**
   * The node the dialog was opened for, and whether it then served a certificate
   * of its own: fixed at open, so a node list that changes under the dialog
   * cannot retarget it. Null while closed.
   */
  target: { node: string; replaces: boolean } | null;
  onClose: () => void;
}

/**
 * Proxmox's Upload Custom Certificate window. The private key is optional (an
 * empty one keeps the key the node holds, if it has one) and write-only: it is
 * held here only until the request goes, cleared on close, and the mutation
 * holding it is dropped on settling (gcTime 0). The request always carries force
 * and restart, as Proxmox's own window does. The button is the confirmation, so
 * the pin sentence sits above it.
 */
export function CustomCertificateDialog({
  clusterId,
  target,
  onClose,
}: CustomCertificateDialogProps) {
  const node = target?.node ?? "";
  const open = target !== null;
  const upload = useUploadNodeCertificate(clusterId);
  const settle = useSaveOutcome(target?.node ?? null);
  const [key, setKey] = useState("");
  const [chain, setChain] = useState("");
  const keyId = useId();
  const chainId = useId();

  const close = () => {
    setKey("");
    setChain("");
    // The observer would otherwise keep the settled mutation, key included.
    upload.reset();
    onClose();
  };

  const handleUpload = () => {
    settle(
      upload.mutateAsync({
        node,
        certificates: chain.trim(),
        ...(key.trim() !== "" ? { key: key.trim() } : {}),
        // Proxmox's own window always sends both.
        force: true,
        restart: true,
      }),
      {
        action: `Upload custom certificate — ${node}`,
        onSuccess: (answer) => {
          close();
          warnPin(node, answer);
        },
        // The key is gone from the form by then; the pin warning is not.
        onLateSuccess: (answer) => {
          warnPin(node, answer);
        },
        onError: () => undefined,
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{`Upload a custom certificate to ${node}`}</DialogTitle>
          <DialogDescription>
            {`${target?.replaces === true ? `This replaces the certificate ${node} serves now. ` : ""}${node} serves it in place of its own, and Proxmox reloads pveproxy, which serves its web UI and API, to use it. ${PIN_SENTENCE}`}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <Label htmlFor={keyId}>Private key</Label>
            <FromFile label="From file" onText={setKey} />
          </div>
          <Textarea
            id={keyId}
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
            }}
            className="h-28 font-mono text-xs"
            placeholder="-----BEGIN PRIVATE KEY-----"
            autoComplete="off"
            spellCheck={false}
          />
          <p className="text-xs text-muted-foreground">
            Leave empty to keep the key the node already holds, if it has one;
            Proxmox refuses a certificate without a key otherwise. It is sent to
            Proxmox only and never shown again.
          </p>
        </div>
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <Label htmlFor={chainId}>Certificate chain</Label>
            <FromFile label="From file" onText={setChain} />
          </div>
          <Textarea
            id={chainId}
            value={chain}
            onChange={(e) => {
              setChain(e.target.value);
            }}
            className="h-36 font-mono text-xs"
            placeholder="-----BEGIN CERTIFICATE-----"
            spellCheck={false}
          />
        </div>
        {upload.error !== null && (
          <p className="text-sm text-destructive">{upload.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={close}>
            Cancel
          </Button>
          <Button
            onClick={handleUpload}
            disabled={chain.trim() === "" || upload.isPending}
          >
            {upload.isPending ? "Uploading..." : "Upload certificate"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
