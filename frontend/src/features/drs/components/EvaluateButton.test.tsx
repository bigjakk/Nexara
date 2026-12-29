import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { EvaluateButton } from "./EvaluateButton";
import { useTriggerEvaluation } from "../api/drs-queries";
import type { EvaluateResponse } from "../types/drs";

vi.mock("../api/drs-queries", () => ({
  useTriggerEvaluation: vi.fn(),
}));

/** One click's outcome: a successful response, or a failure with this message. */
type EvaluationStep = { ok: EvaluateResponse } | { failure: string };

/**
 * Drive the mutation hook through a sequence of click outcomes. The last step
 * repeats for any further clicks. `error` is re-read on every render, the way
 * React Query surfaces it, so the component sees the failure after onError's
 * state updates re-render it.
 */
function mockEvaluationSteps(steps: EvaluationStep[]) {
  if (steps.length === 0) {
    throw new Error("mockEvaluationSteps needs at least one step");
  }
  let clicks = 0;
  let error: Error | null = null;
  vi.mocked(useTriggerEvaluation).mockImplementation(
    () =>
      ({
        mutateAsync: () => {
          const step = steps[Math.min(clicks, steps.length - 1)];
          clicks += 1;
          if (step && "ok" in step) {
            error = null;
            return Promise.resolve(step.ok);
          }
          error = new Error(step ? step.failure : "evaluation failed");
          return Promise.reject(error);
        },
        isPending: false,
        isError: error !== null,
        error,
      }) as unknown as ReturnType<typeof useTriggerEvaluation>,
  );
}

function mockEvaluation(response: EvaluateResponse) {
  mockEvaluationSteps([{ ok: response }]);
}

describe("EvaluateButton native-CRS blocked state", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("shows a blocked notice when evaluation is suppressed by native CRS", async () => {
    mockEvaluation({
      blocked: true,
      block_reason:
        "Proxmox native CRS auto-rebalance is enabled on this cluster.",
      recommendations: [],
      count: 0,
      node_scores: [],
      imbalance: 0,
      threshold: 0,
    });
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(screen.getByText(/Evaluation skipped/i)).toBeInTheDocument();
    expect(
      screen.getByText(/native CRS auto-rebalance is enabled/i),
    ).toBeInTheDocument();
    // Must not fall through to the "balanced" success state.
    expect(screen.queryByText(/Cluster Balanced/i)).not.toBeInTheDocument();
  });

  it("shows balanced (not blocked) for a normal evaluation", async () => {
    mockEvaluation({
      blocked: false,
      recommendations: [],
      count: 0,
      node_scores: [{ node: "pve1", score: 0.4, cpu_load: 0.4, mem_load: 0.4 }],
      imbalance: 0.05,
      threshold: 0.25,
    });
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(screen.getByText(/Cluster Balanced/i)).toBeInTheDocument();
    expect(screen.queryByText(/Evaluation skipped/i)).not.toBeInTheDocument();
    // Pin the copy the failure tests below assert the ABSENCE of, so a
    // reworded card breaks a test loudly instead of making them vacuous.
    expect(screen.getByText(/No migrations needed/i)).toBeInTheDocument();
    expect(screen.getByText(/Node Load Scores/i)).toBeInTheDocument();
    expect(screen.getByText(/Variance:/i)).toBeInTheDocument();
  });
});

