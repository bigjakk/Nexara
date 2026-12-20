import { usePermissions } from "@/hooks/usePermissions";
import { useAuthStore } from "@/stores/auth-store";
import { useTwoFactorTipStore } from "@/stores/two-factor-tip-store";
import { useTOTPStatus } from "../api/totp-queries";

/**
 * Whether to recommend two-factor authentication to the signed-in account: one
 * with admin-level permissions (isAdmin: it can manage users and roles
 * install-wide) and no second factor, until it dismisses the recommendation in this browser. Quiet
 * by the operator's choice: a note on its Security page and a dot on the user
 * menu's Security entry, never a banner and never a block.
 */
export function useTwoFactorRecommendation(): {
  recommended: boolean;
  dismiss: () => void;
} {
  const { isAdmin } = usePermissions();
  const userId = useAuthStore((s) => s.user?.id);
  const dismissed = useTwoFactorTipStore(
    (s) => userId !== undefined && s.dismissed.includes(userId),
  );
  const dismissFor = useTwoFactorTipStore((s) => s.dismiss);
  const asked = isAdmin && userId !== undefined && !dismissed;
  const { data: status } = useTOTPStatus({ enabled: asked });
  return {
    recommended: asked && status?.enabled === false,
    dismiss: () => {
      if (userId !== undefined) dismissFor(userId);
    },
  };
}
