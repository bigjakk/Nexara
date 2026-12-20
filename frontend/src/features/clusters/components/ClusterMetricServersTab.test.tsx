import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { ClusterMetricServersTab } from "./ClusterMetricServersTab";
import { createAppQueryClient } from "@/test/app-query-client";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import type { MetricServerConfig } from "../api/metric-server-queries";

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const SERVERS_PATH = `/api/v1/clusters/${CLUSTER}/metric-servers`;

const SERVERS: MetricServerConfig[] = [
  { id: "influx01", type: "influxdb", server: "192.0.2.10", port: 8089 },
  { id: "graphite01", type: "graphite", server: "192.0.2.11", port: 2003 },
  {
    id: "graphite02",
    type: "graphite",
    server: "192.0.2.12",
    port: 2003,
    disable: 1,
  },
];

/** Every request other than a GET, as "METHOD path". */
let writes: string[] = [];
/** The body of each of those, in the same order. */
let bodies: unknown[] = [];
/** One server's read, by its path, as the API answers it. */
const READS: Record<string, MetricServerConfig> = {
  [`${SERVERS_PATH}/influx01`]: {
    id: "",
    type: "influxdb",
    server: "192.0.2.10",
    port: 8089,
    influxdbproto: "https",
    bucket: "bucket01",
  },
  // Moved since the list was read.
  [`${SERVERS_PATH}/graphite01`]: {
    id: "",
    type: "graphite",
    server: "192.0.2.21",
    port: 2003,
  },
};
/** What a write is answered with, when not a success. */
let refusal: Response | null = null;
/** The cluster's Proxmox VE release, as the cluster read reports it. */
let release = "9.3";

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  writes = [];
  bodies = [];
  refusal = null;
  release = "9.3";
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url;
      if (url === "/api/v1/auth/refresh") {
        return Promise.resolve(new Response("{}", { status: 401 }));
      }
      const method = init?.method ?? "GET";
      if (method !== "GET") {
        writes.push(`${method} ${url}`);
        bodies.push(
          typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
        );
        return Promise.resolve(refusal ?? json(200, { status: "ok" }));
      }
      const read = READS[url];
      if (read) return Promise.resolve(json(200, read));
      if (url === `/api/v1/clusters/${CLUSTER}`) {
        return Promise.resolve(
          json(200, { id: CLUSTER, pve_version: release }),
        );
      }
      const items = url === SERVERS_PATH ? SERVERS : [];
      return Promise.resolve(json(200, { items, total: items.length }));
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

async function openDialog(name = "Delete graphite01") {
  renderWithProviders(<ClusterMetricServersTab clusterId={CLUSTER} />, {
    client: createTestQueryClient({ keepCache: true }),
    router: false,
  });
  const user = userEvent.setup();
  // The second row, so a delete aimed at the first row would show.
  await user.click(await screen.findByRole("button", { name }));
  const dialog = await screen.findByRole("alertdialog");
  return { user, dialog };
}

