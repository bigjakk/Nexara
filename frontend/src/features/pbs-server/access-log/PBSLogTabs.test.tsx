import { afterEach, expect, it, vi } from "vitest";
import { waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { AccessLogTab } from "./AccessLogTab";
import { UpdateHistoryTab } from "../update-history/UpdateHistoryTab";

afterEach(() => {
  vi.unstubAllGlobals();
});

// Each tab is the node's view with the server as its host: it reads the
// server's own route.
it.each([
  {
    name: "Access Log",
    tab: <AccessLogTab pbsId="p1" />,
    read: "/api/v1/pbs-servers/p1/access-log?limit=500",
    answer: { complete: true, entries: [], gaps: [], "invalid-lines": 0 },
  },
  {
    name: "Update History",
    tab: <UpdateHistoryTab pbsId="p1" />,
    read: "/api/v1/pbs-servers/p1/apt/history",
    answer: { items: [], total: 0 },
  },
])("the $name tab reads the server's route", async ({ tab, read, answer }) => {
  const api = stubApi({ [read]: answer });
  renderWithProviders(tab);
  await waitFor(() => {
    expect(api.sent).toContain(`GET ${read}`);
  });
});
