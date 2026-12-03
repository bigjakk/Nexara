import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { GuestNotesPanel } from "./GuestNotesPanel";

const CLUSTER = "cccccccc-0000-0000-0000-000000000011";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("GuestNotesPanel", () => {
  it.each([
    ["vm", "vms"],
    ["ct", "containers"],
  ] as const)(
    "a %s's notes show as Markdown, and Save sends the description with the digest read for Edit",
    async (kind, coll) => {
      // The Markdown body is a lazy chunk: load it before rendering, so findBy's
      // one second is not spent waiting for it under a loaded full run.
      await import("@/components/MarkdownNotesBody");
      const config = `/api/v1/clusters/${CLUSTER}/${coll}/101/config`;
      const { sent } = stubApi({
        [config]: { description: "**stored** notes", digest: "d1" },
      });
      const user = setupUser();
      renderWithProviders(
        <GuestNotesPanel
          clusterId={CLUSTER}
          vmId="101"
          name="linux01"
          kind={kind}
          canEdit
        />,
      );
      expect(
        await screen.findByText("stored", { selector: "strong" }),
      ).toBeInTheDocument();

      await user.click(screen.getByRole("button", { name: "Edit notes" }));
      const box = await screen.findByRole("textbox", {
        name: "Edit notes of linux01",
      });
      expect(box).toHaveValue("**stored** notes");
      fill(box, "new notes");
      await user.click(screen.getByRole("button", { name: "Save" }));

      await vi.waitFor(() => {
        expect(sent).toContain(`PUT ${config}`);
      });
      expect(bodiesOf("PUT", config)).toEqual([
        { fields: { description: "new notes", digest: "d1" } },
      ]);
    },
  );

  it("says so, and opens no dialog, when the read for Edit fails", async () => {
    const config = `/api/v1/clusters/${CLUSTER}/vms/101/config`;
    let calls = 0;
    stubApi({}, {});
    const ok = new Response(
      JSON.stringify({ description: "kept", digest: "d1" }),
      {
        status: 200,
        headers: { "Content-Type": "application/json" },
      },
    );
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        const url =
          typeof input === "string"
            ? input
            : input instanceof URL
              ? input.href
              : input.url;
        if (url === "/api/v1/auth/refresh") {
          return Promise.resolve(new Response("{}", { status: 401 }));
        }
        expect(url).toBe(config);
        calls += 1;
        return Promise.resolve(
          calls === 1
            ? ok
            : new Response(JSON.stringify({ message: "node unreachable" }), {
                status: 502,
                headers: { "Content-Type": "application/json" },
              }),
        );
      }),
    );
    const user = setupUser();
    renderWithProviders(
      <GuestNotesPanel
        clusterId={CLUSTER}
        vmId="101"
        name="linux01"
        kind="vm"
        canEdit
      />,
    );
    await user.click(await screen.findByRole("button", { name: "Edit notes" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Edit did not open",
    );
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("offers no Edit to a user who cannot manage the guest", async () => {
    stubApi({
      [`/api/v1/clusters/${CLUSTER}/vms/101/config`]: { description: "x" },
    });
    renderWithProviders(
      <GuestNotesPanel
        clusterId={CLUSTER}
        vmId="101"
        name="linux01"
        kind="vm"
        canEdit={false}
      />,
    );
    await screen.findByText("x");
    expect(screen.queryByRole("button", { name: "Edit notes" })).toBeNull();
  });
});