describe("EvaluateButton failed evaluation", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("renders the error alone, with no balance verdict beside it", async () => {
    mockEvaluationSteps([{ failure: "get nodes: 500 internal server error" }]);
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(screen.getByText(/get nodes: 500/i)).toBeInTheDocument();
    // A failed read is not a verdict: nothing may claim the cluster's balance.
    expect(screen.queryByText(/Cluster Balanced/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Imbalanced/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/No migrations needed/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Node Load Scores/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Variance:/i)).not.toBeInTheDocument();
  });

  it("still shows an error line when the failure carries no message", async () => {
    // A proxy 502 with an HTML body falls back to res.statusText, which is ""
    // over HTTP/2. Clearing the results must not leave the panel blank.
    mockEvaluationSteps([{ failure: "" }]);
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(screen.getByText(/Evaluation failed/i)).toBeInTheDocument();
    expect(screen.queryByText(/Cluster Balanced/i)).not.toBeInTheDocument();
  });

  it("drops a prior run's numbers when a later evaluation fails", async () => {
    mockEvaluationSteps([
      {
        ok: {
          blocked: false,
          recommendations: [],
          count: 0,
          node_scores: [
            { node: "pve-01", score: 0.7, cpu_load: 0.7, mem_load: 0.7 },
            { node: "pve-02", score: 0.2, cpu_load: 0.2, mem_load: 0.2 },
          ],
          imbalance: 0.42,
          threshold: 0.2,
        },
      },
      { failure: "read HA status: 500 internal server error" },
    ]);
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    const button = screen.getByRole("button", { name: /Run Evaluation/i });

    await user.click(button);
    expect(screen.getByText(/Imbalanced/i)).toBeInTheDocument();
    expect(
      screen.getByText(/would lower it by less than one/i),
    ).toBeInTheDocument();

    await user.click(button);
    expect(screen.getByText(/read HA status: 500/i)).toBeInTheDocument();
    // The stale imbalance must not be re-asserted as a fresh finding.
    expect(screen.queryByText(/Imbalanced/i)).not.toBeInTheDocument();
    expect(
      screen.queryByText(/would lower it by less than one/i),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/Cluster Balanced/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Node Load Scores/i)).not.toBeInTheDocument();
  });
});

describe("EvaluateButton boot hold-off", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  // A node in its hold-off is why no move was planned: say so instead of the
  // generic "would lower it by less than one".
  it("names a held node in place of the no-moves explanation", async () => {
    mockEvaluation({
      blocked: false,
      recommendations: [],
      count: 0,
      node_scores: [
        { node: "pve-01", score: 0.7, cpu_load: 0.7, mem_load: 0.7 },
        { node: "pve-02", score: 0.1, cpu_load: 0.1, mem_load: 0.1 },
      ],
      held_nodes: [
        { node: "pve-02", uptime_seconds: 180, holdoff_seconds: 600 },
      ],
      imbalance: 0.75,
      threshold: 0.25,
    });
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(
      screen.getByText(
        "pve-02 booted 3m ago, so DRS leaves it alone until its 10-minute hold-off ends.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/would lower it by less than one/i),
    ).not.toBeInTheDocument();
  });
});

describe("EvaluateButton, VMs with local disks", () => {
  // DRS leaves a running VM with local disks in place; that is why no move was
  // planned, so it says so instead of the generic explanation.
  it("names the VMs it left in place for their local disks", async () => {
    mockEvaluation({
      blocked: false,
      recommendations: [],
      count: 0,
      node_scores: [
        { node: "pve-01", score: 0.7, cpu_load: 0.7, mem_load: 0.7 },
        { node: "pve-02", score: 0.1, cpu_load: 0.1, mem_load: 0.1 },
      ],
      local_disk_vmids: [101, 102],
      imbalance: 0.75,
      threshold: 0.25,
    });
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(
      screen.getByText(
        "VMs 101, 102 have local disks, so DRS leaves them where they are: it does not copy disks to balance load.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/would lower it by less than one/i),
    ).not.toBeInTheDocument();
  });
});

describe("EvaluateButton, guests automatic mode leaves", () => {
  it("names the HA guests whose Auto-Rebalance is off", async () => {
    mockEvaluation({
      blocked: false,
      recommendations: [],
      count: 0,
      node_scores: [],
      auto_rebalance_off_vmids: [101, 102],
      imbalance: 0.75,
      threshold: 0.25,
    });
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(
      screen.getByText(
        "Guests 101, 102 are left where they are: their HA resources have Auto-Rebalance off, so automatic mode does not move them.",
      ),
    ).toBeInTheDocument();
  });
});

describe("EvaluateButton, a partly upgraded cluster", () => {
  // A node older than a guest's identity needs gets no guest from an upgraded
  // node; the panel says which node and why.
  it("names a node DRS moves no guest to from an upgraded node", async () => {
    mockEvaluation({
      blocked: false,
      recommendations: [],
      count: 0,
      node_scores: [],
      identity_refused_nodes: [
        { node: "pve-02", version: "9.2.32", required_version: "9.2.33" },
      ],
      imbalance: 0.75,
      threshold: 0.25,
    });
    const user = userEvent.setup();
    renderWithProviders(<EvaluateButton clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: /Run Evaluation/i }));

    expect(
      screen.getByText(
        "pve-02 runs Proxmox VE 9.2.32, so DRS moves no guest onto it from a node on 9.2.33 or later, which would drop the guest's identity.",
      ),
    ).toBeInTheDocument();
  });
});
