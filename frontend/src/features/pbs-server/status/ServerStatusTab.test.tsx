import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { chartRows } from "./server-charts";
import { ServerStatusTab } from "./ServerStatusTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
});

// The IO delay chart reads io_ticks through the shared ioDelay: 0 without
// operations, none (null, a gap in the line) when io_ticks is absent.
describe("chartRows", () => {
  it.each([
    {
      entry: { time: 1, io_ticks: 0.5, read_ios: 100, write_ios: 150 },
      delay: 2,
    },
    { entry: { time: 1, io_ticks: 0.5, read_ios: 0, write_ios: 0 }, delay: 0 },
    { entry: { time: 1, read_ios: 100 }, delay: null },
  ])("io_delay of $entry is $delay", ({ entry, delay }) => {
    expect(chartRows([entry])[0]?.["io_delay"]).toBe(delay);
  });
});

describe("ServerStatusTab", () => {
  it("asks for Hour and Average, draws PBS's nine charts, and asks again for another window", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([
      { time: 1700000000, cpu: 0.2, io_ticks: 1, read_ios: 2 },
    ]);
    const user = setupUser();
    renderWithProviders(<ServerStatusTab pbsId="p1" />);

    expect(
      await screen.findByText("Root disk IO delay (ms)"),
    ).toBeInTheDocument();
    expect(screen.getAllByTestId(/^rrd-chart-/)).toHaveLength(9);
    expect(vi.mocked(apiClient.list).mock.calls[0]?.[0]).toBe(
      "/api/v1/pbs-servers/p1/rrd?timeframe=hour&cf=AVERAGE",
    );

    await user.click(screen.getByRole("button", { name: "7d" }));
    await user.click(screen.getByRole("button", { name: "Maximum" }));
    expect(vi.mocked(apiClient.list).mock.calls.at(-1)?.[0]).toBe(
      "/api/v1/pbs-servers/p1/rrd?timeframe=week&cf=MAX",
    );
  });
});
