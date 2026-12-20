import { useTranslation } from "react-i18next";
import { describeError } from "@/lib/api-error";
import {
  privateAddressWarningFromError,
  type PrivateAddressWarning,
} from "@/lib/private-address";
import {
  useCheckPBSServer,
  type PBSCheckRequest,
} from "../api/pbs-server-queries";
import { checkProblems } from "../lib/check-problems";

export interface PBSCheckOutcome {
  /** What is wrong, empty when the server is fine. */
  problems: string[];
  /** The address is private: the dialog's own confirm, not a problem. */
  privateWarning: PrivateAddressWarning | null;
}

/**
 * Runs the registration check for the Add and Edit dialogs. It never throws:
 * a check that could not run is a problem line, since saving without one must
 * stay possible (a PBS down for maintenance can still be registered).
 */
export function usePBSRegistrationCheck() {
  const { t } = useTranslation("pbs-server");
  const mutation = useCheckPBSServer();
  async function check(body: PBSCheckRequest): Promise<PBSCheckOutcome> {
    try {
      const probe = await mutation.mutateAsync(body);
      return { problems: checkProblems(probe, t), privateWarning: null };
    } catch (err) {
      const warn = privateAddressWarningFromError(err);
      if (warn != null) return { problems: [], privateWarning: warn };
      return {
        problems: [t("check.failed", { error: describeError(err) })],
        privateWarning: null,
      };
    }
  }
  return { check, checking: mutation.isPending };
}
