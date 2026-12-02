import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiFetch } from "@/lib/api-client";
import { saveTextFile } from "@/lib/download";
import { PBSReportButton } from "./PBSReportButton";

vi.mock("@/lib/download", () => ({ saveTextFile: vi.fn() }));
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({}, { apiFetch: vi.fn() }),
);

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSReportButton", () => {
  it("downloads the report under the name the server gives it", async () => {
    vi.mocked(apiFetch).mockResolvedValue(
      new Response("report text", {
        status: 200,
        headers: {
          "Content-Disposition":
            'attachment; filename="nexara-pbs-report-pbs01-20261202-120000.txt"',
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSReportButton pbsId="p1" />);

    await user.click(screen.getByRole("button", { name: "System report" }));
    await waitFor(() => {
      expect(saveTextFile).toHaveBeenCalledWith(
        "nexara-pbs-report-pbs01-20261202-120000.txt",
        "report text",
      );
    });
    expect(vi.mocked(apiFetch).mock.calls[0]?.[0]).toBe(
      "/api/v1/pbs-servers/p1/report",
    );
  });

  it("shows the server's sentence for a refusal", async () => {
    vi.mocked(apiFetch).mockResolvedValue(
      new Response(
        JSON.stringify({
          error: "forbidden",
          message:
            "PBS refused: permission check failed. Nexara's token needs Sys.Audit on /system/status.",
        }),
        { status: 403 },
      ),
    );
    const user = setupUser();
    const { queryClient } = renderWithProviders(<PBSReportButton pbsId="p1" />);
    await user.click(screen.getByRole("button", { name: "System report" }));
    await waitFor(() => {
      expect(
        queryClient.getMutationCache().getAll()[0]?.state.error?.message,
      ).toContain("Sys.Audit on /system/status");
    });
    expect(saveTextFile).not.toHaveBeenCalled();
  });
});
