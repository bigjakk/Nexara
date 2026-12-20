import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSMetricServersTab } from "./PBSMetricServersTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const LIST = [
  {
    name: "metrics01",
    type: "influxdb-http",
    enable: true,
    server: "https://192.0.2.10:8086",
  },
];

function mount(permissions = ["view:pbs", "manage:pbs"]) {
  grantPermissions(...permissions);
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path).endsWith("/metric-servers")
        ? LIST
        : [{ id: "p1", name: "pbs01", cluster_id: null }],
    ),
  );
  vi.mocked(apiClient.get).mockResolvedValue({
    server: {
      name: "metrics01",
      url: "https://192.0.2.10:8086",
      enable: true,
      organization: "org01",
    },
    save_token: "v1.token01",
  });
  vi.mocked(apiClient.post).mockResolvedValue({});
  vi.mocked(apiClient.put).mockResolvedValue({});
  return renderWithProviders(<PBSMetricServersTab pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSMetricServersTab", () => {
  // A UDP server's host and port are one `host:port` value in PBS.
  it("joins the host and port of a UDP server", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", { name: /Add InfluxDB \(UDP\)/ }),
    );
    await user.type(await screen.findByLabelText("Name"), "metrics02");
    await user.type(screen.getByLabelText("Host"), "192.0.2.10");
    await user.type(screen.getByLabelText("Port"), "8089");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/metric-servers/influxdb-udp",
        { name: "metrics02", enable: true, host: "192.0.2.10:8089" },
      );
    });
  });

  // PBS never returns the token, so an edit that leaves the box empty must not
  // send one (it would erase the stored token); the save token goes back.
  it("sends no token for an edit that leaves it untouched", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.type(await screen.findByLabelText("Comment"), "lab");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/metric-servers/influxdb-http/metrics01",
        { comment: "lab", save_token: "v1.token01" },
      );
    });
  });

  // A viewer may change none of them, so the list keeps no empty column.
  it("shows a viewer no Actions column", async () => {
    mount(["view:pbs"]);

    await screen.findByText("metrics01");
    expect(
      screen.queryByRole("columnheader", { name: "Actions" }),
    ).not.toBeInTheDocument();
  });
});
