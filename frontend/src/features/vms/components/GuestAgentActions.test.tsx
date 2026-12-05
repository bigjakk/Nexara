import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { grantPermissions } from "@/test/permissions";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { GuestAgentActions } from "./GuestAgentActions";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const PASSWORD = "s3cr3t-Pa55word";

// What the card's reads get: the agent answers ping, and a frozen one says so.
function answerReads(freeze: "thawed" | "frozen" | null = "thawed") {
  vi.mocked(apiClient.get).mockImplementation((path: string) => {
    const command = path.split("/").pop();
    if (command === "ping") {
      return Promise.resolve({ running: true, result: {} });
    }
    if (command === "fsfreeze-status" && freeze !== null) {
      return Promise.resolve({ running: true, result: freeze });
    }
    return Promise.reject(
      new Error(`the guest agent refused ${String(command)}`),
    );
  });
}

async function open(name: RegExp) {
  const user = userEvent.setup();
  await user.click(
    await screen.findByRole("button", { name: "Guest agent actions" }),
  );
  await user.click(await screen.findByRole("menuitem", { name }));
  return user;
}

describe("GuestAgentActions", () => {
  it("asks before a freeze, then posts its route", async () => {
    grantPermissions("manage:vm", "execute:vm");
    vi.mocked(apiClient.post).mockResolvedValue({ running: true });
    answerReads();
    renderWithProviders(<GuestAgentActions clusterId="c1" vmId="v1" />);

    const user = await open(/Freeze filesystems/);
    expect(apiClient.post).not.toHaveBeenCalled();
    await user.click(
      await screen.findByRole("button", { name: "Freeze filesystems" }),
    );
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/vms/v1/agent/fsfreeze-freeze",
      );
    });
  });

  it("sends the password once and leaves it nowhere in the mutation cache", async () => {
    grantPermissions("manage:vm", "console:vm");
    answerReads();
    vi.mocked(apiClient.post).mockResolvedValue({ status: "ok" });
    const client = createTestQueryClient({ keepCache: true });
    renderWithProviders(<GuestAgentActions clusterId="c1" vmId="v1" />, {
      client,
    });

    const user = await open(/Set password/);
    await user.type(await screen.findByLabelText("User"), "alice");
    await user.type(screen.getByLabelText("New password"), PASSWORD);
    await user.click(screen.getByRole("button", { name: "Set password" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/vms/v1/agent/set-user-password",
        { username: "alice", password: PASSWORD, crypted: false },
      );
    });
    await waitFor(() => {
      expect(JSON.stringify(client.getMutationCache().getAll())).not.toContain(
        PASSWORD,
      );
    });
  });

  it("keeps Thaw reachable on a frozen guest whose agent refuses the card's reads", async () => {
    grantPermissions("manage:vm");
    // ping fails (refused), the freeze status still answers: frozen.
    vi.mocked(apiClient.get).mockImplementation((path: string) =>
      path.endsWith("/fsfreeze-status")
        ? Promise.resolve({ running: true, result: "frozen" })
        : Promise.reject(new Error("the guest agent refused")),
    );
    renderWithProviders(<GuestAgentActions clusterId="c1" vmId="v1" />);
    await userEvent
      .setup()
      .click(
        await screen.findByRole("button", { name: "Guest agent actions" }),
      );
    expect(
      await screen.findByRole("menuitem", { name: /Thaw filesystems/ }),
    ).toBeInTheDocument();
  });

  it("shows nothing to a caller who can neither manage nor power the VM", () => {
    grantPermissions("view:vm");
    answerReads();
    renderWithProviders(<GuestAgentActions clusterId="c1" vmId="v1" />);
    expect(
      screen.queryByRole("button", { name: "Guest agent actions" }),
    ).not.toBeInTheDocument();
  });
});