describe("ClusterMetricServersTab — deleting a server", () => {
  it("asks first, naming the server, and sends nothing yet", async () => {
    const { dialog } = await openDialog();

    expect(
      within(dialog).getByRole("heading", {
        name: "Delete metric server graphite01?",
      }),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      "stops sending the cluster's metrics to 192.0.2.11:2003",
    );
    expect(dialog).toHaveTextContent(
      "Metrics already sent stay on 192.0.2.11.",
    );
    expect(writes).toEqual([]);
  });

  it("sends nothing on Cancel", async () => {
    const { user, dialog } = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(writes).toEqual([]);
  });

  it("deletes exactly the server it was opened for, once, on Delete", async () => {
    const { user, dialog } = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => {
      expect(writes).toEqual([`DELETE ${SERVERS_PATH}/graphite01`]);
    });
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  // A disabled server is not being sent anything now, so deleting it cannot
  // be what stops the sending; graphite01 above is the positive twin.
  it("says a disabled server is not being sent metrics now", async () => {
    const { dialog } = await openDialog("Delete graphite02");

    expect(dialog).toHaveTextContent(
      "It is disabled, so no metrics are being sent to 192.0.2.12:2003 now.",
    );
    expect(dialog).not.toHaveTextContent("stops sending");
    expect(writes).toEqual([]);
  });
});

describe("ClusterMetricServersTab — editing a server", () => {
  function renderTab() {
    renderWithProviders(<ClusterMetricServersTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    return userEvent.setup();
  }

  // On the app's own cache times: a reopened Edit reads the server again, or
  // its save, which always sends the host, writes back one changed since.
  it("reads the server afresh when Edit is opened again", async () => {
    const path = `${SERVERS_PATH}/influx01`;
    const first = READS[path] as MetricServerConfig;
    renderWithProviders(<ClusterMetricServersTab clusterId={CLUSTER} />, {
      client: createAppQueryClient(),
      router: false,
    });
    const user = userEvent.setup();
    try {
      const edit = await screen.findByRole("button", { name: "Edit influx01" });
      await user.click(edit);
      expect(await screen.findByLabelText("Server")).toHaveValue("192.0.2.10");
      await user.click(screen.getByRole("button", { name: "Cancel" }));
      READS[path] = { ...first, server: "192.0.2.40" };
      await user.click(edit);
      await waitFor(() => {
        expect(screen.getByLabelText("Server")).toHaveValue("192.0.2.40");
      });
      await user.click(screen.getByRole("button", { name: "Save" }));
      await waitFor(() => {
        expect(writes).toEqual([`PUT ${path}`]);
      });
      expect(bodies[0]).toMatchObject({ server: "192.0.2.40" });
    } finally {
      READS[path] = first;
    }
  });

  // The token is write-only: blank, it stays; server and port always go,
  // which Proxmox requires (metricServerUpdateBody holds the rest).
  it("loads the server, shows no token, and sends server, port and what changed", async () => {
    const user = renderTab();
    await user.click(
      await screen.findByRole("button", { name: "Edit influx01" }),
    );
    const bucket = await screen.findByLabelText("Bucket");
    expect(screen.getByLabelText("Token")).toHaveValue("");
    expect(screen.getByLabelText("Token")).toHaveAttribute(
      "placeholder",
      "unchanged",
    );

    await user.clear(bucket);
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(writes).toEqual([`PUT ${SERVERS_PATH}/influx01`]);
    });
    expect(bodies[0]).toEqual({
      server: "192.0.2.10",
      port: 8089,
      delete: "bucket",
    });
  });

  // Proxmox never returns a token: removing it is how a server never given
  // one moves without a token typed.
  it("sends a removed token as deleted", async () => {
    const user = renderTab();
    await user.click(
      await screen.findByRole("button", { name: "Edit influx01" }),
    );
    await user.click(
      await screen.findByRole("checkbox", { name: "Remove the stored token" }),
    );
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(writes).toEqual([`PUT ${SERVERS_PATH}/influx01`]);
    });
    expect(bodies[0]).toEqual({
      server: "192.0.2.10",
      port: 8089,
      delete: "token",
    });
  });

  it("adds Proxmox's way out to a refused save of an enabled server", async () => {
    refusal = json(502, {
      error: "bad_gateway",
      message: "Connection test failed",
    });
    const user = renderTab();
    await user.click(
      await screen.findByRole("button", { name: "Edit influx01" }),
    );
    await screen.findByLabelText("Bucket");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Connection test failed Save it disabled to keep the settings.",
    );
  });

  // Proxmox requires server and port on every update: the row reads them
  // again, so a list older than an edit made since cannot write them back.
  it("the Enabled toggle sends the server's own server and port", async () => {
    const user = renderTab();
    await user.click(
      await screen.findByRole("checkbox", { name: "graphite01 enabled" }),
    );

    await waitFor(() => {
      expect(writes).toEqual([`PUT ${SERVERS_PATH}/graphite01`]);
    });
    expect(bodies[0]).toEqual({ server: "192.0.2.21", port: 2003, disable: 1 });
  });
});

describe("ClusterMetricServersTab — adding an OpenTelemetry server", () => {
  // OpenTelemetry is pve-manager 9.0's: offered from that release, or while
  // the release is not known, never to an older one.
  it.each([
    ["8.4", false],
    ["9.0", true],
    ["", true],
  ])("on release %j, offers it: %s", async (version, offered) => {
    release = version;
    const client = createTestQueryClient({ keepCache: true });
    renderWithProviders(<ClusterMetricServersTab clusterId={CLUSTER} />, {
      client,
      router: false,
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add server" }));
    const type = await screen.findByLabelText("Type");
    // Judged once the release is read, not in the moment before.
    await waitFor(() => {
      expect(client.getQueryState(["clusters", CLUSTER])?.status).toBe(
        "success",
      );
    });
    await waitFor(() => {
      expect(
        within(type).queryByRole("option", { name: "OpenTelemetry" }) !== null,
      ).toBe(offered);
    });
    if (!offered) return;

    await user.selectOptions(type, "opentelemetry");
    expect(screen.getByLabelText("Port")).toHaveValue("4318");
    expect(
      screen.getByText("Proxmox tests the connection on every save."),
    ).toBeInTheDocument();
  });
});
