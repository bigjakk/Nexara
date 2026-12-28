import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { ApiClientError, apiClient, apiFetch } from "@/lib/api-client";
import { saveBlob, startDownload } from "@/lib/download";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import type { SupportLogs } from "../api/support-queries";
import { LogsPage } from "./LogsPage";

vi.mock("@/lib/download", () => ({
  saveBlob: vi.fn(),
  startDownload: vi.fn(),
}));
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({}, { apiFetch: vi.fn() }),
);

const since = "2026-01-05T12:00:00Z";
const logs: SupportLogs = {
  kept: true,
  retention_seconds: 0,
  nearly_full: false,
  level: "info",
  verbose_until: null,
  server_log: { size_bytes: 1024, since, problem: "" },
  access_log: { size_bytes: 0, since: null, problem: "" },
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.get).mockResolvedValue(logs);
  // No ticket service, as without Redis: the page fetches the file itself.
  vi.mocked(apiClient.post).mockRejectedValue(
    new ApiClientError(503, {
      error: "service_unavailable",
      message: "Downloads need Redis.",
    }),
  );
});

describe("LogsPage", () => {
  it("has the browser download the bundle asked for, with a ticket", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({ ticket: "abc" });
    const user = setupUser();
    renderWithProviders(<LogsPage />);
    await user.click(
      screen.getByRole("switch", { name: "Include the access log" }),
    );
    await user.click(screen.getByRole("button", { name: "Download" }));
    await waitFor(() => {
      expect(startDownload).toHaveBeenCalledWith("/api/v1/downloads/abc");
    });
    expect(apiClient.post).toHaveBeenCalledWith("/api/v1/support/bundle", {
      range: "24h",
      access_log: true,
    });
    expect(apiFetch).not.toHaveBeenCalled();
  });

  it("fetches it itself without Redis, under the server's name", async () => {
    const zip = new Blob(["PK"]);
    vi.mocked(apiFetch).mockResolvedValue(
      new Response(zip, {
        headers: {
          "Content-Disposition":
            "attachment; filename=\"nexara-support-20260105-120000.zip\"; filename*=UTF-8''nexara-support-20260105-120000.zip",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<LogsPage />);
    await user.click(
      screen.getByRole("switch", { name: "Include the access log" }),
    );
    await user.click(screen.getByRole("button", { name: "Download" }));
    await waitFor(() => {
      expect(saveBlob).toHaveBeenCalledWith(
        "nexara-support-20260105-120000.zip",
        expect.any(Blob),
      );
    });
    expect(vi.mocked(apiFetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/support/bundle?range=24h&access_log=true",
    );
  });

  // A download that breaks off half-way, or is refused, saves nothing.
  it.each([
    [
      "a refusal, in the server's words",
      () => Response.json({ message: "Missing view:audit" }, { status: 403 }),
      "Missing view:audit",
    ],
    [
      "a zip cut short",
      () =>
        new Response(
          new ReadableStream({
            pull(c) {
              c.error(new TypeError("network error"));
            },
          }),
        ),
      "network error",
    ],
  ])("saves nothing for %s", async (_, answer, message) => {
    vi.mocked(apiFetch).mockResolvedValue(answer());
    const user = setupUser();
    const { queryClient } = renderWithProviders(<LogsPage />);
    await user.click(screen.getByRole("button", { name: "Download" }));
    await waitFor(() => {
      expect(
        queryClient.getMutationCache().getAll()[0]?.state.error?.message,
      ).toBe(message);
    });
    expect(saveBlob).not.toHaveBeenCalled();
  });

  it.each<[string, SupportLogs | Error, RegExp[]]>([
    [
      "how far back each goes",
      logs,
      [
        /The server log goes back to .*2026.* \(1\.0 K/,
        /The access log is empty so far\./,
      ],
    ],
    [
      "that everything is kept, and where that is set",
      logs,
      [/Nexara keeps everything it logs .* LOG_RETENTION sets a limit\./],
    ],
    [
      "how long lines are kept, and that room is running out",
      { ...logs, retention_seconds: 30 * 86400, nearly_full: true },
      [/for 30 days, as LOG_RETENTION says/, /The data volume is nearly full/],
    ],
    [
      "that none is kept",
      { ...logs, kept: false },
      [/Nexara keeps no log files, because LOG_RETENTION is 0\./],
    ],
    [
      "why one is not written",
      { ...logs, server_log: { ...logs.server_log, problem: "disk full" } },
      [/The server log is not being written: disk full/],
    ],
    [
      "that it could not be read",
      new Error("boom"),
      [/Could not read how far back the server log goes\./],
    ],
  ])("says %s", async (_, answer, sentences) => {
    if (answer instanceof Error) {
      vi.mocked(apiClient.get).mockRejectedValue(answer);
    } else {
      vi.mocked(apiClient.get).mockResolvedValue(answer);
    }
    renderWithProviders(<LogsPage />);
    for (const sentence of sentences) {
      expect((await screen.findAllByText(sentence)).length).toBeGreaterThan(0);
    }
  });

  it("turns verbose logging on for the time picked, says until when, and off", async () => {
    const on = { ...logs, verbose_until: "2099-01-05T13:00:00Z" };
    vi.mocked(apiClient.put).mockImplementation(() => {
      vi.mocked(apiClient.get).mockResolvedValue(on);
      return Promise.resolve({});
    });
    vi.mocked(apiClient.delete).mockImplementation(() => {
      vi.mocked(apiClient.get).mockResolvedValue(logs);
      return Promise.resolve();
    });
    const user = setupUser();
    renderWithProviders(<LogsPage />);
    await user.click(
      await screen.findByRole("combobox", { name: "Turn it on for" }),
    );
    await user.click(screen.getByRole("option", { name: "1 hour" }));
    await user.click(screen.getByRole("button", { name: "Turn on" }));
    expect(await screen.findByText(/^On until .*2099/)).toBeInTheDocument();
    expect(apiClient.put).toHaveBeenCalledWith(
      "/api/v1/support/verbose-logging",
      { duration: "1h" },
    );
    await user.click(screen.getByRole("button", { name: "Turn off" }));
    expect(
      await screen.findByRole("button", { name: "Turn on" }),
    ).toBeInTheDocument();
    expect(apiClient.delete).toHaveBeenCalledWith(
      "/api/v1/support/verbose-logging",
    );
  });

  it("offers no switch where LOG_LEVEL logs everything already", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({ ...logs, level: "debug" });
    renderWithProviders(<LogsPage />);
    expect(
      await screen.findByText("Always on, because LOG_LEVEL is debug."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Turn on" })).toBeNull();
  });
});
