import { afterEach, describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions, grantScopedPermissions } from "@/test/permissions";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { toast } from "sonner";
import { EditClusterDialog } from "./EditClusterDialog";
import type { ClusterResponse } from "@/types/api";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedPut = vi.mocked(apiClient.put);
const mockedGet = vi.mocked(apiClient.get);
const mockedPost = vi.mocked(apiClient.post);

const CLUSTER = {
  id: "cluster-1",
  name: "cluster02",
  api_url: "https://pve.example.com:8006",
  token_id: "nexara@pve!token",
  tls_fingerprint: "AA:BB:CC:DD",
} as unknown as ClusterResponse;

function sshResetRefusal() {
  return new ApiClientError(422, {
    error: "ssh_trust_reset_confirm_required",
    message:
      "Node addresses are learned from this API, so the stored SSH credential and every pinned host key were entrusted to machines this cluster is leaving.",
    details: { clears_ssh_credential: true, clears_pinned_hosts: 2 },
  });
}

function render() {
  renderWithProviders(
    <EditClusterDialog cluster={CLUSTER} open onOpenChange={() => undefined} />,
  );
  return userEvent.setup();
}

async function moveAddressAndSave(user: ReturnType<typeof userEvent.setup>) {
  const apiUrl = screen.getByLabelText(/api url/i);
  await user.clear(apiUrl);
  await user.type(apiUrl, "https://pve2.example.com:8006");
  await user.type(screen.getByLabelText(/token secret/i), "re-typed-secret");
  await user.click(screen.getByRole("button", { name: /^save$/i }));
}

describe("EditClusterDialog SSH trust reset", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    // The SSH credentials lookup needs manage:ssh_credentials. Default to the
    // caller NOT having it, which is the case that used to dead-end.
    mockedGet.mockRejectedValue(
      new ApiClientError(403, { error: "forbidden", message: "denied" }),
    );
  });

  // The confirmation is driven by the server's refusal, not by a query the
  // caller may not be permitted to make. Driving it from the query left a
  // manage:cluster holder without manage:ssh_credentials staring at a 422 with
  // no control anywhere that could satisfy it — address changes were
  // impossible from the UI for that role.
  it("offers the confirm even when the SSH credentials query is forbidden", async () => {
    mockedPut.mockRejectedValueOnce(sshResetRefusal());
    const user = render();

    await moveAddressAndSave(user);

    expect(
      await screen.findByRole("button", { name: /clear ssh trust and save/i }),
    ).toBeInTheDocument();
  });

  it("re-submits with the acknowledgement once confirmed", async () => {
    mockedPut.mockRejectedValueOnce(sshResetRefusal());
    const user = render();

    await moveAddressAndSave(user);

    const first = mockedPut.mock.calls[0];
    if (first === undefined) throw new Error("expected a first PUT");
    expect(first[1]).not.toHaveProperty("acknowledge_ssh_trust_reset");

    mockedPut.mockResolvedValueOnce({ cluster: CLUSTER });
    await user.click(
      await screen.findByRole("button", { name: /clear ssh trust and save/i }),
    );

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledTimes(2);
    });
    const second = mockedPut.mock.calls[1];
    if (second === undefined) throw new Error("expected a second PUT");
    expect(second[1]).toMatchObject({
      api_url: "https://pve2.example.com:8006",
      acknowledge_ssh_trust_reset: true,
    });
  });

  // Attaching the acknowledgement pre-emptively would make the backend gate
  // decorative — the operator would never see what they were accepting.
  it("never sends the acknowledgement unprompted", async () => {
    mockedPut.mockResolvedValueOnce({ cluster: CLUSTER });
    const user = render();

    await moveAddressAndSave(user);

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledTimes(1);
    });
    const call = mockedPut.mock.calls[0];
    if (call === undefined) throw new Error("expected a PUT");
    expect(call[1]).not.toHaveProperty("acknowledge_ssh_trust_reset");
  });

  it("backs out of the confirm without saving", async () => {
    mockedPut.mockRejectedValueOnce(sshResetRefusal());
    const user = render();

    await moveAddressAndSave(user);
    const confirmButton = await screen.findByRole("button", {
      name: /clear ssh trust and save/i,
    });

    // The Cancel inside the warning panel, not the dialog's own footer button.
    const panel = screen.getByTestId("confirm-required-warning");
    expect(panel).toContainElement(confirmButton);
    await user.click(within(panel).getByRole("button", { name: /^cancel$/i }));

    expect(
      screen.queryByRole("button", { name: /clear ssh trust and save/i }),
    ).not.toBeInTheDocument();
    // Still the single refused attempt — backing out must not re-submit.
    expect(mockedPut).toHaveBeenCalledTimes(1);
  });

  // The confirm panel is mounted while the acknowledged re-submit is in flight,
  // and the error banner is gated on the panel being absent. A non-gate failure
  // on that second attempt therefore had nowhere to go — and that failure can
  // be a 500 raised AFTER the SSH credential was already deleted, which is the
  // one outcome the operator most needs to be told about.
  it("surfaces a non-gate failure on the acknowledged re-submit", async () => {
    mockedPut.mockRejectedValueOnce(sshResetRefusal());
    const user = render();

    await moveAddressAndSave(user);
    const confirmButton = await screen.findByRole("button", {
      name: /clear ssh trust and save/i,
    });

    mockedPut.mockRejectedValueOnce(
      new ApiClientError(500, {
        error: "internal",
        message: "Failed to clear cluster SSH credentials",
      }),
    );
    await user.click(confirmButton);

    expect(
      await screen.findByText(/failed to clear cluster ssh credentials/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByTestId("confirm-required-warning"),
    ).not.toBeInTheDocument();
  });
});

