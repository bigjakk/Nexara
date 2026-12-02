import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSACMEDomainsPanel } from "./PBSACMEDomainsPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// The task window reads PBS's task; nothing here is about it.
vi.mock("@/features/backup/components/PBSTaskDialog", () => ({
  PBSTaskDialog: ({ upid }: { upid: string | null }) =>
    upid === null ? null : <div data-testid="task">{upid}</div>,
}));

const CONFIG = {
  acme: "account=acct01",
  acmedomain0: "domain=pbs01.example.com",
  save_token: "v1.token01",
};

function mount() {
  grantPermissions("view:pbs", "manage:pbs", "manage:certificate");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.endsWith("/acme/accounts"))
      return Promise.resolve([{ name: "acct01" }]);
    if (p.endsWith("/acme/plugins")) return Promise.resolve([]);
    return Promise.resolve([{ id: "p1", name: "pbs01", cluster_id: null }]);
  });
  vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path).endsWith("/pinned-certificate")
        ? {
            pinned: false,
            pinned_fingerprint: "",
            matches_pin: false,
            live: {},
          }
        : CONFIG,
    ),
  );
  vi.mocked(apiClient.put).mockResolvedValue({});
  vi.mocked(apiClient.post).mockResolvedValue({
    upid: "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:acme-new-cert::root@pam:",
  });
  return renderWithProviders(<PBSACMEDomainsPanel pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSACMEDomainsPanel", () => {
  // The write names the free slot and carries node.cfg's save token, so a
  // configuration that changed since the read is refused.
  it("adds a domain to the first free slot with the save token", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: /Add domain/ }));
    await user.type(await screen.findByLabelText("Domain"), "b.example.com");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/node/acme-config",
        { acmedomain1: "domain=b.example.com", save_token: "v1.token01" },
      );
    });
  });

  // An order replaces the certificate: it asks first, then starts the task.
  it("orders only after the confirmation, then shows the task", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(
      await screen.findByRole("button", { name: /Order certificate now/ }),
    );
    expect(apiClient.post).not.toHaveBeenCalled();
    expect(
      screen.getByText(/changes its fingerprint\. Nexara pins/),
    ).toBeInTheDocument();
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      Array.from(dialog.querySelectorAll("button")).find(
        (b) => b.textContent === "Order certificate now",
      ) as HTMLElement,
    );

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/node/certificates/acme",
        { force: true },
      );
    });
    expect(await screen.findByTestId("task")).toBeInTheDocument();
  });
});
