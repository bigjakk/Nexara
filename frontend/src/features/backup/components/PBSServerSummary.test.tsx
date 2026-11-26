import { it, expect, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { PBSServerSummary } from "./PBSServerSummary";
import type { PBSNodeStatusResponse } from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const answer = (over: Partial<PBSNodeStatusResponse>) =>
  vi.mocked(apiClient.get).mockResolvedValue({
    version: "4.2",
    release: "14",
    repoid: "0123abcd",
    status: null,
    status_refused: true,
    ...over,
  });

it("says what the token lacks when PBS refuses the status", async () => {
  answer({});
  renderWithProviders(<PBSServerSummary pbsId="pbs-1" />);
  expect(
    await screen.findByText(/needs Sys\.Audit on \/system\/status/),
  ).toBeInTheDocument();
});

it("shows PBS's own labels for the status it gives, kernel and boot mode included", async () => {
  answer({
    status_refused: false,
    status: {
      cpu: 0.05,
      wait: 0,
      memory: { total: 8 * 1024 ** 3, used: 2 * 1024 ** 3, free: 0 },
      swap: { total: 0, used: 0, free: 0 },
      root: { total: 100 * 1024 ** 3, used: 25 * 1024 ** 3, avail: 0 },
      uptime: 90_000,
      loadavg: [0.1, 0.2, 0.3],
      kversion: "Linux 6.8",
      "current-kernel": {
        sysname: "Linux",
        release: "6.8.12-pve",
        version: "#1 SMP PREEMPT_DYNAMIC (2026-01-01T00:00Z)",
        machine: "x86_64",
      },
      cpuinfo: { model: "cpu01", sockets: 1, cpus: 4 },
      info: { fingerprint: "AA:BB:CC" },
      "boot-info": { mode: "efi", secureboot: true },
    },
  });
  renderWithProviders(<PBSServerSummary pbsId="pbs-1" />);
  expect(await screen.findByText("5.0% of 4 CPUs")).toBeInTheDocument();
  expect(
    screen.getByText("Linux 6.8.12-pve (2026-01-01T00:00Z)"),
  ).toBeVisible();
  expect(screen.getByText("EFI (Secure Boot)")).toBeVisible();
  expect(screen.getByText("Uptime: 1d 1h")).toBeVisible();
});
