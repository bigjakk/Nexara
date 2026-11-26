import { describe, it, expect, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { FirewallRuleDialog } from "./FirewallRuleDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const DIGEST = "0123456789abcdef0123456789abcdef01234567";

describe("FirewallRuleDialog", () => {
  // pve-firewall names a group rule's security group in `action`, and a new
  // rule starts disabled, as in Proxmox's editor.
  it("inserts the security group chosen, unticked, as a group rule", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([
      { group: "webservers" },
      { group: "dbservers" },
    ]);
    vi.mocked(apiClient.post).mockResolvedValue({ status: "ok" });
    const user = userEvent.setup();
    renderWithProviders(
      <FirewallRuleDialog
        target={{ ruleSet: "cluster", clusterId: "c1", id: "" }}
        state={{ mode: "create", group: true }}
        onClose={() => undefined}
      />,
    );

    await user.click(screen.getByRole("combobox", { name: "Security group" }));
    await user.click(await screen.findByRole("option", { name: "dbservers" }));
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/firewall/rules",
        { type: "group", action: "dbservers", enable: 0 },
      );
    });
  });

  // An edit sends only what changed, with the list's digest, and a cleared
  // field as "" for the server to send Proxmox as delete (ea505681).
  it("saves an edit as only the fields changed, a cleared one empty, with the digest", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([]);
    vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
    const user = userEvent.setup();
    renderWithProviders(
      <FirewallRuleDialog
        target={{ ruleSet: "cluster", clusterId: "c1", id: "" }}
        state={{
          mode: "edit",
          rule: {
            pos: 2,
            type: "in",
            action: "ACCEPT",
            source: "192.0.2.10",
            proto: "tcp",
            dport: "22",
            enable: 1,
            digest: DIGEST,
          },
        }}
        onClose={() => undefined}
      />,
    );

    await user.clear(screen.getByLabelText("Source"));
    await user.type(screen.getByLabelText("Comment"), "web");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/firewall/rules/2",
        { source: "", comment: "web", digest: DIGEST },
      );
    });
  });
});
