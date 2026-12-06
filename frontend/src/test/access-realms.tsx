import { vi } from "vitest";
import { screen } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { AccessRealmsSection } from "@/features/access/components/AccessRealmsSection";

/** The cluster the realm tests open, and a realm's path under it. */
export const REALM_CLUSTER = "cccccccc-0000-0000-0000-000000000009";
export const realmPath = (realm = "") =>
  realm === ""
    ? apiPath`/api/v1/clusters/${REALM_CLUSTER}/access/domains`
    : apiPath`/api/v1/clusters/${REALM_CLUSTER}/access/domains/${realm}`;

/**
 * Stands the realm list and one realm's read in the mocked api-client, holding
 * Realm.Allocate and manage:access. Any other read is that realm's too.
 */
export function mockRealms(
  detail: Record<string, unknown>,
  list: { realm: string; type: string }[] = [],
) {
  grantPermissions("view:access", "manage:access");
  vi.mocked(apiClient.list).mockResolvedValue([
    { realm: String(detail["realm"]), type: String(detail["type"]) },
    ...list,
  ]);
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/access/permissions")
        ? { "/access/realm": { "Realm.Allocate": true } }
        : detail,
    ),
  );
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  vi.mocked(apiClient.post).mockResolvedValue({ status: "ok" });
}

/** Renders the Realms grid and returns the user. */
export async function renderRealms() {
  const user = setupUser();
  renderWithProviders(<AccessRealmsSection clusterId={REALM_CLUSTER} />, {
    router: false,
  });
  await screen.findByRole("table");
  return user;
}
