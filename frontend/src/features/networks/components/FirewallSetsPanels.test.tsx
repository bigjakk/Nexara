import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { FirewallAliasesPanel } from "./FirewallAliasesPanel";
import { FirewallIPSetsPanel } from "./FirewallIPSetsPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

beforeEach(() => {
  vi.mocked(apiClient.list).mockImplementation((path) =>
    Promise.resolve(
      path.endsWith("/aliases")
        ? [{ name: "alias01", cidr: "192.0.2.0/24", comment: "" }]
        : path.endsWith("/ipset")
          ? [{ name: "ipset01", comment: "" }]
          : [{ cidr: "192.0.2.10", nomatch: 0, comment: "" }],
    ),
  );
});

// A table keeps no empty Actions column for a user who may take none of its
// actions: the aliases, the IP sets and a set's entries.
it.each([
  [["view:network"], 0],
  [["view:network", "manage:network"], 3],
])("with %j shows %d Actions columns", async (permissions, columns) => {
  grantPermissions(...permissions);
  const user = userEvent.setup();
  renderWithProviders(
    <>
      <FirewallAliasesPanel scope={{ clusterId: "c1" }} />
      <FirewallIPSetsPanel scope={{ clusterId: "c1" }} />
    </>,
  );
  await screen.findByText("alias01");
  await user.click(await screen.findByText("ipset01"));
  await screen.findByText("192.0.2.10");
  expect(
    screen.queryAllByRole("columnheader", { name: "Actions" }),
  ).toHaveLength(columns);
});
