import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { AlertRuleForm } from "./AlertRuleForm";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);

// The body every case shares, so each test asserts only what it varies.
const commonFields = {
  name: "My rule",
  description: undefined,
  severity: "warning",
  metric: "cpu_usage",
  operator: ">",
  threshold: 90,
  duration_seconds: 300,
  cluster_id: "cluster-1",
  cooldown_seconds: 3600,
  escalation_chain: undefined,
  message_template: undefined,
};

beforeEach(() => {
  vi.clearAllMocks();
  useAuthStore.setState({ globalPermissions: [] });
  mockedList.mockImplementation((path: string) =>
    path.endsWith("/nodes")
      ? Promise.resolve([{ id: "node-1", name: "pve1" }] as never)
      : Promise.resolve([
          { id: "cluster-1", name: "Lab" },
          { id: "cluster-2", name: "Prod" },
        ] as never),
  );
  mockedPost.mockResolvedValue({});
});

async function openForm() {
  const user = userEvent.setup();
  renderWithProviders(<AlertRuleForm />);
  await user.click(screen.getByRole("button", { name: /Create Rule/i }));
  await user.type(screen.getByLabelText("Name"), "My rule");
  return user;
}

async function pickOption(
  user: ReturnType<typeof userEvent.setup>,
  selectName: string,
  optionName: string | RegExp,
) {
  await user.click(screen.getByRole("combobox", { name: selectName }));
  await user.click(await screen.findByRole("option", { name: optionName }));
}

function submitButton() {
  // The dialog trigger shares this name; the submit button is the one inside.
  return within(screen.getByRole("dialog")).getByRole("button", {
    name: "Create rule",
  });
}

