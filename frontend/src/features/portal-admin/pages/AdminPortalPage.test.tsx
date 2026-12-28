import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { configure, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions, grantScopedPermissions } from "@/test/permissions";
import { useAuthStore } from "@/stores/auth-store";
import type { PortalSettings } from "@/types/api";
import { AdminPortalPage } from "./AdminPortalPage";

// A page of many controls: a lookup by role takes long under a loaded run.
configure({ asyncUtilTimeout: 5000 });

const SETTINGS = "/api/v1/portal-admin/settings";
const STORAGES = "/api/v1/clusters/c1/portal/backup-storages";

const settings: PortalSettings = {
  enabled: false,
  public_url: "",
  mail_channel_id: null,
  staff_channel_id: null,
  defaults: {
    snapshot_limit: 3,
    people_limit: 5,
    memory_snapshots: false,
    min_free_pct: 15,
    invite_days: 7,
    restore_limit: 3,
    restore_concurrency: 2,
    restore_bwlimit: 0,
    backup_limit: 4,
    backup_concurrency: 2,
    denied_permissions: [],
  },
  ready: { public_url: false, mail: false },
};

const channel = (id: string, type: string, enabled = true) => ({
  id,
  name: `${type}-${id}`,
  channel_type: type,
  enabled,
  updated_at: "2026-12-01T00:00:00Z",
  ...(type === "email"
    ? { summary: { host: "smtp.example.com", from: "nexara@example.com" } }
    : {}),
});

const machine = {
  id: "m1",
  cluster_id: "c1",
  cluster_name: "cluster01",
  vmid: 100,
  guest_id: "g1",
  guest_name: "linux01",
  kind: "vm",
  owner_email: "alice@example.com",
  owner_status: "invited",
  people_count: 2,
  state: "review_needed",
  suspended: true,
  restore_attention_at: "2026-12-11T10:05:00Z",
};

function stub(
  writes: Record<string, unknown> = {},
  saved: Partial<PortalSettings> = {},
) {
  return stubApi(
    {
      [SETTINGS]: { ...settings, ...saved },
      "/api/v1/notification-channels": listOf([
        channel("a", "email"),
        channel("b", "webhook"),
        channel("c", "email", false),
      ]),
      "/api/v1/portal-admin/machines": listOf([machine]),
      "/api/v1/clusters": listOf([{ id: "c1", name: "cluster01" }]),
      [STORAGES]: listOf([
        {
          storage: "store01",
          type: "dir",
          shared: true,
          chosen: true,
          target: false,
        },
        {
          storage: "store02",
          type: "pbs",
          shared: false,
          chosen: false,
          target: false,
        },
        {
          storage: "store09",
          type: "",
          shared: false,
          chosen: true,
          missing: true,
        },
      ]),
    },
    writes,
  );
}

beforeEach(() => {
  grantPermissions("manage:portal");
});

afterEach(() => {
  vi.unstubAllGlobals();
  useAuthStore.setState({ permissions: [], globalPermissions: [] });
});

