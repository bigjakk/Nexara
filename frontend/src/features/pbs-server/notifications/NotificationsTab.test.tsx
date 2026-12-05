import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { stubApi } from "@/test/fetch-stub";
import { NotificationsTab } from "./NotificationsTab";

afterEach(() => {
  vi.unstubAllGlobals();
});

// The tab is the cluster's view on the server's routes; a server before 3.2.13
// has no webhooks, and one from it has.
it.each([
  { version: "3.2", release: "5", webhook: false },
  { version: "4.2", release: "14", webhook: true },
])(
  "on PBS $version.$release the Add menu offers Webhook: $webhook",
  async ({ version, release, webhook }) => {
    grantPermissions("view:pbs", "manage:pbs");
    const api = stubApi({
      "/api/v1/pbs-servers": { items: [], total: 0 },
      "/api/v1/pbs-servers/p1/node-status": { version, release },
      "/api/v1/pbs-servers/p1/notifications/targets": { items: [], total: 0 },
      "/api/v1/pbs-servers/p1/notifications/matchers": { items: [], total: 0 },
    });
    renderWithProviders(<NotificationsTab pbsId="p1" />);

    const [addTarget] = await screen.findAllByRole("button", { name: /Add/ });
    await userEvent.click(addTarget as HTMLElement);
    expect(await screen.findByText("Gotify")).toBeInTheDocument();
    expect(screen.queryByText("Webhook") !== null).toBe(webhook);
    expect(api.sent).toContain(
      "GET /api/v1/pbs-servers/p1/notifications/targets",
    );
  },
);
