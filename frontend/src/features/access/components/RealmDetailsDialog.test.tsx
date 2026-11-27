import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { AccessRealmsSection } from "./AccessRealmsSection";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000009";
// What the server never sends, as if it did: the dialog renders only the keys
// it knows, so a stray secret would still not reach the page.
const PROBE = "PROBE-REALM-SECRET-NOT-A-REAL-VALUE";

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue([
    { realm: "realm01", type: "ldap" },
  ]);
  vi.mocked(apiClient.get).mockResolvedValue({
    realm: "realm01",
    type: "ldap",
    server1: "192.0.2.10",
    base_dn: "dc=example,dc=com",
    bind_dn: "cn=bind01,dc=example,dc=com",
    "sync-defaults-options": "remove-vanished=acl;entry,scope=users",
    tfa: "yubico",
    tfa_options: { id: "yubico01", key: PROBE },
    "client-key": PROBE,
    password: PROBE,
  });
});

describe("a realm's Details", () => {
  it("shows its settings with Proxmox's labels and none of its secrets", async () => {
    const user = setupUser();
    renderWithProviders(<AccessRealmsSection clusterId={CLUSTER} />, {
      client: createTestQueryClient(),
      router: false,
    });

    await user.click(
      await screen.findByRole("button", { name: "Details of realm01" }),
    );
    const dialog = await screen.findByRole("dialog", { name: "Realm realm01" });
    const row = (label: string) =>
      within(dialog).getByText(label, { selector: "dt" }).parentElement;

    expect(await within(dialog).findByText("LDAP Server")).toBeInTheDocument();
    expect(row("Bind User")).toHaveTextContent("cn=bind01,dc=example,dc=com");
    expect(row("Bind Password")).toHaveTextContent(
      "Kept by Proxmox; not shown.",
    );
    expect(row("Yubico API Id")).toHaveTextContent("yubico01");
    expect(row("Yubico API Key")).toHaveTextContent(
      "Kept by Proxmox; not shown.",
    );
    expect(row("Scope")).toHaveTextContent("Users");
    expect(row("Remove Vanished Options")).toHaveTextContent("ACL, Entry");
    expect(dialog).not.toHaveTextContent(PROBE);
    expect(vi.mocked(apiClient.get)).toHaveBeenCalledWith(
      `/api/v1/clusters/${CLUSTER}/access/domains/realm01`,
    );
  });
});
