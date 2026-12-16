import { useEffect, useState } from "react";
import { useAuthStore } from "@/stores/auth-store";
import { holdsNoPermission, shouldLandInPortal } from "./landing";

/**
 * Where the signed-in account belongs. `pending` while the portal's answer is
 * out for an account that holds no permission (the page waits rather than
 * flash the admin side, for 10 s at most); `toPortal` once it says the portal is on.
 */
/** How long the page waits for the portal's answer before it lets the account through. */
export const LANDING_WAIT_MS = 10_000;

export function usePortalLanding(): { pending: boolean; toPortal: boolean } {
  const user = useAuthStore((s) => s.user);
  const permissions = useAuthStore((s) => s.permissions);
  const isAuthenticated = useAuthStore((s) => s.isAuthenticated);
  const [answer, setAnswer] = useState<{
    userId: string;
    toPortal: boolean;
  } | null>(null);

  const userId = user?.id ?? null;
  const noPermission = isAuthenticated && holdsNoPermission(user, permissions);

  useEffect(() => {
    if (!noPermission || user === null) return;
    let cancelled = false;
    // A portal check that never answers must not hold the page forever: after
    // the wait the account goes where it would have gone with no portal.
    const giveUp = setTimeout(() => {
      cancelled = true;
      setAnswer({ userId: user.id, toPortal: false });
    }, LANDING_WAIT_MS);
    void shouldLandInPortal(user, permissions).then((toPortal) => {
      clearTimeout(giveUp);
      if (!cancelled) setAnswer({ userId: user.id, toPortal });
    });
    return () => {
      cancelled = true;
      clearTimeout(giveUp);
    };
  }, [noPermission, user, permissions]);

  if (!noPermission) return { pending: false, toPortal: false };
  const answered = answer?.userId === userId;
  return { pending: !answered, toPortal: answered && answer.toPortal };
}
