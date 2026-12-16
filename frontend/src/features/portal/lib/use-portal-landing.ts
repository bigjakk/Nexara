import { useEffect, useState } from "react";
import { useAuthStore } from "@/stores/auth-store";
import { holdsNoPermission, shouldLandInPortal } from "./landing";

/**
 * Where the signed-in account belongs. `pending` while the portal's answer is
 * out for an account that holds no permission (the page waits rather than
 * flash the admin side); `toPortal` once it says the portal is on.
 */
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
    void shouldLandInPortal(user, permissions).then((toPortal) => {
      if (!cancelled) setAnswer({ userId: user.id, toPortal });
    });
    return () => {
      cancelled = true;
    };
  }, [noPermission, user, permissions]);

  if (!noPermission) return { pending: false, toPortal: false };
  const answered = answer?.userId === userId;
  return { pending: !answered, toPortal: answered && answer.toPortal };
}
