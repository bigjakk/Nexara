import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { SDNRevertDialog } from "./SDNRevertDialog";

const CLUSTER = "c1";
const API = `/api/v1/clusters/${CLUSTER}`;

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SDNRevertDialog", () => {
  it("lists what is pending and posts its fingerprint once the word is typed", async () => {
    const api = stubApi({
      [API]: { id: CLUSTER, pve_version: "9.2" },
      [`${API}/sdn/pending`]: {
        pending: { zones: [{ id: "zone01", state: "new" }] },
        fingerprint: "fp01",
      },
      [`POST ${API}/sdn/rollback`]: { status: "ok" },
    });
    const user = setupUser();
    renderWithProviders(<SDNRevertDialog clusterId={CLUSTER} />);
    await user.click(await screen.findByRole("button", { name: "Revert" }));
    expect(await screen.findByText("zones: zone01 (new)")).toBeInTheDocument();
    const confirm = screen.getByRole("button", { name: "Revert changes" });
    expect(confirm).toBeDisabled();
    await user.type(screen.getByRole("textbox"), "revert");
    await user.click(confirm);
    await vi.waitFor(() => {
      expect(api.sent).toContain(`POST ${API}/sdn/rollback`);
    });
    expect(bodiesOf("POST", `${API}/sdn/rollback`)).toEqual([
      { confirm: "fp01" },
    ]);
  });

  it("is not offered on a release before 9.0", async () => {
    stubApi({ [API]: { id: CLUSTER, pve_version: "8.4" } });
    renderWithProviders(<SDNRevertDialog clusterId={CLUSTER} />);
    await vi.waitFor(() => {
      expect(
        screen.queryByRole("button", { name: "Revert" }),
      ).not.toBeInTheDocument();
    });
  });
});
