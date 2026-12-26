import { useState, useEffect } from "react";
import { Trans, useTranslation } from "react-i18next";
import { toast } from "sonner";
import { useUpdateCluster } from "@/features/dashboard/api/dashboard-queries";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  ShieldAlert,
  ShieldCheck,
  RefreshCw,
  AlertTriangle,
} from "lucide-react";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pinToStore } from "@/lib/certificate-pin";
import {
  privateAddressWarningFromError,
  type PrivateAddressWarning as PrivateAddressDetails,
} from "@/lib/private-address";
import { PrivateAddressWarning } from "@/components/PrivateAddressWarning";
import { ConfirmRequiredWarning } from "@/components/ConfirmRequiredWarning";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";
import { useSSHConfigured } from "@/features/rolling-updates/api/rolling-update-queries";

/** The backend's code for the SSH trust reset (clusters.go). */
const SSH_TRUST_RESET = "ssh_trust_reset_confirm_required";
import type { ClusterResponse, UpdateClusterResponse } from "@/types/api";

interface FingerprintResponse {
  fingerprint: string;
  self_signed: boolean;
}

interface EditClusterDialogProps {
  cluster: ClusterResponse;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function EditClusterDialog({
  cluster,
  open,
  onOpenChange,
}: EditClusterDialogProps) {
  const [name, setName] = useState(cluster.name);
  const [apiUrl, setApiUrl] = useState(cluster.api_url);
  const [tokenId, setTokenId] = useState(cluster.token_id);
  const [tokenSecret, setTokenSecret] = useState("");

  // Fingerprint state
  const [fingerprint, setFingerprint] = useState<FingerprintResponse | null>(
    null,
  );
  const [fingerprintAccepted, setFingerprintAccepted] = useState(false);
  const [fetchingFingerprint, setFetchingFingerprint] = useState(false);
  const [fingerprintError, setFingerprintError] = useState<string | null>(null);

  // SSRF policy gate.
  const [privateWarning, setPrivateWarning] =
    useState<PrivateAddressDetails | null>(null);
  const [privateWarningSource, setPrivateWarningSource] = useState<
    "fetch" | "update" | null
  >(null);
  const [allowPrivate, setAllowPrivate] = useState(false);

  // Fetching the certificate takes manage:cluster, manage:pbs or manage:veeam
  // INSTALL-WIDE (it is step 1 of the add flows); the save takes manage:cluster
  // on this cluster, so a cluster-scoped editor saves without re-fetching.
  const { hasGlobalPermission } = usePermissions();
  const canFetchFingerprint =
    hasGlobalPermission("manage", "cluster") ||
    hasGlobalPermission("manage", "pbs") ||
    hasGlobalPermission("manage", "veeam");

  const updateMutation = useUpdateCluster();
  const { t } = useTranslation("clusters");
  // The save went through, but Nexara could not reach the cluster with what
  // was saved. The dialog closes on a save, so this outlives it in a toast.
  const warnUnreachable = ({
    connectivity,
  }: Partial<UpdateClusterResponse>) => {
    if (connectivity === undefined || connectivity.reachable) return;
    toast.warning(
      t("savedButUnreachable", {
        name: cluster.name,
        message: connectivity.message,
      }),
    );
  };

  // The hook opts out of the global error toast, because the open dialog shows
  // its failure itself; the save settles through its promise, so that one that
  // settles after the dialog has gone is toasted instead of lost (see
  // useSaveOutcome). Every caller mounts this only while it is open, so each
  // dialog is one instance, and the clusters page keys it on the cluster. What
  // tells the dialogs of one instance apart is which cluster it is open for, or
  // none: that is for one that stays mounted, which is what the reset() calls
  // below allow for, and for a parent that gives it another cluster without a
  // key. Closing it and opening it again is a different dialog, and so is
  // another cluster's, and a save left behind by the first is not the second's.
  //
  // That decides where the outcome of a save goes — to this dialog, or to a
  // toast — and whether it closes the parent's. It does not protect the dialog's
  // own state: given another cluster without a key, the dialog still shows the
  // first one's typed form (it is seeded once, from its props) and the error of
  // the first one's save (it reads that from the mutation it keeps). The
  // parent's key is what protects that.
  const settle = useSaveOutcome(open ? cluster.id : null);

  // The stored token secret is only ever sent to the address it was saved for,
  // so moving the address means re-entering it. The backend refuses the
  // combination outright (ClusterHandler.Update, which dials the new address
  // with the stored secret if it gets that far); this makes the field required
  // before the request is worth sending, and says why.
  const addressChanged = apiUrl !== cluster.api_url;
  // So does a new pin, or none: the stored secret was saved for the
  // certificate too.
  const pin = pinToStore(fingerprint);
  const pinChanged =
    fingerprint != null &&
    fingerprintAccepted &&
    pin !== cluster.tls_fingerprint;

  // Moving the address resets the cluster's SSH trust anchor server-side: node
  // addresses are learned from this API, so a stored SSH credential and its
  // pinned host keys no longer describe the machines Nexara would reach.
  //
  // The server refuses with a 422 until the reset is acknowledged, and THAT is
  // what drives the confirmation below — not this query, which a caller
  // holding only manage:cluster may be refused; driving the prompt from it
  // would leave that caller unable to change the address at all. It is used
  // only for the advance notice, and asks only whether a credential is set:
  // nothing of the stored credential reaches this dialog.
  const { configured: sshConfigured } = useSSHConfigured(cluster.id);
  const sshResetForeseen = addressChanged && sshConfigured;

  // The server's refusal, once it arrives. Re-submitting with the
  // acknowledgement is the only way past it, for every caller.
  const [sshResetConfirm, setSshResetConfirm] =
    useState<ConfirmRequired | null>(null);

  // Radix only calls the Dialog's onOpenChange for its OWN close affordances
  // (Escape, overlay, the built-in X). The footer Cancel calls onOpenChange
  // directly, so the reset has to key on `open` instead — otherwise a typed
  // token secret, an open confirm and an accepted fingerprint all survive a
  // cancel into the next time the dialog is opened.
  useEffect(() => {
    if (!open) {
      resetFingerprintState();
      updateMutation.reset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  function resetFingerprintState() {
    setFingerprint(null);
    setFingerprintAccepted(false);
    setFetchingFingerprint(false);
    setFingerprintError(null);
    setPrivateWarning(null);
    setPrivateWarningSource(null);
    setAllowPrivate(false);
    setSshResetConfirm(null);
  }

  async function fetchFingerprint(allow: boolean) {
    setFingerprintError(null);
    setPrivateWarning(null);
    setPrivateWarningSource(null);
    setFetchingFingerprint(true);
    try {
      const resp = await apiClient.post<FingerprintResponse>(
        apiPath`/api/v1/clusters/fetch-fingerprint`,
        { api_url: apiUrl, allow_private_address: allow },
      );
      setFingerprint(resp);
      setFingerprintAccepted(!resp.self_signed);
    } catch (err) {
      const warn = privateAddressWarningFromError(err);
      if (warn != null) {
        setPrivateWarning(warn);
        setPrivateWarningSource("fetch");
      } else {
        setFingerprintError(
          err instanceof Error
            ? err.message
            : t("editClusterDialog.fetchCertificateFailed"),
        );
      }
    } finally {
      setFetchingFingerprint(false);
    }
  }

  function handleFetchFingerprint() {
    void fetchFingerprint(allowPrivate);
  }

  function handleConfirmPrivate() {
    setAllowPrivate(true);
    if (privateWarningSource === "update") {
      submitUpdate(true, sshResetConfirm != null);
    } else {
      void fetchFingerprint(true);
    }
  }

  function handleSubmit(e: React.SyntheticEvent<HTMLFormElement>) {
    e.preventDefault();
    submitUpdate(allowPrivate, false);
  }

  function submitUpdate(allow: boolean, acknowledgeSSHTrustReset: boolean) {
    const body: {
      name?: string;
      api_url?: string;
      token_id?: string;
      token_secret?: string;
      tls_fingerprint?: string;
      allow_private_address?: boolean;
      acknowledge_ssh_trust_reset?: boolean;
    } = {};
    if (name !== cluster.name) body.name = name;
    if (apiUrl !== cluster.api_url) body.api_url = apiUrl;
    if (tokenId !== cluster.token_id) body.token_id = tokenId;
    if (tokenSecret) body.token_secret = tokenSecret;
    if (pinChanged) body.tls_fingerprint = pin;
    if (allow) {
      body.allow_private_address = true;
    }
    // Only ever sent after the operator has confirmed the server's refusal.
    // Attaching it pre-emptively would make the gate decorative.
    if (acknowledgeSSHTrustReset) {
      body.acknowledge_ssh_trust_reset = true;
    }

    if (Object.keys(body).length === 0) {
      onOpenChange(false);
      return;
    }

    setPrivateWarning(null);
    setPrivateWarningSource(null);
    if (!acknowledgeSSHTrustReset) {
      setSshResetConfirm(null);
    }

    settle(updateMutation.mutateAsync({ id: cluster.id, body }), {
      // Named: it can land on another page, or over another cluster's open
      // dialog.
      action: t("editClusterDialog.savingAction", { name: cluster.name }),
      // Not once the dialog is gone: onOpenChange(false) would close whichever
      // dialog the parent has opened in this one's place.
      onSuccess: (result) => {
        warnUnreachable(result);
        onOpenChange(false);
        resetFingerprintState();
      },
      onLateSuccess: warnUnreachable,
      onError: (err) => {
        const warn = privateAddressWarningFromError(err);
        if (warn != null) {
          setPrivateWarning(warn);
          setPrivateWarningSource("update");
          return;
        }
        // The dialog only ever edits this one cluster, so the target is
        // fixed and a late-settling mutation cannot land on another.
        const confirm = confirmRequiredFromError(
          err,
          [SSH_TRUST_RESET],
          cluster.id,
        );
        if (confirm != null) {
          setSshResetConfirm(confirm);
          return;
        }
        // Anything else must reach the banner below, which is gated on this
        // being null. Leaving a stale confirm mounted hides the failure —
        // and on the acknowledged re-submit that failure can be a 500 AFTER
        // the SSH credential was already deleted, which is the one outcome
        // the operator most needs told about.
        setSshResetConfirm(null);
      },
    });
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        onOpenChange(nextOpen);
        if (!nextOpen) {
          resetFingerprintState();
          updateMutation.reset();
        }
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("editCluster")}</DialogTitle>
          <DialogDescription>
            {t("editClusterDesc", { name: cluster.name })}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="edit-name">{t("common:name")}</Label>
            <Input
              id="edit-name"
              value={name}
              onChange={(e) => {
                setName(e.target.value);
              }}
              required
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="edit-url">{t("apiUrl")}</Label>
            <Input
              id="edit-url"
              value={apiUrl}
              onChange={(e) => {
                setApiUrl(e.target.value);
                // What was read, and accepted, was another address's.
                setFingerprint(null);
                setFingerprintAccepted(false);
              }}
              disabled={fetchingFingerprint}
              required
            />
            {addressChanged && (
              <p className="text-xs text-muted-foreground">
                {t("editClusterDialog.addressMoved")}
              </p>
            )}
          </div>

          {sshResetForeseen && sshResetConfirm == null && (
            <div className="rounded-lg bg-amber-500/10 p-3">
              <div className="flex items-start gap-2">
                <AlertTriangle className="h-4 w-4 mt-0.5 text-amber-600 dark:text-amber-500 shrink-0" />
                <div className="space-y-1">
                  <p className="text-sm font-medium text-amber-700 dark:text-amber-400">
                    {t("editClusterDialog.sshClearedTitle")}
                  </p>
                  <p className="text-sm text-muted-foreground">
                    {t("editClusterDialog.sshClearedNotice")}
                  </p>
                </div>
              </div>
            </div>
          )}
          <div className="space-y-2">
            <Label htmlFor="edit-token">{t("tokenId")}</Label>
            <Input
              id="edit-token"
              value={tokenId}
              onChange={(e) => {
                setTokenId(e.target.value);
              }}
              required
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="edit-secret">
              {addressChanged
                ? t("editClusterDialog.tokenSecretRequired")
                : pinChanged
                  ? t("editClusterDialog.tokenSecretRequiredPin")
                  : t("tokenSecret")}
            </Label>
            <Input
              id="edit-secret"
              type="password"
              value={tokenSecret}
              onChange={(e) => {
                setTokenSecret(e.target.value);
              }}
              placeholder={
                addressChanged
                  ? t("editClusterDialog.tokenSecretReenter")
                  : pinChanged
                    ? t("editClusterDialog.tokenSecretReenterPin")
                    : t("tokenSecretPlaceholder")
              }
              required={addressChanged || pinChanged}
            />
          </div>

          {/* TLS Certificate Section */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <Label>{t("editClusterDialog.tlsCertificate")}</Label>
              {canFetchFingerprint && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={handleFetchFingerprint}
                  disabled={fetchingFingerprint || !apiUrl}
                >
                  <RefreshCw
                    className={`mr-1.5 h-3.5 w-3.5 ${fetchingFingerprint ? "animate-spin" : ""}`}
                  />
                  {fetchingFingerprint
                    ? t("editClusterDialog.fetching")
                    : t("editClusterDialog.refetchCertificate")}
                </Button>
              )}
            </div>

            {/* The server points here to re-fetch a changed certificate; say
                what it takes rather than leave the section empty. */}
            {!canFetchFingerprint && (
              <p className="text-[12.5px] text-muted-foreground">
                {t("editClusterDialog.refetchNeedsGlobal")}
              </p>
            )}

            {cluster.tls_fingerprint && !fingerprint && (
              <div className="rounded-md bg-muted p-3">
                <p className="text-xs text-muted-foreground mb-1">
                  {t("editClusterDialog.currentFingerprint")}
                </p>
                <code className="text-xs font-mono break-all select-all">
                  {cluster.tls_fingerprint}
                </code>
              </div>
            )}

            {fingerprintError != null && (
              <p className="text-sm text-destructive">{fingerprintError}</p>
            )}

            {fingerprint != null && (
              <>
                {fingerprint.self_signed ? (
                  <div className="rounded-lg bg-amber-500/10 p-4 space-y-3">
                    <div className="flex items-center gap-2 text-amber-700 dark:text-amber-400">
                      <ShieldAlert className="h-5 w-5 shrink-0" />
                      <span className="font-medium">
                        {t("editClusterDialog.selfSignedCertificate")}
                      </span>
                    </div>
                    <p className="text-sm text-muted-foreground">
                      <Trans
                        t={t}
                        i18nKey="editClusterDialog.selfSignedDescription"
                        values={{ url: apiUrl }}
                        components={{ url: <strong /> }}
                      />
                    </p>
                    <div className="rounded-md bg-muted p-3">
                      <p className="text-xs text-muted-foreground mb-1">
                        {t("editClusterDialog.newFingerprint")}
                      </p>
                      <code className="text-xs font-mono break-all select-all">
                        {fingerprint.fingerprint}
                      </code>
                    </div>
                    {cluster.tls_fingerprint &&
                      fingerprint.fingerprint !== cluster.tls_fingerprint && (
                        <div className="rounded-md bg-amber-500/15 p-2">
                          <p className="text-xs font-medium text-amber-700 dark:text-amber-400">
                            {t("editClusterDialog.fingerprintChanged")}
                          </p>
                        </div>
                      )}
                    <div className="flex items-center gap-2">
                      <Checkbox
                        id="accept-fingerprint"
                        checked={fingerprintAccepted}
                        onCheckedChange={(checked) => {
                          setFingerprintAccepted(Boolean(checked));
                        }}
                      />
                      <Label htmlFor="accept-fingerprint" className="text-sm">
                        {t("editClusterDialog.acceptFingerprint")}
                      </Label>
                    </div>
                  </div>
                ) : (
                  // Nothing to decide here, so it is said quietly.
                  <div className="panel rounded-lg p-4">
                    <div className="flex items-center gap-2">
                      <ShieldCheck className="h-5 w-5 shrink-0 text-emerald-500" />
                      <span className="font-medium">
                        {t("editClusterDialog.trustedCertificate")}
                      </span>
                    </div>
                    <p className="text-sm text-muted-foreground mt-1">
                      <Trans
                        t={t}
                        i18nKey="editClusterDialog.trustedDescription"
                        values={{ url: apiUrl }}
                        components={{ url: <strong /> }}
                      />
                    </p>
                    {cluster.tls_fingerprint !== "" && (
                      <p className="text-sm text-muted-foreground mt-2">
                        {t("editClusterDialog.pinRemovedOnSave")}
                      </p>
                    )}
                  </div>
                )}
              </>
            )}
          </div>

          {sshResetConfirm != null && sshResetConfirm.target === cluster.id && (
            <ConfirmRequiredWarning
              title={t("editClusterDialog.sshClearedTitle")}
              message={sshResetConfirm.message}
              confirmLabel={t("editClusterDialog.clearSSHTrustAndSave")}
              onConfirm={() => {
                submitUpdate(allowPrivate, true);
              }}
              onCancel={() => {
                setSshResetConfirm(null);
              }}
              pending={updateMutation.isPending}
            />
          )}

          {privateWarning != null && (
            <PrivateAddressWarning
              ip={privateWarning.ip}
              url={apiUrl}
              onConfirm={handleConfirmPrivate}
              onCancel={() => {
                setPrivateWarning(null);
                setPrivateWarningSource(null);
              }}
              pending={updateMutation.isPending || fetchingFingerprint}
            />
          )}

          {privateWarning == null &&
            sshResetConfirm == null &&
            updateMutation.isError && (
              <p className="text-sm text-destructive">
                {updateMutation.error instanceof Error
                  ? updateMutation.error.message
                  : t("editClusterDialog.updateFailed")}
              </p>
            )}

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                onOpenChange(false);
              }}
            >
              {t("common:cancel")}
            </Button>
            <Button
              type="submit"
              disabled={
                updateMutation.isPending ||
                (fingerprint != null &&
                  fingerprint.self_signed &&
                  !fingerprintAccepted)
              }
            >
              {updateMutation.isPending ? t("saving") : t("common:save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
