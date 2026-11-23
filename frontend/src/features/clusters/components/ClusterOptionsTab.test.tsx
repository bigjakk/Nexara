import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { ClusterOptionsTab } from "./ClusterOptionsTab";

const CLUSTER = "cccccccc-0000-0000-0000-000000000009";
const OPTIONS = `/api/v1/clusters/${CLUSTER}/options`;

// Proxmox returns next-id and crs parsed; a save that edits neither must not
// send them, or the keys the form does not own (unique, enforce, auto
// rebalance) are dropped.
describe("ClusterOptionsTab save", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it.each([
    [
      "an untouched next-id",
      { "next-id": { lower: 100, upper: 1000000, unique: 1 } },
      ["Email from", "ops@example.com"],
      { email_from: "ops@example.com" },
    ],
    [
      "an untouched crs",
      { crs: { ha: "static", "ha-auto-rebalance": 1 } },
      ["Email from", "ops@example.com"],
      { email_from: "ops@example.com" },
    ],
    [
      "an edited next-id keeps its unique",
      { "next-id": { lower: 100, upper: 1000000, unique: 1 } },
      ["Next VMID lower bound", "200"],
      { "next-id": "lower=200,upper=1000000,unique=1" },
    ],
  ])(
    "a save sends only what it edits: %s",
    async (_name, opts, [label, value], body) => {
      grantPermissions("manage:cluster");
      stubApi({
        [OPTIONS]: opts,
        [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
        [`/api/v1/clusters/${CLUSTER}/tags`]: {},
        [`/api/v1/clusters/${CLUSTER}/networks`]: [],
      });
      const user = setupUser();
      renderWithProviders(
        <ClusterOptionsTab
          clusterId={CLUSTER}
          pveVersion="pve-manager/9.2.1/x"
        />,
      );
      await user.click(await screen.findByRole("button", { name: "General" }));
      fill(await screen.findByLabelText(label as string), value as string);
      // The save bar is shown above and below the form.
      const [save] = screen.getAllByRole("button", { name: "Save changes" });
      if (!save) throw new Error("no Save changes button");
      await user.click(save);
      await screen.findAllByText("Datacenter options saved.");
      expect(bodiesOf("PUT", OPTIONS)).toEqual([body]);
    },
  );
});
