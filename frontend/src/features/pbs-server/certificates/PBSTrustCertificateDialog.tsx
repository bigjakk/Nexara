import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { normalizeFingerprint } from "./lib/fingerprint";
import {
  usePBSPinnedCertificate,
  useTrustPBSCertificate,
} from "./api/pbs-certificate-queries";

interface PBSTrustCertificateDialogProps {
  pbsId: string;
  serverName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /**
   * The fingerprint PBS itself reported when the certificate was changed
   * through Nexara. Without one the operator compares by hand.
   */
  attested?: string;
}

/**
 * The explicit step that moves a server's pin to the certificate it serves now:
 * the live fingerprint, the pin it replaces, and where to compare. Nexara never
 * re-pins by itself. When PBS reported the fingerprint of a change made here and
 * the live one differs, something else answers at the address, so Trust is off.
 */
export function PBSTrustCertificateDialog({
  pbsId,
  serverName,
  open,
  onOpenChange,
  attested,
}: PBSTrustCertificateDialogProps) {
  const { t } = useTranslation("pbs-certificates");
  const pinned = usePBSPinnedCertificate(pbsId);
  const trust = useTrustPBSCertificate(pbsId);
  const settle = useSaveOutcome(open);
  const { refetch } = pinned;

  // The certificate may have changed again since the page read it.
  useEffect(() => {
    if (open) void refetch();
  }, [open, refetch]);

  // Nothing is judged from a read that is being replaced: the certificate may just have changed.
  const live = pinned.isFetching ? undefined : pinned.data?.live.fingerprint;
  // No pin, and the CAs vouch for it again: nothing to trust (the server would refuse).
  const caVouches =
    pinned.data?.pinned === false && pinned.data.live.ca_verified;
  const disagrees =
    attested !== undefined &&
    live !== undefined &&
    normalizeFingerprint(attested) !== normalizeFingerprint(live);

  const handleTrust = () => {
    if (live === undefined || pinned.data === undefined) return;
    settle(
      trust.mutateAsync({
        fingerprint: live,
        pinned_fingerprint: pinned.data.pinned_fingerprint,
      }),
      {
        action: t("trust.action", { name: serverName }),
        onSuccess: () => {
          onOpenChange(false);
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("trust.title")}</DialogTitle>
          <DialogDescription>
            {t(
              pinned.data?.pinned !== false
                ? "trust.description"
                : caVouches
                  ? "trust.nothingToTrust"
                  : "trust.descriptionUnpinned",
              { name: serverName },
            )}
          </DialogDescription>
        </DialogHeader>
        {pinned.isFetching || pinned.data === undefined ? (
          pinned.isError ? (
            <p className="text-sm text-destructive">{pinned.error.message}</p>
          ) : (
            <Skeleton className="h-24 w-full" />
          )
        ) : (
          <dl className="space-y-3 text-sm">
            <div>
              <dt className="text-muted-foreground">{t("trust.serving")}</dt>
              <dd className="font-mono text-[12.5px] break-all">
                {pinned.data.live.fingerprint}
              </dd>
            </div>
            <div>
              <dt className="text-muted-foreground">{t("trust.pinned")}</dt>
              <dd className="font-mono text-[12.5px] break-all">
                {pinned.data.pinned
                  ? pinned.data.pinned_fingerprint
                  : t("trust.noPin")}
              </dd>
            </div>
          </dl>
        )}
        <p className="text-sm text-muted-foreground">
          {attested === undefined
            ? t("trust.compareByHand")
            : disagrees
              ? t("trust.attestedDiffers", { fingerprint: attested })
              : t("trust.attestedMatches")}
        </p>
        <p className="text-sm text-muted-foreground">{t("trust.storages")}</p>
        {trust.error !== null && (
          <p className="text-sm text-destructive">{trust.error.message}</p>
        )}
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              onOpenChange(false);
            }}
          >
            {t("common:cancel")}
          </Button>
          <Button
            onClick={handleTrust}
            disabled={
              live === undefined || disagrees || caVouches || trust.isPending
            }
          >
            {trust.isPending ? t("trust.trusting") : t("trust.trust")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
