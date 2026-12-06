import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";

/** The code of the server's refusal of a weaker connection (confirm_gate.go). */
const INSECURE_TRANSPORT = "insecure_ldap_transport_confirm_required";

/**
 * How a realm dialog sends its save and answers what comes back: a second
 * request while one is out is dropped, a 409 is the realm file having moved, a
 * 422 is the weaker-connection confirm (the save is sent again with the
 * acknowledgement), anything else is the dialog's error line.
 */
export function useRealmSave(
  action: string,
  realm: string | null,
  onClose: () => void,
) {
  const { t } = useTranslation("access");
  const settle = useSaveOutcome();
  const sending = useRef(false);
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const [transport, setTransport] = useState<ConfirmRequired | null>(null);

  const run = (send: () => Promise<unknown>) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    setStale(false);
    setTransport(null);
    const sent = send();
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action,
      onSuccess: onClose,
      onError: (err) => {
        const weaker = confirmRequiredFromError(
          err,
          [INSECURE_TRANSPORT],
          realm,
        );
        if (weaker !== null) setTransport(weaker);
        else if (err instanceof ApiClientError && err.status === 409)
          setStale(true);
        else setError(describeError(err) || t("realms.form.saveFailed"));
      },
    });
  };
  return { run, error, stale, transport };
}
