import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import {
  renderOnAppClient,
  signIn,
  signOutForGood,
} from "@/test/save-outcome-kit";
import { fill, setupUser } from "@/test/user";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessACLSection } from "./AccessACLSection";

// The path and token fields of Add permission offer the cluster's own objects
// (the path list's content is perm-paths.test.ts's) and a token holding no
// Permissions.Modify is still offered Grant, with the delegation line.

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedList = vi.mocked(apiClient.list);
const mockedGet = vi.mocked(apiClient.get);
const mockedPut = vi.mocked(apiClient.put);

const CLUSTER = "cccccccc-0000-0000-0000-000000000009";
const BASE = `/api/v1/clusters/${CLUSTER}`;

const capabilities = (canModifyACL: boolean): AccessCapabilities => ({
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL,
  canModifyRealms: true,
});

beforeEach(() => {
  vi.resetAllMocks();
  signIn();
  mockedGet.mockResolvedValue({ pve_version: "9.2" });
  mockedPut.mockResolvedValue({});
  mockedList.mockImplementation((path: string) => {
    const rows: Record<string, unknown[]> = {
      [`${BASE}/access/roles`]: [{ roleid: "PVEAuditor", privs: "VM.Audit" }],
      [`${BASE}/access/users`]: [
        {
          userid: "alice@pve",
          tokens: [{ userid: "alice@pve", tokenid: "token01" }],
        },
      ],
      [`${BASE}/vms`]: [{ vmid: 100 }],
      [`${BASE}/nodes`]: [
        { name: "pve-01", pve_version: "pve-manager/9.2.30/abc" },
      ],
    };
    return Promise.resolve(rows[path] ?? []);
  });
});

afterEach(() => {
  signOutForGood();
});

describe("Add permission pickers", () => {
  it("offers the cluster's paths and tokens and grants to the chosen token", async () => {
    const user = setupUser();
    renderOnAppClient(
      <AccessACLSection
        clusterId={CLUSTER}
        capabilities={capabilities(true)}
      />,
    );
    await user.click(
      await screen.findByRole("button", { name: "Grant access" }),
    );
    const dialog = await screen.findByRole("dialog", { name: "Grant access" });

    await user.click(within(dialog).getByRole("combobox", { name: "Role" }));
    await user.click(await screen.findByRole("option", { name: "PVEAuditor" }));
    await user.click(
      within(dialog).getByRole("combobox", { name: "Subject type" }),
    );
    await user.click(await screen.findByRole("option", { name: "API token" }));

    const paths = dialog.querySelector("#acl-path-paths");
    await vi.waitFor(() => {
      expect(
        Array.from(paths?.querySelectorAll("option") ?? []).map((o) => o.value),
      ).toEqual(
        expect.arrayContaining(["/vms/100", "/nodes/pve-01/certificates"]),
      );
    });
    const tokens = dialog.querySelector("#acl-subject-tokens");
    await vi.waitFor(() => {
      expect(
        Array.from(tokens?.querySelectorAll("option") ?? []).map(
          (o) => o.value,
        ),
      ).toEqual(["alice@pve!token01"]);
    });

    fill(within(dialog).getByLabelText("Path"), "/vms/100");
    fill(within(dialog).getByLabelText("Token"), "alice@pve!token01");
    await user.click(within(dialog).getByRole("button", { name: "Grant" }));

    await vi.waitFor(() => {
      expect(mockedPut).toHaveBeenCalledWith(
        `${BASE}/access/acl`,
        expect.objectContaining({
          path: "/vms/100",
          roles: "PVEAuditor",
          tokens: "alice@pve!token01",
        }),
      );
    });
  });

  it("offers Grant without Permissions.Modify, saying what Proxmox delegates", async () => {
    renderOnAppClient(
      <AccessACLSection
        clusterId={CLUSTER}
        capabilities={capabilities(false)}
      />,
    );
    expect(
      await screen.findByRole("button", { name: "Grant access" }),
    ).toBeEnabled();
    expect(screen.getByText(/only where Proxmox delegates it/)).toBeVisible();
  });

  it("fixed to a path, lists only its entries and grants on it without Path or Propagate", async () => {
    const user = setupUser();
    const entry = (path: string, ugid: string) => ({
      path,
      type: "user",
      ugid,
      roleid: "PVEAuditor",
      propagate: true,
    });
    const listed = mockedList.getMockImplementation();
    mockedList.mockImplementation((path: string) =>
      path === `${BASE}/access/acl`
        ? Promise.resolve([
            entry("/vms/100", "alice@pve"),
            entry("/vms/1000", "bob@pve"),
          ])
        : (listed?.(path as Parameters<typeof apiClient.list>[0]) ??
          Promise.resolve([])),
    );
    renderOnAppClient(
      <AccessACLSection
        clusterId={CLUSTER}
        capabilities={capabilities(true)}
        fixedPath="/vms/100"
      />,
    );
    expect(await screen.findByText("alice@pve")).toBeVisible();
    expect(screen.queryByText("bob@pve")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Grant access" }));
    const dialog = await screen.findByRole("dialog", { name: "Grant access" });
    expect(within(dialog).queryByLabelText("Path")).toBeNull();
    expect(within(dialog).queryByLabelText(/Propagate/)).toBeNull();
    await user.click(within(dialog).getByRole("combobox", { name: "Role" }));
    await user.click(await screen.findByRole("option", { name: "PVEAuditor" }));
    await user.click(within(dialog).getByRole("combobox", { name: "User" }));
    await user.click(await screen.findByRole("option", { name: "alice@pve" }));
    await user.click(within(dialog).getByRole("button", { name: "Grant" }));

    await vi.waitFor(() => {
      expect(mockedPut).toHaveBeenCalledWith(`${BASE}/access/acl`, {
        path: "/vms/100",
        roles: "PVEAuditor",
        users: "alice@pve",
      });
    });
  });
});
