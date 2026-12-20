import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessACLSection } from "./AccessACLSection";
import { AccessGroupsSection } from "./AccessGroupsSection";
import { AccessRealmsSection } from "./AccessRealmsSection";
import { AccessRolesSection } from "./AccessRolesSection";
import { AccessTFASection } from "./AccessTFASection";
import { AccessTokensSection } from "./AccessTokensSection";
import { AccessUsersSection } from "./AccessUsersSection";
import { PermissionsDialog } from "./PermissionsDialog";
import { RealmDetailsDialog } from "./RealmDetailsDialog";
import { SimpleRealmDialog } from "./realms/SimpleRealmDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000011";

beforeEach(() => {
  vi.resetAllMocks();
});

// Each draws its failed read through QueryStateNotice: the failure with a Retry
// that reads again, where a hand-built line offered none or a skeleton stayed.
describe.each([
  {
    name: "Permissions",
    dialog: (
      <PermissionsDialog clusterId={CLUSTER} id="alice@pve" onClose={vi.fn()} />
    ),
    failure: "Could not load the permissions.",
    read: { "/": { "Sys.Audit": 1 } },
    shown: "Sys.Audit",
  },
  {
    name: "Realm details",
    dialog: (
      <RealmDetailsDialog
        clusterId={CLUSTER}
        realm="realm01"
        onClose={vi.fn()}
      />
    ),
    failure: "Could not load the realm.",
    read: { realm: "realm01", type: "pve" },
    shown: "General",
  },
  {
    name: "Realm edit",
    dialog: (
      <SimpleRealmDialog
        clusterId={CLUSTER}
        realm="realm01"
        onClose={vi.fn()}
      />
    ),
    failure: "Could not load the realm.",
    read: { realm: "realm01", type: "pve" },
    shown: "Save",
  },
])("the $name dialog", ({ dialog, failure, read, shown }) => {
  it("says a failed read, and reads again on Retry", async () => {
    const user = setupUser();
    vi.mocked(apiClient.get)
      .mockRejectedValueOnce(new Error("socket hang up"))
      .mockResolvedValueOnce(read);
    renderWithProviders(dialog, {
      client: createTestQueryClient(),
      router: false,
    });
    const shownDialog = await screen.findByRole("dialog");

    expect(await within(shownDialog).findByText(failure)).toBeInTheDocument();
    await user.click(
      within(shownDialog).getByRole("button", { name: "Retry" }),
    );

    expect(await within(shownDialog).findByText(shown)).toBeInTheDocument();
    expect(apiClient.get).toHaveBeenCalledTimes(2);
  });
});

const capabilities: AccessCapabilities = {
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL: true,
  canModifyRealms: true,
};

// A list whose read failed says so, where it said there were none.
describe.each([
  {
    list: (
      <AccessUsersSection clusterId={CLUSTER} capabilities={capabilities} />
    ),
    failure: "Could not load the Proxmox users.",
    none: "No Proxmox users found.",
  },
  {
    list: (
      <AccessGroupsSection clusterId={CLUSTER} capabilities={capabilities} />
    ),
    failure: "Could not load the groups.",
    none: "No groups configured.",
  },
  {
    list: (
      <AccessRolesSection clusterId={CLUSTER} capabilities={capabilities} />
    ),
    failure: "Could not load the roles.",
    none: "No roles found.",
  },
  {
    list: <AccessACLSection clusterId={CLUSTER} capabilities={capabilities} />,
    failure: "Could not load the access control entries.",
    none: "No access control entries.",
  },
  {
    list: <AccessRealmsSection clusterId={CLUSTER} />,
    failure: "Could not load the realms.",
    none: "No realms found.",
  },
  {
    list: <AccessTFASection clusterId={CLUSTER} capabilities={capabilities} />,
    failure: "Could not load the second factors.",
    none: "No second factors are visible to Nexara's token.",
  },
  {
    list: (
      <AccessTokensSection clusterId={CLUSTER} capabilities={capabilities} />
    ),
    failure: "Could not load the API tokens.",
    none: "No API tokens on this cluster.",
  },
])("the list that would say $none", ({ list, failure, none }) => {
  it("says its read failed instead", async () => {
    vi.mocked(apiClient.list).mockRejectedValue(new Error("socket hang up"));
    vi.mocked(apiClient.get).mockRejectedValue(new Error("socket hang up"));
    renderWithProviders(list, {
      client: createTestQueryClient(),
      router: false,
    });

    expect(await screen.findByText(failure)).toBeInTheDocument();
    expect(screen.queryByText(none)).toBeNull();
  });
});

it("says an expanded group's members could not be read, not that it has none", async () => {
  const user = setupUser();
  vi.mocked(apiClient.list).mockResolvedValue([{ groupid: "operators" }]);
  vi.mocked(apiClient.get).mockRejectedValue(new Error("socket hang up"));
  renderWithProviders(
    <AccessGroupsSection clusterId={CLUSTER} capabilities={capabilities} />,
    { client: createTestQueryClient(), router: false },
  );

  await user.click(await screen.findByText("operators"));

  expect(
    await screen.findByText("Could not load the group's members."),
  ).toBeInTheDocument();
  expect(screen.queryByText("No members.")).toBeNull();
});
