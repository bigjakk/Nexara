import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSPermissionsPanel } from "./components/PBSPermissionsPanel";
import { affectsPath } from "./lib/acl-paths";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const ENTRIES = [
  { path: "/", ugid: "alice@pbs", ugid_type: "user", roleid: "Audit", propagate: true },
  { path: "/datastore/datastore01", ugid: "bob@pbs", ugid_type: "user", roleid: "DatastoreAudit", propagate: true },
  { path: "/datastore/datastore02", ugid: "bob@pbs", ugid_type: "user", roleid: "DatastoreAdmin", propagate: true },
];

function mount(aclPath?: string) {
  grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.includes("/access/acl")) return Promise.resolve(ENTRIES);
    if (p.includes("/access/roles"))
      return Promise.resolve([{ roleid: "DatastoreAudit", privs: [] }]);
    if (p.includes("/access/users"))
      return Promise.resolve([
        { userid: "bob@pbs", tokens: [{ tokenid: "bob@pbs!token01" }] },
      ]);
    return Promise.resolve([]);
  });
  vi.mocked(apiClient.put).mockResolvedValue({ status: "updated" });
  renderWithProviders(<PBSPermissionsPanel pbsId="p1" aclPath={aclPath} />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("affectsPath", () => {
  // PBS's own Permissions view for a datastore (ACLView.js filterFn).
  it.each([
    ["/", "/datastore/a", true],
    ["/datastore/a", "/datastore/a", true],
    ["/datastore/a/ns", "/datastore/a", true],
    ["/datastore", "/datastore/a", true],
    ["/datastore/b", "/datastore/a", false],
    ["/system", "/datastore/a", false],
    ["/datastore/ab", "/datastore/a", false],
  ])("%s for %s is %s", (entry, acl, want) => {
    expect(affectsPath(entry, acl)).toBe(want);
  });
});

describe("PBSPermissionsPanel", () => {
  it("adds an API token permission with path, auth id, role and propagate", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", { name: "API token permission" }),
    );
    await screen.findByRole("option", { name: "bob@pbs!token01" });
    await user.selectOptions(screen.getByLabelText("Role"), "DatastoreAudit");
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/acl",
        {
          path: "/",
          role: "DatastoreAudit",
          "auth-id": "bob@pbs!token01",
          propagate: true,
        },
      );
    });
  });

  it("lists only the entries that can affect a datastore's path", async () => {
    mount("/datastore/datastore01");

    expect(await screen.findByText("DatastoreAudit")).toBeInTheDocument();
    expect(screen.getByText("Audit")).toBeInTheDocument();
    expect(screen.queryByText("DatastoreAdmin")).toBeNull();
  });
});