describe("AlertRuleForm", () => {
  it("creates a cluster-scoped rule once a cluster is chosen", async () => {
    const user = await openForm();
    expect(submitButton()).toBeDisabled();

    await pickOption(user, "Cluster", "Lab");
    expect(submitButton()).toBeEnabled();
    await user.click(submitButton());

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    // Exact body: the backend rejects a scope whose binding is missing, so a
    // silently dropped cluster_id would 400 in production, not here.
    expect(mockedPost).toHaveBeenCalledWith("/api/v1/alert-rules", {
      ...commonFields,
      scope_type: "cluster",
      node_id: undefined,
      vm_vmid: undefined,
    });
  });

  it("blocks submit until a VM scope has a valid VMID", async () => {
    const user = await openForm();
    await pickOption(user, "Cluster", "Lab");
    await pickOption(user, "Scope", "VM");

    // A VM-scoped rule with no VMID is one the engine can never evaluate.
    expect(submitButton()).toBeDisabled();

    // 0 is not a Proxmox VMID; the backend rejects it with a 400.
    await user.type(screen.getByLabelText("VMID"), "0");
    expect(submitButton()).toBeDisabled();

    await user.clear(screen.getByLabelText("VMID"));
    await user.type(screen.getByLabelText("VMID"), "101");
    expect(submitButton()).toBeEnabled();
    await user.click(submitButton());

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith("/api/v1/alert-rules", {
      ...commonFields,
      scope_type: "vm",
      node_id: undefined,
      vm_vmid: 101,
    });
  });

  it("requires a node for node scope and sends node_id", async () => {
    const user = await openForm();
    await pickOption(user, "Cluster", "Lab");
    await pickOption(user, "Scope", "Node");
    expect(submitButton()).toBeDisabled();

    await pickOption(user, "Node", "pve1");
    expect(submitButton()).toBeEnabled();
    await user.click(submitButton());

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith("/api/v1/alert-rules", {
      ...commonFields,
      scope_type: "node",
      node_id: "node-1",
      vm_vmid: undefined,
    });
  });

  it("starts a disk or network rule at a bytes/s threshold", async () => {
    const user = await openForm();
    // 90, the percent metrics' default, fires on any I/O as bytes/s.
    await pickOption(user, "Metric", "Disk read (bytes/s)");
    expect(screen.getByLabelText("Threshold")).toHaveValue(104857600);
    await pickOption(user, "Metric", "Network out (bytes/s)");
    expect(screen.getByLabelText("Threshold")).toHaveValue(104857600);
  });

  // A verdict is Clean 0 … Infected 3, so "> 2" would catch Infected alone.
  it("starts a Veeam malware rule at Suspicious and worse", async () => {
    const user = await openForm();
    await pickOption(user, "Metric", "Veeam malware verdict (0-3)");
    expect(screen.getByLabelText("Threshold")).toHaveValue(2);
    expect(screen.getByRole("combobox", { name: "Operator" })).toHaveTextContent(">=");
  });

  // Its alerts name a UPS and its reading, so a UPS metric takes global view:ups.
  it("offers the UPS metrics only with a global view:ups", async () => {
    const user = await openForm();
    await user.click(screen.getByRole("combobox", { name: "Metric" }));
    expect(await screen.findByRole("option", { name: "CPU usage (%)" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "UPS on battery (count)" })).not.toBeInTheDocument();
  });

  // A rule that names no cluster, global or one UPS, takes manage:alert
  // install-wide; a metric that has no other scope goes with it.
  it.each<[string[], boolean]>([
    [["view:ups"], false],
    [["view:ups", "manage:alert"], true],
  ])(
    "with %j install-wide offers the metrics that name no cluster: %s",
    async (globalPermissions, offered) => {
      useAuthStore.setState({ globalPermissions });
      const user = await openForm();
      await user.click(screen.getByRole("combobox", { name: "Metric" }));
      expect(
        await screen.findByRole("option", { name: "CPU usage (%)" }),
      ).toBeInTheDocument();
      for (const name of [
        "Veeam repository usage (%)",
        "UPS on battery (count)",
      ]) {
        expect(screen.queryByRole("option", { name }) !== null).toBe(offered);
      }
    },
  );

  // A count over a window: Duration starts at a day, and the rule may cover every
  // PBS server (global, which names no cluster) or one cluster's.
  it("creates a PBS failed-task rule over every server, counting the last day", async () => {
    useAuthStore.setState({ globalPermissions: ["manage:alert"] });
    const user = await openForm();
    await pickOption(user, "Metric", "PBS failed tasks (count)");
    await pickOption(user, "Scope", "Global (all PBS servers)");
    await user.click(submitButton());

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/alert-rules",
      expect.objectContaining({
        metric: "pbs_task_failed",
        operator: ">",
        threshold: 0,
        duration_seconds: 86400,
        scope_type: "global",
        cluster_id: undefined,
      }),
    );
  });

  it("creates a UPS charge rule as global, below 50%", async () => {
    useAuthStore.setState({ globalPermissions: ["view:ups", "manage:alert"] });
    const user = await openForm();
    // "> 50" would fire on every healthy UPS, a NUT server belongs to no
    // cluster, and an hour's cooldown would swallow a storm's second outage:
    // all three snap with the metric.
    await pickOption(user, "Metric", "UPS lowest battery charge (%)");
    expect(screen.getByRole("combobox", { name: "Scope" })).toHaveTextContent("Global (all UPS)");
    await user.click(submitButton());

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith("/api/v1/alert-rules", {
      ...commonFields,
      metric: "ups_battery_charge",
      operator: "<",
      threshold: 50,
      duration_seconds: 0,
      cooldown_seconds: 0,
      scope_type: "global",
      cluster_id: undefined,
      node_id: undefined,
      vm_vmid: undefined,
    });
  });

  // One UPS is offered with global view:ups, which the server holds a rule
  // bound to a UPS to; the rule names the UPS and no cluster.
  it("creates a rule for one UPS", async () => {
    useAuthStore.setState({ globalPermissions: ["view:ups", "manage:alert"] });
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        (path.includes("ups-devices") ? [{ id: "u1", name: "ups01", server_name: "nut01" }] : []) as never,
      ),
    );
    const user = await openForm();
    await pickOption(user, "Metric", "UPS lowest battery charge (%)");
    await pickOption(user, "Scope", "One UPS");
    await pickOption(user, "UPS", "ups01@nut01");
    await user.click(submitButton());

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/alert-rules",
      expect.objectContaining({ scope_type: "ups", ups_id: "u1", cluster_id: undefined }),
    );
  });

  it("drops the chosen node when the cluster changes", async () => {
    const user = await openForm();
    await pickOption(user, "Cluster", "Lab");
    await pickOption(user, "Scope", "Node");
    await pickOption(user, "Node", "pve1");
    expect(submitButton()).toBeEnabled();

    // Nodes belong to one cluster; carrying the old pick over would send a
    // pair the backend rejects as belonging to different clusters.
    await pickOption(user, "Cluster", "Prod");
    expect(submitButton()).toBeDisabled();
  });
});
