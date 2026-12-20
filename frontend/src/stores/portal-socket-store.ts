import { mintPortalSocketToken } from "@/features/portal/api/portal-socket";
import { createSocketStore } from "./websocket-store";

/**
 * The portal's live socket, /ws/portal: a customer's machine list and machine
 * pages, pushed (features/portal/lib/use-portal-channel.ts). PortalLayout opens it
 * and closes it. A 404 on the mint (the portal is off) is final, as a 403 is.
 */
export const usePortalSocketStore = createSocketStore({
  mintToken: () => mintPortalSocketToken(),
  path: "/ws/portal",
  finalStatuses: [403, 404],
  trackLiveness: true,
});