// The dialog is given whether an SSH credential is set and nothing of it.
describe("EditClusterDialog stored credentials", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockedGet.mockResolvedValue({ configured: true });
  });

  it("asks only whether an SSH credential is set", async () => {
    const user = render();
    const apiUrl = screen.getByLabelText(/api url/i);
    await user.clear(apiUrl);
    await user.type(apiUrl, "https://pve2.example.com:8006");

    expect(
      await screen.findByText(/ssh credential will be cleared/i),
    ).toBeInTheDocument();
    expect(mockedGet.mock.calls.map((c) => c[0])).toEqual([
      "/api/v1/clusters/cluster-1/ssh-credentials/configured",
    ]);
  });
});

describe("EditClusterDialog after a save", () => {
  // The save closes the dialog, so the warning it drew for an unreachable
  // cluster could never be seen: it is a toast now.
  it("warns that the saved cluster could not be reached", async () => {
    vi.clearAllMocks();
    mockedGet.mockResolvedValue([]);
    mockedPut.mockResolvedValueOnce({
      cluster: CLUSTER,
      connectivity: { reachable: false, message: "connection refused" },
    });
    const user = render();

    await moveAddressAndSave(user);

    await waitFor(() => {
      expect(toast.warning).toHaveBeenCalledWith(
        "Saved cluster cluster02, but Nexara could not reach it: connection refused. Check the API URL and the token.",
      );
    });
  });
});

// Re-fetching the certificate takes manage:cluster, manage:pbs or manage:veeam
// install-wide: manage:cluster on this cluster alone, which saves, does not.
describe("EditClusterDialog Re-fetch certificate", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockedGet.mockResolvedValue({ configured: false });
  });

  afterEach(() => {
    grantPermissions();
  });

  it.each([
    { global: [] as string[], offered: false },
    { global: ["manage:cluster"], offered: true },
    { global: ["manage:pbs"], offered: true },
    { global: ["manage:veeam"], offered: true },
  ])(
    "with manage:cluster on the cluster and $global install-wide: $offered",
    ({ global, offered }) => {
      grantScopedPermissions({
        installWide: global,
        onCluster: ["manage:cluster"],
      });
      render();

      expect(
        screen.queryByRole("button", { name: "Re-fetch certificate" }) !== null,
      ).toBe(offered);
      // Without it the section says what re-fetching takes, as it is where the
      // server points a changed certificate.
      expect(
        screen.queryByText(/Re-fetching the certificate needs/) !== null,
      ).toBe(!offered);
    },
  );

  // Accepting one address's certificate must not carry over to another's.
  it("asks again for the certificate of a changed address", async () => {
    grantPermissions("manage:cluster");
    mockedPost
      .mockResolvedValueOnce({ fingerprint: "11:22", self_signed: false })
      .mockResolvedValueOnce({ fingerprint: "33:44", self_signed: true });
    const user = render();
    const refetch = screen.getByRole("button", {
      name: "Re-fetch certificate",
    });
    await user.click(refetch);
    await screen.findByText("Trusted certificate");
    await user.type(screen.getByLabelText(/api url/i), "0");
    expect(screen.queryByText("Trusted certificate")).not.toBeInTheDocument();
    await user.click(refetch);
    expect(await screen.findByLabelText(/i have verified/i)).not.toBeChecked();
    expect(screen.getByRole("button", { name: /^save$/i })).toBeDisabled();
  });

  // The stored token was saved for the pinned certificate too, as the server
  // holds; and one a trusted CA vouches for ends the pin.
  it("ends the pin for a trusted certificate, with the token secret", async () => {
    grantPermissions("manage:cluster");
    mockedPost.mockResolvedValue({
      fingerprint: "11:22:33:44",
      self_signed: false,
    });
    const user = render();

    await user.click(
      screen.getByRole("button", { name: "Re-fetch certificate" }),
    );

    await waitFor(() => {
      expect(screen.getByLabelText(/token secret/i)).toBeRequired();
    });
    mockedPut.mockResolvedValue({});
    await user.type(screen.getByLabelText(/token secret/i), "secret01");
    await user.click(screen.getByRole("button", { name: /^save$/i }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledWith(`/api/v1/clusters/${CLUSTER.id}`, {
        token_secret: "secret01",
        tls_fingerprint: "",
      });
    });
  });
});
