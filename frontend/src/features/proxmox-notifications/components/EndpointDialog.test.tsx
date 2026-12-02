import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { pveNotifySource } from "../api/notify-queries";
import { EndpointDialog } from "./EndpointDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const SOURCE = pveNotifySource(
  CLUSTER,
  { webhook: true, expressions: false, defaultMailAuthor: "Proxmox VE" },
  true,
);

describe("EndpointDialog on an SMTP endpoint", () => {
  // The password is write-only: the field opens empty, moving the server without
  // typing it is stopped here, and typing it sends it with the change alone.
  it("never prefills the password and asks for it when the server moves", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({
      name: "smtp01",
      type: "smtp",
      server: "192.0.2.25",
      mode: "tls",
      username: "alice",
      "from-address": "nexara@example.com",
      mailto: ["a@example.com"],
      digest: "d1",
    });
    vi.mocked(apiClient.put).mockResolvedValue({});
    renderWithProviders(
      <EndpointDialog
        source={SOURCE}
        target={{ mode: "edit", type: "smtp", name: "smtp01" }}
        onClose={() => undefined}
      />,
    );

    const password = await screen.findByLabelText("Password");
    expect(password).toHaveValue("");
    expect(password).toHaveAttribute("placeholder", "Unchanged");
    const server = screen.getByLabelText("Server");
    await userEvent.clear(server);
    await userEvent.type(server, "192.0.2.26");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(apiClient.put).not.toHaveBeenCalled();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Enter the password again",
    );

    await userEvent.type(password, "hunter2");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(apiClient.put).toHaveBeenCalledWith(
      `/api/v1/clusters/${CLUSTER}/notifications/endpoints/smtp/smtp01`,
      { server: "192.0.2.26", password: "hunter2", digest: "d1" },
    );
  });
});
