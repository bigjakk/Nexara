import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { ChangeOwnerDialog } from "./ChangeOwnerDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const GROUP = {
  pbs_server_id: "p1",
  datastore: "datastore01",
  ns: "",
  backup_type: "vm",
  backup_id: "100",
  owner: "alice@pbs",
};

function mount() {
  grantPermissions("view:pbs", "view:backup");
  renderWithProviders(
    <ChangeOwnerDialog
      pbsId="p1"
      group={GROUP}
      groupSize={2}
      serverToken={undefined}
      suggestions={["bob@pbs"]}
      onClose={() => undefined}
    />,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("ChangeOwnerDialog", () => {
  it("offers PBS's users, then their tokens, then the list's owners", async () => {
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path) === "/api/v1/pbs-servers"
          ? []
          : [{ userid: "carol@pbs", tokens: [{ tokenid: "carol@pbs!token01" }] }],
      ),
    );
    mount();

    await waitFor(() => {
      expect(
        [...document.querySelectorAll("datalist option")].map((o) =>
          o.getAttribute("value"),
        ),
      ).toEqual(["carol@pbs", "carol@pbs!token01", "bob@pbs"]);
    });
  });

  it("still takes a typed owner when PBS's list cannot be read", async () => {
    const user = userEvent.setup();
    vi.mocked(apiClient.list).mockRejectedValue(new Error("refused"));
    mount();

    await user.type(screen.getByLabelText("New owner"), "dave@pbs");
    expect(screen.getByRole("button", { name: "Change owner" })).toBeEnabled();
  });
});
