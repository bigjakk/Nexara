import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { PBSNetworkTimeTab } from "./PBSNetworkTimeTab";
import { PBSNotesTab } from "./PBSNotesTab";
import { PBSOtherTab } from "./PBSOtherTab";

const ID = "p1";
const OPTIONS = `/api/v1/pbs-servers/${ID}/node/options`;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function reads(extra: Record<string, unknown>) {
  return {
    "/api/v1/pbs-servers": listOf([]),
    [`/api/v1/pbs-servers/${ID}/node-status`]: {
      version: "4.2",
      release: "14",
      repoid: "0123abcd",
      status: null,
    },
    ...extra,
  };
}

describe("PBS node options", () => {
  it("Notes show as Markdown and Save sends the text with the read's save token", async () => {
    grantPermissions("manage:pbs");
    stubApi(
      reads({
        [`/api/v1/pbs-servers/${ID}/node/notes`]: {
          description: "**stored** notes",
          save_token: "v1.tok",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSNotesTab pbsId={ID} />);
    expect(
      await screen.findByText("stored", { selector: "strong" }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Edit notes" }));
    const box = await screen.findByRole("textbox", {
      name: "Edit the server's notes",
    });
    expect(box).toHaveValue("**stored** notes");
    fill(box, "new notes");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", OPTIONS)).toEqual([
        { description: "new notes", save_token: "v1.tok" },
      ]);
    });
  });

  it("Other sends only what changed: an emptied option as a clear, the consent text as base64", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    stubApi(
      reads({
        [OPTIONS]: {
          config: {
            "email-from": "pbs@example.com",
            "http-proxy": "http://192.0.2.9:3128",
          },
          save_token: "v1.tok",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSOtherTab pbsId={ID} />);
    const email = await screen.findByLabelText("Email from address");
    fill(email, "");
    fill(screen.getByLabelText("Consent text"), "Authorised use ünly");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", OPTIONS)).toEqual([
        {
          "consent-text": btoa("Authorised use \xc3\xbcnly"),
          delete: ["email-from"],
          save_token: "v1.tok",
        },
      ]);
    });
  });
});

describe("PBS Network/Time", () => {
  it("DNS Save sends the changed keys, an emptied resolver as a clear, with the read's digest", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    const dns = `/api/v1/pbs-servers/${ID}/node/dns`;
    stubApi(
      reads({
        [`/api/v1/pbs-servers/${ID}/node/time`]: {
          timezone: "Etc/UTC",
          time: 1,
          localtime: 1,
        },
        [dns]: {
          config: {
            search: "example.com",
            dns1: "192.0.2.53",
            dns2: "192.0.2.54",
          },
          digest: "d1",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSNetworkTimeTab pbsId={ID} />);
    await user.click(
      await screen.findByRole("button", { name: "Edit DNS settings" }),
    );
    fill(await screen.findByLabelText("DNS server 2"), "");
    fill(screen.getByLabelText("DNS server 1"), "192.0.2.60");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", dns)).toEqual([
        { digest: "d1", dns1: "192.0.2.60", delete: ["dns2"] },
      ]);
    });
  });
});