describe("AdminPortalPage", () => {
  it("lists the handed-over guests with their owner status and state", async () => {
    stub();
    renderWithProviders(<AdminPortalPage />);
    const row = (await screen.findByText("linux01")).closest(
      "tr",
    ) as HTMLElement;
    expect(within(row).getByText("alice@example.com")).toBeInTheDocument();
    expect(within(row).getByText("Invited")).toBeInTheDocument();
    expect(within(row).getByText("Needs review")).toBeInTheDocument();
    expect(within(row).getByText("Suspended")).toBeInTheDocument();
    expect(within(row).getByText("Needs attention")).toBeInTheDocument();
    expect(within(row).getByRole("link", { name: "linux01" })).toHaveAttribute(
      "href",
      "/inventory/vm/c1/g1",
    );
  });

  it("detaches a guest from its row, once confirmed", async () => {
    const api = stub();
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    await user.click(
      await screen.findByRole("button", { name: "Detach linux01" }),
    );
    expect(api.writes()).toEqual([]);
    const dialog = screen.getByRole("alertdialog", {
      name: "Detach linux01 from the portal?",
    });
    await user.click(within(dialog).getByRole("button", { name: "Detach" }));
    await waitFor(() => {
      expect(api.writes()).toEqual([
        "DELETE /api/v1/clusters/c1/guests/100/portal",
      ]);
    });
  });

  it("offers only enabled email channels, and saves the access settings", async () => {
    const api = stub({ [`PUT ${SETTINGS}`]: settings });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);

    await user.click(await screen.findByLabelText("Portal enabled"));
    await user.type(
      screen.getByLabelText("Portal address"),
      "https://portal.example.com",
    );
    await user.click(screen.getByLabelText("Mail channel"));
    const options = screen.getAllByRole("option").map((o) => o.textContent);
    // Each shows where its mail goes.
    expect(options).toEqual([
      "None",
      "email-a (nexara@example.com · smtp.example.com)",
    ]);
    await user.click(screen.getByRole("option", { name: /^email-a/ }));
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(0) as HTMLElement,
    );

    await waitFor(() => {
      expect(api.writes()).toEqual([`PUT ${SETTINGS}`]);
    });
    expect(bodiesOf("PUT", SETTINGS)).toEqual([
      {
        enabled: true,
        public_url: "https://portal.example.com",
        mail_channel_id: "a",
        mail_channel_updated_at: "2026-12-01T00:00:00Z",
      },
    ]);
  });

  it("warns that nobody is told, and saves any enabled channel as the staff one", async () => {
    stub({ [`PUT ${SETTINGS}`]: settings });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);

    expect(
      await screen.findByText(
        "Nobody is told when a customer's machine needs you.",
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByLabelText("Tell staff through"));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "None",
      "email-a",
      "webhook-b",
    ]);
    await user.click(screen.getByRole("option", { name: "webhook-b" }));
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(0) as HTMLElement,
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", SETTINGS)).toEqual([
        expect.objectContaining({
          staff_channel_id: "b",
          staff_channel_updated_at: "2026-12-01T00:00:00Z",
        }),
      ]);
    });
  });

  // The server refuses a disabled channel, so an unchanged one must not ride along.
  it("warns of saved channels since disabled, and saves past them", async () => {
    const api = stub(
      { [`PUT ${SETTINGS}`]: settings },
      { mail_channel_id: "c", staff_channel_id: "c" },
    );
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);

    expect(
      await screen.findByText(
        "Nobody is told when a customer's machine needs you.",
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByLabelText("Portal enabled"));
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(0) as HTMLElement,
    );
    await waitFor(() => {
      expect(api.writes()).toEqual([`PUT ${SETTINGS}`]);
    });
    expect(bodiesOf("PUT", SETTINGS)).toEqual([
      { enabled: true, public_url: "" },
    ]);
  });

  // The server stores the address without its trailing slash; the form
  // follows, so it is not left dirty (Save on, the test email held).
  it("settles on the stored form after a save", async () => {
    stub({
      [`PUT ${SETTINGS}`]: {
        ...settings,
        public_url: "https://portal.example.com",
      },
    });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    await user.type(
      await screen.findByLabelText("Portal address"),
      "https://portal.example.com/",
    );
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(0) as HTMLElement,
    );
    await waitFor(() => {
      expect(screen.getByLabelText("Portal address")).toHaveValue(
        "https://portal.example.com",
      );
    });
    expect(
      screen.getByRole("button", { name: "Send a test email" }),
    ).toBeEnabled();
    expect(
      screen.getAllByRole("button", { name: "Save" }).at(0),
    ).toBeDisabled();
  });

  it("shows a 422's details beside the field they name", async () => {
    stub({
      [`PUT ${SETTINGS}`]: () =>
        new Response(
          JSON.stringify({
            error: "invalid_settings",
            message: "Check the settings.",
            details: { "defaults.min_free_pct": "At most 90." },
          }),
          { status: 422, headers: { "Content-Type": "application/json" } },
        ),
    });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    const field = await screen.findByLabelText("Minimum free space (%)");
    await user.clear(field);
    await user.type(field, "95");
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(1) as HTMLElement,
    );
    expect(await screen.findByText("At most 90.")).toBeInTheDocument();
  });

  it("asks before saving a plain-http address, then resends with the flag", async () => {
    let asked = 0;
    stub({
      [`PUT ${SETTINGS}`]: () =>
        asked++ === 0
          ? new Response(
              JSON.stringify({
                error: "insecure_url_confirmation_required",
                message: "http",
              }),
              { status: 422, headers: { "Content-Type": "application/json" } },
            )
          : new Response(
              JSON.stringify({ ...settings, public_url: "http://192.0.2.10" }),
              { status: 200, headers: { "Content-Type": "application/json" } },
            ),
    });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    await user.type(
      await screen.findByLabelText("Portal address"),
      "http://192.0.2.10",
    );
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(0) as HTMLElement,
    );
    await user.click(
      await screen.findByRole("button", { name: "Save anyway" }),
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", SETTINGS).at(-1)).toMatchObject({
        public_url: "http://192.0.2.10",
        allow_insecure_url: true,
      });
    });
    expect(bodiesOf("PUT", SETTINGS)[0]).not.toHaveProperty(
      "allow_insecure_url",
    );
  });

  it("saves the defaults as a group", async () => {
    grantPermissions("manage:portal", "manage:storage");
    stub({ [`PUT ${SETTINGS}`]: settings });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    const days = await screen.findByLabelText("Invite lifetime (days)");
    await user.clear(days);
    await user.type(days, "14");
    const people = screen.getByLabelText("People per machine");
    await user.clear(people);
    await user.type(people, "2");
    const restores = screen.getByLabelText("Restores a day");
    await user.clear(restores);
    await user.type(restores, "4");
    const atOnce = screen.getByLabelText("Restores at once per cluster");
    await user.clear(atOnce);
    await user.type(atOnce, "5");
    const bw = screen.getByLabelText("Restore bandwidth limit");
    await user.clear(bw);
    await user.type(bw, "51200");
    const kept = screen.getByLabelText("Backups kept per machine");
    await user.clear(kept);
    await user.type(kept, "9");
    const backupsAtOnce = screen.getByLabelText(
      "Customer backups at once per cluster",
    );
    await user.clear(backupsAtOnce);
    await user.type(backupsAtOnce, "3");
    await user.click(screen.getByRole("switch", { name: "Activity" }));
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(1) as HTMLElement,
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", SETTINGS)).toEqual([
        {
          defaults: {
            snapshot_limit: 3,
            people_limit: 2,
            memory_snapshots: false,
            min_free_pct: 15,
            invite_days: 14,
            restore_limit: 4,
            restore_concurrency: 5,
            restore_bwlimit: 51200,
            backup_limit: 9,
            backup_concurrency: 3,
            denied_permissions: ["activity.read"],
          },
        },
      ]);
    });
  });

  // The server asks manage:storage install-wide for a new limit: without it the
  // field is held, and a save of the other defaults leaves it out.
  it("holds the restore bandwidth limit without manage:storage on the whole install", async () => {
    grantScopedPermissions({
      installWide: ["manage:portal"],
      onCluster: ["manage:storage"],
    });
    stub({ [`PUT ${SETTINGS}`]: settings });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    expect(
      await screen.findByLabelText("Restore bandwidth limit"),
    ).toBeDisabled();
    expect(
      screen.getByText(
        "Changing it needs manage:storage across the whole install.",
      ),
    ).toBeInTheDocument();
    const days = screen.getByLabelText("Invite lifetime (days)");
    await user.clear(days);
    await user.type(days, "14");
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(1) as HTMLElement,
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", SETTINGS)[0]).toHaveProperty(
        "defaults.invite_days",
        14,
      );
    });
    expect(bodiesOf("PUT", SETTINGS)[0]).not.toHaveProperty(
      "defaults.restore_bwlimit",
    );
  });

  it("lists a cluster's backup storages, warns about a missing one and saves the ticks", async () => {
    grantPermissions(
      "manage:portal",
      "manage:backup",
      "delete:vm",
      "delete:container",
    );
    stub({ [`PUT ${STORAGES}`]: listOf([]) });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    expect(
      await screen.findByText("Backups customers can restore"),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("checkbox", { name: "store01" }),
    ).toBeChecked();
    expect(screen.getByText("dir · shared")).toBeInTheDocument();
    expect(screen.getByText("pbs · on one node")).toBeInTheDocument();
    expect(
      screen.getByText("No longer a backup storage of this cluster"),
    ).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "store09" })).toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "store09" }));
    await user.click(screen.getByRole("checkbox", { name: "store02" }));
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(-1) as HTMLElement,
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", STORAGES)).toEqual([
        { storages: ["store01", "store02"], target: "" },
      ]);
    });
  });

  it("marks one chosen storage as the customer backup target, and warns", async () => {
    grantPermissions(
      "manage:portal",
      "manage:backup",
      "delete:vm",
      "delete:container",
    );
    stub({ [`PUT ${STORAGES}`]: listOf([]) });
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    await screen.findByRole("checkbox", { name: "store01" });
    // A storage that left the cluster can't become the target: the server refuses it.
    expect(screen.getByRole("radio", { name: "store09" })).toBeDisabled();
    expect(screen.queryByText(/may prune your own backups/)).toBeNull();
    await user.click(screen.getByRole("radio", { name: "store01" }));
    expect(screen.getByText(/may prune your own backups/)).toBeInTheDocument();
    await user.click(
      screen.getAllByRole("button", { name: "Save" }).at(-1) as HTMLElement,
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", STORAGES)).toEqual([
        { storages: ["store01", "store09"], target: "store01" },
      ]);
    });
  });

  it("offers Save on the storages only to a caller who holds every grant", async () => {
    grantPermissions("manage:portal", "manage:backup", "delete:vm");
    stub();
    renderWithProviders(<AdminPortalPage />);
    await screen.findByRole("checkbox", { name: "store01" });
    expect(screen.getAllByRole("button", { name: "Save" })).toHaveLength(2);
  });

  // Its guest page is gone with it, so the handover opens here.
  it("opens the handover of a guest that is not there, and closes once it is detached", async () => {
    const PORTAL = "/api/v1/clusters/c1/guests/101/portal";
    let detached = false;
    stubApi(
      {
        [SETTINGS]: settings,
        "/api/v1/portal-admin/machines": () =>
          new Response(
            JSON.stringify(
              listOf([
                machine,
                ...(detached
                  ? []
                  : [
                      {
                        ...machine,
                        id: "m2",
                        vmid: 101,
                        guest_id: null,
                        guest_name: "linux02",
                        kind: "container",
                        state: "unavailable",
                      },
                    ]),
              ]),
            ),
            { headers: { "Content-Type": "application/json" } },
          ),
        [PORTAL]: {
          handed_over: true,
          machine: {
            id: "m2",
            state: "unavailable",
            people_limit: 5,
            denied_permissions: [],
            backup_schedule: "off",
            backup_next_at: null,
            restore_attention_at: null,
          },
          owner: {
            user_id: "u1",
            email: "alice@example.com",
            display_name: "",
            status: "active",
          },
        },
      },
      {
        [`DELETE ${PORTAL}`]: () => {
          detached = true;
          return new Response(null, { status: 204 });
        },
      },
    );
    const user = userEvent.setup();
    renderWithProviders(<AdminPortalPage />);
    // linux01, in review, has a page; linux02 has none to link to.
    const manage = await screen.findByRole("button", { name: /^Manage/ });
    expect(screen.queryByRole("link", { name: "linux02" })).toBeNull();
    await user.click(manage);
    const dialog = screen.getByRole("dialog", { name: "linux02" });
    await user.click(
      await within(dialog).findByRole("button", { name: "Detach" }),
    );
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Detach",
      }),
    );
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(screen.queryByText("linux02")).toBeNull();
  });

  // Each channel has its own test, which says where it went or why it did not, and which waits for
  // Save while another channel is picked.
  it.each([
    [
      "Mail channel",
      "Send a test email",
      "test-mail",
      200,
      { sent: true, sent_to: "alice@example.com" },
      /^Sent to alice@example\.com\./,
    ],
    [
      "Tell staff through",
      "Send a test notice",
      "test-notice",
      200,
      { sent: true, sent_to: "email-a" },
      /^Sent through email-a\./,
    ],
    [
      "Tell staff through",
      "Send a test notice",
      "test-notice",
      502,
      { error: "send_failed", message: "Not delivered: timed out" },
      /timed out/,
    ],
  ])(
    "%s: %s answered on %s with %i is reported",
    async (label, button, path, status, body, sentence) => {
      const api = stub(
        {
          [`POST ${SETTINGS}/${path}`]: () =>
            new Response(JSON.stringify(body), {
              status,
              headers: { "Content-Type": "application/json" },
            }),
        },
        { mail_channel_id: "a", staff_channel_id: "a" },
      );
      const user = userEvent.setup();
      renderWithProviders(<AdminPortalPage />);
      await user.click(await screen.findByRole("button", { name: button }));
      expect(await screen.findByText(sentence)).toBeInTheDocument();
      expect(api.writes()).toEqual([`POST ${SETTINGS}/${path}`]);

      await user.click(screen.getByLabelText(label));
      await user.click(screen.getByRole("option", { name: "None" }));
      expect(screen.getByRole("button", { name: button })).toBeDisabled();
      expect(screen.queryByText(sentence)).not.toBeInTheDocument();
    },
  );
});
