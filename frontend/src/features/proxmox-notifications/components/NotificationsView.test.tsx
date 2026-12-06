import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { pveNotifySource, type NotifyTarget } from "../api/notify-queries";
import { NotificationsView } from "./NotificationsView";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const TARGETS: NotifyTarget[] = [
  { name: "mail-to-root", type: "sendmail", origin: "modified-builtin" },
  { name: "hook01", type: "webhook", origin: "user-created" },
  { name: "mail-default", type: "sendmail", origin: "builtin" },
];

describe("NotificationsView", () => {
  // Proxmox's grid: a modified built-in one is Reset (and asks its question), an
  // untouched one has nothing to remove, a custom one is Removed.
  it("resets a modified built-in target and offers no removal of an untouched one", async () => {
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(path.endsWith("/targets") ? TARGETS : []),
    );
    vi.mocked(apiClient.delete).mockResolvedValue({});
    const source = pveNotifySource(
      CLUSTER,
      { webhook: true, expressions: false, defaultMailAuthor: "Proxmox VE" },
      true,
    );
    renderWithProviders(
      <NotificationsView source={source} identity={CLUSTER} />,
    );

    await userEvent.click(
      await screen.findByRole(
        "button",
        { name: "Reset mail-to-root" },
        { timeout: 10_000 },
      ),
    );
    expect(
      await screen.findByText(
        "Do you want to reset mail-to-root to its default settings?",
        {},
        { timeout: 10_000 },
      ),
    ).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Reset" }));

    await waitFor(
      () => {
        expect(apiClient.delete).toHaveBeenCalledWith(
          `/api/v1/clusters/${CLUSTER}/notifications/endpoints/sendmail/mail-to-root`,
        );
      },
      { timeout: 10_000 },
    );
    expect(
      screen.getByRole("button", { name: "Remove hook01" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Remove mail-default" }),
    ).not.toBeInTheDocument();
  });
});
