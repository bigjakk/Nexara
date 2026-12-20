import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSTrafficControlTab } from "./PBSTrafficControlTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const RULE = {
  name: "rule01",
  network: ["192.0.2.0/24"],
  "rate-in": "10 MiB",
  users: ["alice@pbs"],
  // PBS writes weekday lists with commas.
  timeframe: ["mon,tue,wed 08:00-17:00"],
};

function mount(permissions = ["view:pbs", "manage:pbs"]) {
  grantPermissions(...permissions);
  vi.mocked(apiClient.get).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.endsWith("/traffic-control/rule01"))
      return Promise.resolve({ ...RULE, digest: "d1" });
    if (p.endsWith("/traffic-control"))
      return Promise.resolve({
        items: [{ ...RULE, "cur-rate-in": 2048 }],
        total: 1,
        digest: "d1",
      });
    // The server's version: new enough for a rule's users.
    return Promise.resolve({ version: "4.2", release: "14" });
  });
  vi.mocked(apiClient.list).mockResolvedValue([
    { userid: "alice@pbs" },
    { userid: "bob@pbs" },
  ]);
  vi.mocked(apiClient.put).mockResolvedValue({});
  return renderWithProviders(<PBSTrafficControlTab pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSTrafficControlTab", () => {
  // PBS has no empty list for users: clearing them is delete=users, with the
  // digest of the read the form was opened on. A timeframe that holds commas
  // (PBS's own spelling) stays one entry when another is added.
  it("sends delete=users when the last user is unticked", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.click(
      await screen.findByRole("checkbox", { name: "alice@pbs" }),
    );
    await user.type(
      screen.getByLabelText("Timeframes"),
      "{Enter}sat 10:00-12:00",
    );
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/traffic-control/rule01",
        {
          delete: ["users"],
          timeframe: ["mon,tue,wed 08:00-17:00", "sat 10:00-12:00"],
          digest: "d1",
        },
      );
    });
  });

  // A viewer may change none of them, so the list keeps no empty column.
  it("shows a viewer no Actions column", async () => {
    mount(["view:pbs"]);

    await screen.findByText("rule01");
    expect(
      screen.queryByRole("columnheader", { name: "Actions" }),
    ).not.toBeInTheDocument();
  });
});
