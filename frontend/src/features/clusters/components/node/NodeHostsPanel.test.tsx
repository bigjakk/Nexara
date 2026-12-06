import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { NodeHostsPanel } from "./NodeHostsPanel";

afterEach(() => {
  vi.unstubAllGlobals();
});

const URL_HOSTS = "/api/v1/clusters/c1/nodes/pve-01/hosts";
const READ = { data: "127.0.0.1 localhost\n", digest: "d1" };

function render(canEdit: boolean) {
  renderWithProviders(
    <NodeHostsPanel
      clusterId="c1"
      nodeName="pve-01"
      online
      canEdit={canEdit}
    />,
  );
}

// Save sends the whole file with the digest it was read with. A stale 409 shows
// Proxmox's sentence and keeps the draft through the re-read (which brings a NEW
// digest); Revert then takes the new read. A member's line gets a warning.
it("keeps the draft after a stale 409, and Revert takes the new read", async () => {
  let reads = 0;
  const NEW = { data: "127.0.0.1 localhost\n192.0.2.9 other\n", digest: "d2" };
  const stub = stubApi(
    {
      [URL_HOSTS]: () =>
        new Response(JSON.stringify(reads++ === 0 ? READ : NEW), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      "/api/v1/clusters/c1/nodes": listOf([{ name: "pve-01" }]),
    },
    {
      [`PUT ${URL_HOSTS}`]: () =>
        new Response(
          JSON.stringify({
            error: "conflict",
            message: "The hosts file changed.",
          }),
          { status: 409, headers: { "Content-Type": "application/json" } },
        ),
    },
  );
  const user = setupUser();
  render(true);
  const box = await screen.findByRole("textbox", { name: "Hosts file" });
  await user.type(box, "192.0.2.5 pve-01");
  await screen.findByText(/also needs manage:cluster/);
  await user.click(screen.getByRole("button", { name: "Save" }));
  await screen.findByText("The hosts file changed.");
  expect(bodiesOf("PUT", URL_HOSTS)).toEqual([
    { data: "127.0.0.1 localhost\n192.0.2.5 pve-01", digest: "d1" },
  ]);
  // The re-read came back with a new digest and the draft is still there.
  await vi.waitFor(() => {
    expect(stub.sent.filter((r) => r === `GET ${URL_HOSTS}`)).toHaveLength(2);
  });
  // Queried again: a remount would leave the old element behind.
  const again = screen.getByRole("textbox", { name: "Hosts file" });
  expect(again).toBe(box);
  expect(again).toHaveValue("127.0.0.1 localhost\n192.0.2.5 pve-01");
  await user.click(screen.getByRole("button", { name: "Revert" }));
  expect(screen.getByRole("textbox", { name: "Hosts file" })).toHaveValue(
    NEW.data,
  );
});

it("is read-only without manage:node", async () => {
  stubApi({ [URL_HOSTS]: READ });
  render(false);
  const box = await screen.findByRole("textbox", { name: "Hosts file" });
  await waitFor(() => {
    expect(box).toHaveAttribute("readonly");
  });
  expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
});
