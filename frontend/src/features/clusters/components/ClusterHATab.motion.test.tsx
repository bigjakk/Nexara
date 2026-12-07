import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";

import { ClusterHATab } from "./ClusterHATab";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";

// Proxmox only queues an HA move, and queues nothing when something blocks it:
// the dialog must say "requested" or "will not move", never "migrated".

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const BASE = `/api/v1/clusters/${CLUSTER}/ha`;
const BLOCKED = {
  status: "blocked",
  sid: "vm:101",
  requested_node: "pve-02",
  comigrated_resources: [],
  blocking_resources: [{ sid: "vm:102", cause: "resource-affinity" }],
};
const REQUESTED = {
  status: "requested",
  sid: "vm:101",
  requested_node: "pve-02",
  comigrated_resources: ["vm:103"],
  blocking_resources: [],
};

function stub(answer: unknown, resource = "vm:101") {
  const type = resource.slice(0, 2);
  return stubApi(
    {
      [`${BASE}/resources`]: listOf([
        { sid: resource, type, state: "started", group: "" },
      ]),
      [`${BASE}/status`]: listOf([
        {
          id: `service:${resource}`,
          type: "service",
          sid: resource,
          node: "pve-01",
          status: "ok",
        },
      ]),
      [`/api/v1/clusters/${CLUSTER}/nodes`]: listOf([
        { id: "n1", name: "pve-01", status: "online", pve_version: "9.0.6" },
        { id: "n2", name: "pve-02", status: "online", pve_version: "9.0.6" },
        { id: "n3", name: "pve-03", status: "offline", pve_version: "9.0.6" },
      ]),
    },
    {
      [`POST ${BASE}/resources/${encodeURIComponent(resource)}/migrate`]:
        answer,
      [`POST ${BASE}/resources/${encodeURIComponent(resource)}/relocate`]:
        answer,
    },
  );
}

beforeEach(() => {
  grantPermissions("manage:ha", "execute:vm", "execute:container");
});
afterEach(() => {
  vi.unstubAllGlobals();
});

async function open(label: string, resource = "vm:101") {
  renderWithProviders(<ClusterHATab clusterId={CLUSTER} pveVersion="9.0.6" />, {
    client: createTestQueryClient({ keepCache: true }),
    router: false,
  });
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Resources" }));
  await user.click(
    await screen.findByRole("button", {
      name: `${label} resource ${resource}`,
    }),
  );
  return { user, dialog: await screen.findByRole("dialog") };
}

async function pickAndSend(
  user: ReturnType<typeof userEvent.setup>,
  dialog: HTMLElement,
  label: string,
) {
  await user.click(within(dialog).getByRole("combobox"));
  expect(screen.getByRole("option", { name: "pve-02" })).toBeInTheDocument();
  expect(screen.queryByRole("option", { name: "pve-01" })).toBeNull();
  expect(screen.queryByRole("option", { name: "pve-03" })).toBeNull();
  await user.click(screen.getByRole("option", { name: "pve-02" }));
  await user.click(within(dialog).getByRole("button", { name: label }));
}

describe("ClusterHATab — Migrate and Relocate", () => {
  it.each([
    ["Migrate", "migrate", /migrate vm:101 online/i],
    ["Relocate", "relocate", /stops the guest, moves it and starts it/i],
  ])(
    "%s offers online nodes but its own and reports a request, not a move",
    async (label, path, intro) => {
      stub(REQUESTED);
      const { user, dialog } = await open(label);
      expect(dialog).toHaveTextContent(intro);
      await pickAndSend(user, dialog, label);

      expect(
        await within(dialog).findByText(/has not moved yet/),
      ).toBeInTheDocument();
      expect(bodiesOf("POST", `${BASE}/resources/vm%3A101/${path}`)).toEqual([
        { node: "pve-02" },
      ]);
      expect(dialog).toHaveTextContent("vm:103");
    },
  );

  it("says Proxmox will not move a blocked resource, and lists the blockers", async () => {
    stub(BLOCKED);
    const { user, dialog } = await open("Migrate");
    await pickAndSend(user, dialog, "Migrate");

    expect(
      await within(dialog).findByText(/will not move vm:101 to pve-02/),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent("vm:102: a resource-affinity rule");
    expect(dialog).not.toHaveTextContent(/has not moved yet/);
  });

  it("tells a container's migrate that HA stops it, moves it and starts it", async () => {
    stub(REQUESTED, "ct:102");
    const { dialog } = await open("Migrate", "ct:102");
    expect(dialog).toHaveTextContent(/always stops a container/i);
  });

  it("toasts a failure that lands after the dialog was closed", async () => {
    stubApi(
      {
        [`${BASE}/resources`]: listOf([
          { sid: "vm:101", type: "vm", state: "started", group: "" },
        ]),
        [`/api/v1/clusters/${CLUSTER}/nodes`]: listOf([
          { id: "n2", name: "pve-02", status: "online", pve_version: "9.0.6" },
        ]),
      },
      {
        [`POST ${BASE}/resources/vm%3A101/relocate`]: () => {
          return new Response(JSON.stringify({ message: "boom" }), {
            status: 500,
          });
        },
      },
    );
    // Writes wait for the gate: the answer arrives after the dialog was closed.
    let release = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) =>
      init?.method === "POST"
        ? gate.then(() => inner(input, init))
        : inner(input, init),
    );
    const { user, dialog } = await open("Relocate");
    await user.click(within(dialog).getByRole("combobox"));
    await user.click(screen.getByRole("option", { name: "pve-02" }));
    await user.click(within(dialog).getByRole("button", { name: "Relocate" }));
    await user.keyboard("{Escape}");
    release();
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalled();
    });
  });

  it("hides both actions from a caller without execute on the guest's kind", async () => {
    grantPermissions("manage:ha", "execute:container");
    stub(REQUESTED);
    renderWithProviders(
      <ClusterHATab clusterId={CLUSTER} pveVersion="9.0.6" />,
      {
        client: createTestQueryClient({ keepCache: true }),
        router: false,
      },
    );
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Resources" }));
    await screen.findByRole("button", { name: "Edit resource vm:101" });
    expect(
      screen.queryByRole("button", { name: /^(Migrate|Relocate) resource/ }),
    ).toBeNull();
  });
});
