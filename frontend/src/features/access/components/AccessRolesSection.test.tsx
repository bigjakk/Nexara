import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessRolesSection } from "./AccessRolesSection";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

const capabilities: AccessCapabilities = {
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL: true,
  canModifyRealms: true,
};

describe("the Roles table", () => {
  // Proxmox's Roles view lists every role's privileges (dc/RoleView.js), and a
  // built-in role has no Edit here to show them in.
  it("lists a built-in role's privileges, the count as the cell's title", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([
      { roleid: "PVEAuditor", privs: "Sys.Audit,VM.Audit", special: true },
    ]);
    renderWithProviders(
      <AccessRolesSection
        clusterId="cccccccc-0000-0000-0000-000000000010"
        capabilities={capabilities}
      />,
      { client: createTestQueryClient(), router: false },
    );

    const cell = await screen.findByText("Sys.Audit VM.Audit");
    expect(cell).toHaveAttribute("title", "2 privileges");
  });
});
