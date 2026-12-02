import { afterEach, expect, it, vi } from "vitest";
import { waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { ServiceLogDialog } from "./ServiceLogDialog";

afterEach(() => {
  vi.unstubAllGlobals();
});

// The journal's filters are PBS 4.2.3's: an older server reads one service's
// log from the syslog, by service, as PBS's own page does.
it.each([
  { name: "4.1.12", release: "12", reads: "syslog", other: "journal" },
  { name: "4.2.14", release: "14", reads: "journal", other: "syslog" },
])(
  "a PBS $name server reads a service's log from its $reads",
  async (server) => {
    const api = stubApi({
      "/api/v1/pbs-servers/p1/node-status": {
        version: server.name.slice(0, 3),
        release: server.release,
        repoid: "0123abcd",
        status: null,
        status_refused: true,
      },
      "/api/v1/pbs-servers/p1/syslog?limit=500&since=24h&service=chrony": {
        items: [],
        total: 0,
      },
    });
    renderWithProviders(
      <ServiceLogDialog
        host={{ kind: "pbs", pbsId: "p1" }}
        service="chrony"
        onClose={() => undefined}
      />,
    );
    await waitFor(() => {
      expect(
        api.sent.some((r) =>
          r.startsWith(`GET /api/v1/pbs-servers/p1/${server.reads}`),
        ),
      ).toBe(true);
    });
    expect(api.sent.some((r) => r.includes(`/p1/${server.other}`))).toBe(false);
  },
);
