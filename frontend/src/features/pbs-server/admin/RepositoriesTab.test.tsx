import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { RepositoriesTab } from "./RepositoriesTab";

const REPOS = "/api/v1/pbs-servers/p1/apt/repositories";
const DIGEST =
  "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

afterEach(() => {
  vi.unstubAllGlobals();
});

// PBS changes an entry with POST (Proxmox VE with PUT), carrying the digest of
// the read; a role without manage:pbs sees the state and no switch.
it.each([
  { permissions: ["view:pbs"], editable: false },
  { permissions: ["view:pbs", "manage:pbs"], editable: true },
])(
  "with $permissions the switch is offered: $editable",
  async ({ permissions, editable }) => {
    grantPermissions(...permissions);
    const api = stubApi(
      {
        "/api/v1/pbs-servers": { items: [], total: 0 },
        [REPOS]: {
          digest: DIGEST,
          files: [
            {
              path: "/etc/apt/sources.list",
              "file-type": "list",
              repositories: [
                {
                  Types: ["deb"],
                  URIs: ["http://download.example.com/pbs"],
                  Suites: ["trixie"],
                  Components: ["pbs-no-subscription"],
                  Options: [],
                  Comment: "",
                  Enabled: 1,
                  FileType: "list",
                },
              ],
            },
          ],
          infos: [],
          "standard-repos": [],
          errors: [],
        },
      },
      { [`POST ${REPOS}`]: { status: "ok" } },
    );
    renderWithProviders(<RepositoriesTab pbsId="p1" />);

    await screen.findByText("http://download.example.com/pbs");
    const toggle = screen.queryByRole("switch");
    expect(toggle !== null).toBe(editable);
    if (!toggle) return;
    await userEvent.click(toggle);
    await waitFor(() => {
      expect(api.writes()).toEqual([`POST ${REPOS}`]);
    });
    expect(bodiesOf("POST", REPOS)).toEqual([
      {
        path: "/etc/apt/sources.list",
        index: 0,
        enabled: false,
        digest: DIGEST,
      },
    ]);
  },
);
