import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";

import { ApiClientError, apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import type { TrustedCA } from "../api/trusted-ca-queries";
import { TrustedCAsPage } from "./TrustedCAsPage";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const root: TrustedCA = {
  id: "7d1f3a52-0000-4000-8000-000000000001",
  name: "root01",
  subject: "CN=root01",
  issuer: "CN=root01",
  fingerprint: "AA:BB:CC",
  not_before: "2026-01-01T00:00:00Z",
  not_after: "2096-01-01T00:00:00Z",
  is_ca: true,
  created_at: "2026-01-05T12:00:00Z",
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue([root]);
});

async function openImport() {
  const user = setupUser();
  const { container } = renderWithProviders(<TrustedCAsPage />);
  await user.click(await screen.findByRole("button", { name: "Import CA" }));
  return { user, container, dialog: screen.getByRole("dialog") };
}

describe("TrustedCAsPage", () => {
  // Windows exports a .cer in DER unless told otherwise, and the API takes PEM.
  it("sends a DER file as PEM, and shows a refusal in the dialog", async () => {
    vi.mocked(apiClient.post).mockRejectedValue(
      new ApiClientError(400, {
        error: "bad_request",
        message: '"dc01" is not a CA certificate',
      }),
    );
    const { user, dialog } = await openImport();
    const der = new Uint8Array(60).fill(7);
    der.set([0x30, 0x82, 0x00, 0x38]);
    const input = dialog.querySelector<HTMLInputElement>("input[type=file]");
    if (input === null) throw new Error("no file input");
    await user.upload(input, new File([der], "ca.cer"));
    const text =
      within(dialog).getByLabelText<HTMLTextAreaElement>("Certificate");
    await waitFor(() => {
      expect(text.value).toMatch(/^-----BEGIN CERTIFICATE-----\nMIIAOAcH/);
    });
    for (const line of text.value.trim().split("\n")) {
      expect(line.length).toBeLessThanOrEqual(64);
    }
    await user.click(within(dialog).getByRole("button", { name: "Import" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      '"dc01" is not a CA certificate',
    );
    expect(apiClient.post).toHaveBeenCalledWith("/api/v1/trusted-cas", {
      certificates: text.value,
    });
  });

  it("removes a CA only once it is confirmed", async () => {
    vi.mocked(apiClient.delete).mockResolvedValue(undefined);
    const user = setupUser();
    renderWithProviders(<TrustedCAsPage />);
    await user.click(
      await screen.findByRole("button", { name: "Remove root01" }),
    );
    expect(apiClient.delete).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Remove" }));
    await waitFor(() => {
      expect(apiClient.delete).toHaveBeenCalledWith(
        `/api/v1/trusted-cas/${root.id}`,
      );
    });
  });
});
