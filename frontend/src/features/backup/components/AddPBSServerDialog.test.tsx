import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { AddPBSServerDialog } from "./AddPBSServerDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

beforeEach(() => {
  vi.mocked(apiClient.list).mockResolvedValue([
    { id: "c1", name: "cluster01" },
  ]);
});

// Adding a server takes manage:pbs, and its first step (the certificate) an
// install-wide manage on cluster, pbs or veeam; a standalone server, the
// "None" cluster, takes manage:pbs install-wide.
it.each<[string, string[], string[], boolean, boolean]>([
  ["manage:pbs install-wide", ["manage:pbs"], ["manage:pbs"], true, true],
  [
    "manage:pbs on a cluster, manage:cluster install-wide",
    ["manage:pbs", "manage:cluster"],
    ["manage:cluster"],
    true,
    false,
  ],
  ["manage:pbs on a cluster only", ["manage:pbs"], [], false, false],
  ["manage:veeam alone", ["manage:veeam"], ["manage:veeam"], false, false],
])(
  "for a role holding %s",
  async (_, permissions, globalPermissions, offered, standalone) => {
    useAuthStore.setState({ user: null, permissions, globalPermissions });
    const user = setupUser();
    renderWithProviders(<AddPBSServerDialog />);

    const add = screen.queryByRole("button", { name: "Add PBS server" });
    expect(add !== null).toBe(offered);
    if (add === null) return;

    await user.click(add);
    expect(
      await screen.findByRole("option", { name: "cluster01" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "None" }) !== null).toBe(
      standalone,
    );
  },
);

// The registration check only warns: a server it finds fault with is saved
// by "Save anyway", and not before.
it("saves a server the check found fault with only after Save anyway", async () => {
  useAuthStore.setState({
    user: null,
    permissions: ["manage:pbs"],
    globalPermissions: ["manage:pbs"],
  });
  vi.mocked(apiClient.post).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.endsWith("/fetch-fingerprint")) {
      return Promise.resolve({ fingerprint: "AA:BB", self_signed: false });
    }
    if (p.endsWith("/pbs-servers/check")) {
      return Promise.resolve({
        reachable: false,
        authenticated: false,
        version: "",
        code: "unreachable", // said in the dialog's words, not the server's message
        message: "server wording",
        needs: [],
      });
    }
    return Promise.resolve({ id: "p1" });
  });
  const user = setupUser();
  renderWithProviders(<AddPBSServerDialog />);

  await user.click(screen.getByRole("button", { name: "Add PBS server" }));
  await user.type(await screen.findByLabelText("Server name"), "pbs01");
  await user.type(screen.getByLabelText("API URL"), "https://192.0.2.20:8007");
  await user.type(screen.getByLabelText("API token ID"), "nexara@pbs!token01");
  await user.type(screen.getByLabelText("API token secret"), "secret01");
  await user.click(screen.getByRole("button", { name: "Connect" }));
  await user.click(await screen.findByRole("button", { name: "Add server" }));

  expect(
    await screen.findByText("Could not connect to the PBS server."),
  ).toBeInTheDocument();
  const posted = () =>
    vi.mocked(apiClient.post).mock.calls.map((call) => String(call[0]));
  expect(posted().filter((p) => p.endsWith("/api/v1/pbs-servers"))).toEqual([]);

  await user.click(screen.getByRole("button", { name: "Save anyway" }));
  await vi.waitFor(() => {
    expect(
      posted().filter((p) => p.endsWith("/api/v1/pbs-servers")),
    ).toHaveLength(1);
  });
  // A trusted CA vouches for it, so it is not pinned.
  expect(apiClient.post).toHaveBeenLastCalledWith(
    "/api/v1/pbs-servers",
    expect.objectContaining({ tls_fingerprint: "" }),
  );
});
