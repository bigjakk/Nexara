import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { stubApi } from "@/test/fetch-stub";
import { ServicesTab } from "./ServicesTab";

const SERVICES = "/api/v1/pbs-servers/p1/services";
const service = (name: string, state: string) => ({
  service: name,
  name,
  desc: `${name} service`,
  state,
  "unit-state": "enabled",
});

afterEach(() => {
  vi.unstubAllGlobals();
});

// PBS's startOnlyServices can be restarted and never stopped, and Restart
// sends reload ("avoid disruptions", www/ServerAdministration.js).
it("offers a start-only PBS service no Stop, and Restart sends reload", async () => {
  grantPermissions("view:pbs", "manage:pbs");
  const api = stubApi(
    {
      "/api/v1/pbs-servers": { items: [], total: 0 },
      [SERVICES]: {
        items: [
          service("chrony", "running"),
          service("proxmox-backup-proxy", "running"),
        ],
        total: 2,
      },
    },
    { [`POST ${SERVICES}/proxmox-backup-proxy/reload`]: { upid: "UPID:x" } },
  );
  renderWithProviders(<ServicesTab pbsId="p1" />);

  const proxy = await screen.findByRole("row", {
    name: /proxmox-backup-proxy/,
  });
  const chrony = screen.getByRole("row", { name: /chrony/ });
  expect(within(chrony).getByRole("button", { name: /Stop/ })).toBeVisible();
  expect(
    within(chrony).getByRole("button", { name: /System log/ }),
  ).toBeVisible();
  expect(within(proxy).queryByRole("button", { name: /Stop/ })).toBeNull();

  await userEvent.click(within(proxy).getByRole("button", { name: /Restart/ }));
  await userEvent.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Restart",
    }),
  );
  await waitFor(() => {
    expect(api.writes()).toEqual([
      `POST ${SERVICES}/proxmox-backup-proxy/reload`,
    ]);
  });
});

// A service's System log reads the server's journal, which needs manage:pbs
// (it can hold a secret), so a view:pbs reader is not offered it.
it("offers a view:pbs reader no System log", async () => {
  grantPermissions("view:pbs");
  stubApi({
    "/api/v1/pbs-servers": { items: [], total: 0 },
    [SERVICES]: { items: [service("chrony", "running")], total: 1 },
  });
  renderWithProviders(<ServicesTab pbsId="p1" />);

  const chrony = await screen.findByRole("row", { name: /chrony/ });
  expect(
    within(chrony).queryByRole("button", { name: /System log/ }),
  ).toBeNull();
  // Nor any other action, so the table keeps no empty column for them.
  expect(screen.getAllByRole("columnheader").at(-1)).toHaveTextContent("State");
});
