import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { CustomCPUModelsSection } from "./CustomCPUModelsSection";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const BASE = `/api/v1/clusters/${CLUSTER}`;
const MODELS = `${BASE}/qemu/custom-cpu-models`;

/** Every request, as "METHOD url", and the body of each write. */
let sent: string[];
let bodies: unknown[];

const NODES = [{ name: "pve-01", pve_version: "pve-manager/9.3.1/abc" }];
const LISTING = [
  {
    cputype: "custom-model01",
    "reported-model": "EPYC",
    hidden: true,
    "hv-vendor-id": "example01",
    digest: "d1",
  },
];

const ANSWERS: Record<string, unknown> = {
  [`${BASE}/nodes`]: { items: NODES, total: 1 },
  [`${BASE}/nodes/pve-01/cpu-models`]: {
    items: [{ name: "EPYC", vendor: "AMD", custom: false, abstract: false }],
    total: 1,
  },
  [MODELS]: { items: LISTING, total: 1 },
};

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  sent = [];
  bodies = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url;
      const method = init?.method ?? "GET";
      sent.push(`${method} ${url}`);
      if (url === "/api/v1/auth/refresh")
        return Promise.resolve(new Response("{}", { status: 401 }));
      if (method !== "GET") {
        bodies.push(
          typeof init?.body === "string" ? JSON.parse(init.body) : null,
        );
        return Promise.resolve(json({ status: "ok" }));
      }
      return Promise.resolve(json(ANSWERS[url] ?? { items: [], total: 0 }));
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const times = (key: string) => sent.filter((k) => k === key).length;

function open(version = "9.3") {
  // With the nodes and the listing cached the rows draw inside render(), so no
  // findBy waits on the section's first draw, which outran a loaded run's second.
  const client = createTestQueryClient({ keepCache: true });
  client.setQueryData(["clusters", CLUSTER, "nodes"], NODES);
  client.setQueryData(["clusters", CLUSTER, "custom-cpu-models"], LISTING);
  renderWithProviders(
    <CustomCPUModelsSection clusterId={CLUSTER} pveVersion={version} />,
    { client, router: false },
  );
  return userEvent.setup();
}

describe("CustomCPUModelsSection", () => {
  it("edits by sending what changed under the listing's digest", async () => {
    const user = open();
    await user.click(
      await screen.findByRole("button", { name: "Edit model01" }),
    );
    await user.click(await screen.findByLabelText("Hide hypervisor"));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(bodies).toEqual([{ delete: ["hidden"], digest: "d1" }]);
    });
    expect(times(`PUT ${MODELS}/custom-model01`)).toBe(1);
  });

  it("adds a model", async () => {
    const user = open();
    await user.click(await screen.findByRole("button", { name: /Add model/ }));
    await user.type(await screen.findByLabelText("Name"), "model02");
    await user.type(screen.getByLabelText("Base model"), "EPYC");
    await user.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => {
      expect(bodies).toEqual([
        { cputype: "model02", "reported-model": "EPYC" },
      ]);
    });
  });

  it("confirms a delete, saying that VMs using it will not start", async () => {
    const user = open();
    await user.click(
      await screen.findByRole("button", { name: "Delete model01" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("will not start");
    expect(times(`DELETE ${MODELS}/custom-model01`)).toBe(0);
    await user.click(screen.getByRole("button", { name: /^Delete$/ }));
    await waitFor(() => {
      expect(times(`DELETE ${MODELS}/custom-model01`)).toBe(1);
    });
  });

  it("says so, and asks nothing, on a release before 9.1", async () => {
    open("9.0");
    expect(await screen.findByText(/need Proxmox VE 9\.1\.15/)).toBeVisible();
    expect(times(`GET ${MODELS}`)).toBe(0);
  });
});
