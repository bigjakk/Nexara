import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { WakeNodeButton } from "./WakeNodeButton";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const WAKE = "POST /api/v1/clusters/c1/nodes/pve-02/wakeonlan";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  grantPermissions();
});

describe("WakeNodeButton", () => {
  it("is offered with manage:node and sends the wake, naming the MAC", async () => {
    grantPermissions("manage:node");
    const api = stubApi(
      {},
      { [WAKE]: { status: "ok", mac: "02:00:00:00:00:02" } },
    );
    renderWithProviders(<WakeNodeButton clusterId="c1" nodeName="pve-02" />);

    await setupUser().click(
      screen.getByRole("button", { name: "Wake-on-LAN" }),
    );
    await waitFor(() => {
      expect(api.writes()).toEqual([WAKE]);
    });
    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        "Wake-on-LAN packet sent for pve-02: 02:00:00:00:00:02",
      );
    });
  });

  it("is not offered without manage:node", () => {
    grantPermissions("view:node");
    renderWithProviders(<WakeNodeButton clusterId="c1" nodeName="pve-02" />);
    expect(screen.queryByRole("button", { name: "Wake-on-LAN" })).toBeNull();
  });
});
