import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { QueryClient } from "@tanstack/react-query";
import { renderWithProviders } from "@/test/test-utils";
import { createAppQueryClient } from "@/test/app-query-client";
import { apiClient } from "@/lib/api-client";
import { GuestHADialog } from "./GuestHADialog";
import type { VMResponse } from "@/types/api";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
const mockedGet = vi.mocked(apiClient.get);
const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);

const CLUSTER = "cccccccc-0000-0000-0000-000000000005";

function guest(haState: string): VMResponse {
  return {
    id: "guest-100",
    cluster_id: CLUSTER,
    vmid: 100,
    name: "linux01",
    type: "qemu",
    template: false,
    ha_state: haState,
  } as unknown as VMResponse;
}

function renderFor(haState: string, client?: QueryClient) {
  renderWithProviders(
    <GuestHADialog
      open
      onOpenChange={() => undefined}
      clusterId={CLUSTER}
      pveVersion="9.2.4"
      guest={guest(haState)}
    />,
    client ? { client } : {},
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockedList.mockResolvedValue([]);
  mockedPost.mockResolvedValue(undefined);
  mockedGet.mockResolvedValue({
    sid: "vm:100",
    type: "vm",
    state: "started",
    group: "",
    status: "",
    digest: "0a1b",
  });
});

// Proxmox's Manage HA (qemu/Config.js): a guest HA does not manage is added,
// its sid fixed; one it manages opens its resource's editor.
describe("GuestHADialog", () => {
  it("adds a guest HA does not manage as its own resource", async () => {
    const user = userEvent.setup();
    renderFor("");
    await user.click(await screen.findByRole("button", { name: "Create" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost.mock.calls[0]).toEqual([
      `/api/v1/clusters/${CLUSTER}/ha/resources`,
      expect.objectContaining({ sid: "vm:100" }),
    ]);
  });

  // Just after an add, the collector's ha_state is still empty and a cached
  // list still lacks the guest: the HA resources are read again on open.
  it("opens the editor of a guest HA manages, from a fresh read", async () => {
    const client = createAppQueryClient();
    client.setQueryData(["clusters", CLUSTER, "ha", "resources"], []);
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path.endsWith("/ha/resources") ? [{ sid: "vm:100" }] : [],
      ),
    );
    renderFor("", client);

    expect(
      await screen.findByRole("button", { name: "Save" }),
    ).toBeInTheDocument();
    expect(mockedGet).toHaveBeenCalledWith(
      `/api/v1/clusters/${CLUSTER}/ha/resources/vm%3A100`,
    );
    expect(mockedPost).not.toHaveBeenCalled();
  });
});
