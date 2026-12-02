import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { stubApi } from "@/test/fetch-stub";
import { UpdatesTab } from "./UpdatesTab";

const BASE = "/api/v1/pbs-servers/p1";
const pkg = (name: string) => ({
  Package: name,
  Title: `${name} package`,
  Description: "",
  Version: "2.0",
  OldVersion: "1.0",
  Priority: "optional",
  Section: "admin",
  Origin: "Debian",
  Arch: "amd64",
});

afterEach(() => {
  vi.unstubAllGlobals();
});

// PBS's Upgrade is a root shell, which Nexara's token is not: the tab lists
// what is pending, refreshes and shows versions as PBS's own window prints them
// (the running kernel after the package), and offers no way to upgrade.
it("lists the pending packages, shows PBS's versions and offers no Upgrade", async () => {
  grantPermissions("view:pbs", "manage:pbs");
  stubApi({
    "/api/v1/pbs-servers": { items: [], total: 0 },
    [`${BASE}/packages`]: { items: [pkg("libc6")], total: 1 },
    [`${BASE}/packages/versions`]: {
      items: [
        {
          ...pkg("proxmox-backup"),
          OldVersion: "4.2.14",
          ExtraInfo: "running kernel: 6.17.2-1-pve",
        },
        { ...pkg("proxmox-widget-toolkit"), OldVersion: "unknown" },
      ],
      total: 2,
    },
  });
  renderWithProviders(<UpdatesTab pbsId="p1" />);

  expect(await screen.findByText("libc6")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Refresh" })).toBeEnabled();
  expect(
    screen.queryByRole("button", { name: /Upgrade|Update this node/ }),
  ).toBeNull();
  expect(screen.getByText(/Upgrade from PBS's own shell/)).toBeInTheDocument();

  await userEvent.click(
    screen.getByRole("button", { name: "Package versions" }),
  );
  expect(
    await screen.findByText(
      /proxmox-backup: 4\.2\.14 \(running kernel: 6\.17\.2-1-pve\)/,
    ),
  ).toBeInTheDocument();
  expect(
    screen.getByText(/proxmox-widget-toolkit: not correctly installed/),
  ).toBeInTheDocument();
});

// A package's changelog is PBS's text; All changelogs is a newer call, and a
// server without it says so in the window instead of failing.
it("reads a package's changelog, and says when the server has no All changelogs", async () => {
  grantPermissions("view:pbs", "manage:pbs");
  stubApi({
    "/api/v1/pbs-servers": { items: [], total: 0 },
    [`${BASE}/packages`]: { items: [pkg("libc6")], total: 1 },
    [`${BASE}/packages/changelog?name=libc6&version=2.0`]: {
      changelog: "libc6 (2.0) trixie; urgency=medium",
    },
    [`${BASE}/packages/changelogs`]: { items: [], total: 0, offered: false },
  });
  renderWithProviders(<UpdatesTab pbsId="p1" />);

  await userEvent.click(
    await screen.findByRole("button", { name: "Changelog of libc6" }),
  );
  expect(
    await screen.findByText("libc6 (2.0) trixie; urgency=medium"),
  ).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");

  await userEvent.click(screen.getByRole("button", { name: "All changelogs" }));
  expect(
    await screen.findByText(/does not offer the changelogs/),
  ).toBeInTheDocument();
});
