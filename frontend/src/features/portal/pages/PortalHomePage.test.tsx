import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { machine, restore } from "../portal.fixtures";
import { PortalHomePage } from "./PortalHomePage";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("PortalHomePage", () => {
  it("lists the machines with their state, usage and who owns them", async () => {
    stubApi({
      "/api/v1/portal/machines": listOf([
        machine({ id: "a", name: "linux01" }),
        machine({ id: "b", name: "", state: "stopped", is_owner: false }),
        machine({
          id: "c",
          name: "linux03",
          state: "review",
          available: false,
        }),
      ]),
    });
    renderWithProviders(<PortalHomePage />);

    expect(await screen.findByText("linux01")).toBeInTheDocument();
    expect(screen.getByText("Unnamed machine")).toBeInTheDocument();
    expect(screen.getByText("Shared with you")).toBeInTheDocument();
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.getByText("Stopped")).toBeInTheDocument();
    expect(screen.getByText("Being checked")).toBeInTheDocument();
    // Only the running machine shows its bars.
    expect(screen.getAllByRole("progressbar")).toHaveLength(2);
    expect(screen.getByRole("link", { name: /linux01/ })).toHaveAttribute(
      "href",
      "/portal/machines/a",
    );
  });

  it("shows a suspended machine as suspended, without usage", async () => {
    stubApi({
      "/api/v1/portal/machines": listOf([machine({ suspended: true })]),
    });
    renderWithProviders(<PortalHomePage />);
    expect(await screen.findByText("Suspended")).toBeInTheDocument();
    expect(screen.queryByText("Running")).toBeNull();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });

  it("says that a container its restore removed is gone", async () => {
    stubApi({
      "/api/v1/portal/machines": listOf([
        machine({
          kind: "container",
          state: "unavailable",
          available: false,
          gone: restore({
            state: "failed",
            outcome: "failed_gone",
            attention: true,
          }),
        }),
      ]),
    });
    renderWithProviders(<PortalHomePage />);
    expect(
      await screen.findByText(/the machine is gone for now/),
    ).toBeInTheDocument();
  });

  it("keeps the list when a poll fails", async () => {
    let calls = 0;
    stubApi({
      "/api/v1/portal/machines": () =>
        ++calls === 1
          ? new Response(JSON.stringify(listOf([machine()])), {
              headers: { "Content-Type": "application/json" },
            })
          : new Response("{}", { status: 500 }),
    });
    const { queryClient } = renderWithProviders(<PortalHomePage />);
    await screen.findByText("linux01");
    await queryClient.refetchQueries({ queryKey: ["portal", "machines"] });
    expect(await screen.findByText(/Could not refresh/)).toBeInTheDocument();
    expect(screen.getByText("linux01")).toBeInTheDocument();
  });

  it.each([
    ["no machines", listOf([]), "No machines yet."],
    [
      "the portal off",
      () => new Response("{}", { status: 404 }),
      "The portal is not available.",
    ],
    [
      "a failed read",
      () => new Response("{}", { status: 500 }),
      "Could not load your machines.",
    ],
  ])("says so for %s", async (_n, answer, text) => {
    stubApi({ "/api/v1/portal/machines": answer });
    renderWithProviders(<PortalHomePage />);
    expect(await screen.findByText(text)).toBeInTheDocument();
  });
});
