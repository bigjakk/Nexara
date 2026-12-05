import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { SDNDryRunDialog } from "./SDNDryRunDialog";

const CLUSTER = "c1";
const API = `/api/v1/clusters/${CLUSTER}`;

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SDNDryRunDialog", () => {
  it("offers a node from 9.1.9 only, and shows both panes of the node picked", async () => {
    const api = stubApi({
      [API]: { id: CLUSTER, pve_version: "9.2" },
      [`${API}/nodes`]: listOf([
        { name: "pve-01", pve_version: "pve-manager/9.2.32/abc" },
        { name: "pve-02", pve_version: "pve-manager/9.1.8/abc" },
      ]),
      [`${API}/sdn/dry-run?node=pve-01`]: {
        "frr-diff": "+router bgp 65000",
      },
    });
    const user = setupUser();
    renderWithProviders(<SDNDryRunDialog clusterId={CLUSTER} />);
    await user.click(screen.getByRole("button", { name: "Dry-run" }));
    const dialog = await screen.findByRole("dialog");
    const old = await within(dialog).findByRole("option", {
      name: /pve-02/,
    });
    expect(old).toBeDisabled();

    await user.selectOptions(within(dialog).getByLabelText("Node"), "pve-01");
    expect(
      await within(dialog).findByText("+router bgp 65000"),
    ).toBeInTheDocument();
    // The interfaces file would not change: Proxmox left its key out.
    expect(within(dialog).getByText("No changes")).toBeInTheDocument();
    expect(api.sent).toContain(`GET ${API}/sdn/dry-run?node=pve-01`);
    expect(api.sent.join()).not.toContain("pve-02");
  });

  it("shows the server's sentence when the dry-run is refused", async () => {
    stubApi({
      [API]: { id: CLUSTER, pve_version: "9.2" },
      [`${API}/nodes`]: listOf([
        { name: "pve-01", pve_version: "pve-manager/9.2.32/abc" },
      ]),
      [`${API}/sdn/dry-run?node=pve-01`]: () =>
        Response.json(
          { error: "unprocessable", message: "Needs 9.1.9 on both nodes." },
          { status: 422 },
        ),
    });
    const user = setupUser();
    renderWithProviders(<SDNDryRunDialog clusterId={CLUSTER} />);
    await user.click(screen.getByRole("button", { name: "Dry-run" }));
    const dialog = await screen.findByRole("dialog");
    await within(dialog).findByRole("option", { name: "pve-01" });
    await user.selectOptions(within(dialog).getByLabelText("Node"), "pve-01");
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Needs 9.1.9 on both nodes.",
    );
  });
});
