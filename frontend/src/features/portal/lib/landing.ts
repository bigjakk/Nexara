import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { PortalMe, User } from "@/types/api";

export const PORTAL_PATH = "/portal";

/** The admin shell's account pages and the portal's own copies of them. */
export const ACCOUNT_TWINS: Record<string, string> = {
  "/settings/profile": "/portal/account/profile",
  "/settings/security": "/portal/account/security",
};

/**
 * An account that holds no permission at all, and is not the legacy admin, has
 * nothing to do on the admin side: with the portal on, it lands in the portal.
 */
export function holdsNoPermission(
  user: Pick<User, "role"> | null,
  permissions: readonly string[],
): boolean {
  return user !== null && user.role !== "admin" && permissions.length === 0;
}

/** Whether `path` is the portal's own. */
export function isPortalPath(path: string): boolean {
  return path === PORTAL_PATH || path.startsWith(`${PORTAL_PATH}/`);
}

/**
 * Whether this account is sent to the portal: it holds no permission and the
 * portal is on. Any failure answers no, so with the portal off, or unreachable,
 * nothing changes.
 */
export async function shouldLandInPortal(
  user: Pick<User, "role">,
  permissions: readonly string[],
): Promise<boolean> {
  if (!holdsNoPermission(user, permissions)) return false;
  try {
    const me = await apiClient.get<PortalMe>(apiPath`/api/v1/portal/me`);
    return me.enabled && !me.staff;
  } catch {
    return false;
  }
}

/** Where a sign-in goes: the portal for its people, a portal deep link kept. */
export function landingPath(returnTo: string, inPortal: boolean): string {
  return inPortal && !isPortalPath(returnTo) ? PORTAL_PATH : returnTo;
}
