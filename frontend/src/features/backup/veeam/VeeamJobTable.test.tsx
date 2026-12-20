import { afterEach, describe, it, expect, beforeEach, vi } from "vitest";
import type { ReactElement } from "react";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { VeeamJobTable } from "./VeeamJobTable";
import { VeeamSessionTable } from "./VeeamSessionTable";
import { job, session } from "./veeam.fixtures";

// The expanded session row reads the run's log live from the Veeam server.
// Answered with an empty listing here: that is the shape a stopped run really
// returns, and it keeps these tests off the network.
beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn(() =>
      Promise.resolve(
        new Response(JSON.stringify({ items: [], total: 0 }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    ),
  );
});

describe("VeeamJobTable", () => {
  it("shows job state and result without expanding", () => {
    renderWithProviders(<VeeamJobTable serverId="srv-1" jobs={[job()]} />);

    expect(screen.getByText("Daily-Backup")).toBeInTheDocument();
    expect(screen.getByText("Success")).toBeInTheDocument();
    expect(screen.getByText("repo-nas-01")).toBeInTheDocument();
  });

  // The single most important labelling rule in the feature. Veeam records a
  // job cancelled through its own API as result "Failed" with isCanceled
  // false and an empty log, so "Failed" alone would be a confident lie.
  it("never labels a failure without acknowledging it may be a cancellation", () => {
    renderWithProviders(
      <VeeamJobTable
        serverId="srv-1"
        jobs={[job({ last_result: "Failed" })]}
      />,
    );

    expect(screen.getByText("Failed or cancelled")).toBeInTheDocument();
    expect(screen.queryByText(/^Failed$/)).not.toBeInTheDocument();
  });

  it("reveals throughput and bottleneck when expanded", async () => {
    const user = userEvent.setup();
    renderWithProviders(<VeeamJobTable serverId="srv-1" jobs={[job()]} />);

    expect(screen.queryByText("00:18:27")).not.toBeInTheDocument();
    await user.click(screen.getByText("Daily-Backup"));

    expect(screen.getByText("00:18:27")).toBeInTheDocument();
    expect(screen.getByText("268 MB")).toBeInTheDocument();
    // Veeam's own bottleneck analysis, rendered next to Nexara's own metrics.
    expect(screen.getByText("Source")).toBeInTheDocument();
  });

  // "NotDefined" and "N/A" are Veeam's placeholders; rendering them verbatim
  // reads as data when it is the absence of data.
  it("renders Veeam's placeholder values as an em dash", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <VeeamJobTable
        serverId="srv-1"
        jobs={[job({ bottleneck: "NotDefined", processing_rate: "N/A" })]}
      />,
    );
    await user.click(screen.getByText("Daily-Backup"));

    expect(screen.queryByText("NotDefined")).not.toBeInTheDocument();
    expect(screen.queryByText("N/A")).not.toBeInTheDocument();
  });

  // Veeam's objects_count is 1 for a job on a whole resource pool.
  it("counts guests from the last run, not Veeam's objects_count", () => {
    const { rerender } = renderWithProviders(
      <VeeamJobTable
        serverId="srv-1"
        jobs={[job({ objects_count: 1, guests_count: 4 })]}
      />,
    );
    expect(screen.getByRole("cell", { name: "4" })).toBeInTheDocument();

    rerender(
      <VeeamJobTable serverId="srv-1" jobs={[job({ guests_count: null })]} />,
    );
    expect(screen.getByRole("cell", { name: "-" })).toBeInTheDocument();
  });

  it("shows a progress bar only while a job is running", () => {
    const { rerender } = renderWithProviders(
      <VeeamJobTable
        serverId="srv-1"
        jobs={[job({ status: "Running", progress_percent: 40 })]}
      />,
    );
    expect(screen.getByText("Running")).toBeInTheDocument();

    rerender(
      <VeeamJobTable serverId="srv-1" jobs={[job({ status: "Stopped" })]} />,
    );
    expect(screen.queryByText("Running")).not.toBeInTheDocument();
  });

  // progress_percent is written by the inventory pass, the same one that
  // writes status. A run derived from a live session has the PREVIOUS run's
  // number — normally 100 — so drawing a bar for it would show a backup that
  // started seconds ago as finished.
  it("draws no progress bar for a run Veeam has not confirmed yet", () => {
    const { rerender } = renderWithProviders(
      <VeeamJobTable
        serverId="srv-1"
        jobs={[
          job({
            status: "Stopped",
            progress_percent: 100,
            running_session_id: "20ff3c43-65c0-414d-ae03-10cf59fd2faa",
          }),
        ]}
      />,
    );
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.queryByTestId("job-progress")).not.toBeInTheDocument();

    // Once Veeam confirms the run, the number describes it and the bar returns.
    rerender(
      <VeeamJobTable
        serverId="srv-1"
        jobs={[job({ status: "Running", progress_percent: 40 })]}
      />,
    );
    expect(screen.getByTestId("job-progress")).toBeInTheDocument();
  });

  it("says so when a server has no Proxmox jobs", () => {
    renderWithProviders(<VeeamJobTable serverId="srv-1" jobs={[]} />);
    expect(screen.getByText(/No Proxmox backup jobs/i)).toBeInTheDocument();
  });

  // The expansion Set is keyed by row id, and row ids belong to one server.
  // Switching servers keeps this component mounted whenever the new server's
  // jobs are already cached, so without the reset the Set only ever grows and
  // a row expanded on server A silently reopens on the return trip.
  it("forgets which rows were expanded when the server changes", async () => {
    const user = userEvent.setup();
    const { rerender } = renderWithProviders(
      <VeeamJobTable serverId="srv-1" jobs={[job()]} />,
    );
    await user.click(screen.getByText("Daily-Backup"));
    expect(screen.getByText("00:18:27")).toBeInTheDocument();

    // Server B, whose one job happens to carry the same row id.
    rerender(<VeeamJobTable serverId="srv-2" jobs={[job()]} />);
    expect(screen.queryByText("00:18:27")).not.toBeInTheDocument();
  });

  // The reset sits above the empty-state return for this reason: a server with
  // no jobs still renders, and if it bailed out before recording the switch,
  // expandedFor would still name A when A came back.
  it("forgets them across a server that has no jobs at all", async () => {
    const user = userEvent.setup();
    const { rerender } = renderWithProviders(
      <VeeamJobTable serverId="srv-1" jobs={[job()]} />,
    );
    await user.click(screen.getByText("Daily-Backup"));
    expect(screen.getByText("00:18:27")).toBeInTheDocument();

    rerender(<VeeamJobTable serverId="srv-2" jobs={[]} />);
    rerender(<VeeamJobTable serverId="srv-1" jobs={[job()]} />);
    expect(screen.queryByText("00:18:27")).not.toBeInTheDocument();
  });
});

describe("VeeamSessionTable", () => {
  it("distinguishes a Nexara-initiated stop from an unexplained failure", () => {
    const { rerender } = renderWithProviders(
      <VeeamSessionTable
        serverId="srv-1"
        sessions={[session({ result: "Failed", nexara_stopped: true })]}
      />,
    );
    // Nexara recorded the stop itself, so it can say so precisely.
    expect(screen.getByText("Stopped from Nexara")).toBeInTheDocument();

    rerender(
      <VeeamSessionTable
        serverId="srv-1"
        sessions={[session({ result: "Failed", nexara_stopped: false })]}
      />,
    );
    // It cannot for a stop made from the Veeam console.
    expect(screen.getByText("Failed or cancelled")).toBeInTheDocument();
  });

  // The reason nexara_initiated and nexara_stopped are two columns and not
  // one. A run Nexara STARTED can fail for a completely real reason — a full
  // repository, an unreachable worker — and labelling that "Stopped from
  // Nexara" would tell an operator to ignore a genuine backup failure.
  it("does not excuse a failure just because Nexara started the run", () => {
    renderWithProviders(
      <VeeamSessionTable
        serverId="srv-1"
        sessions={[
          session({
            result: "Failed",
            nexara_initiated: true,
            nexara_stopped: false,
          }),
        ]}
      />,
    );

    expect(screen.queryByText("Stopped from Nexara")).not.toBeInTheDocument();
    expect(screen.getByText("Failed or cancelled")).toBeInTheDocument();
  });

  it("explains the ambiguity in the expanded row, but only when it applies", async () => {
    const user = userEvent.setup();
    const { rerender } = renderWithProviders(
      <VeeamSessionTable
        serverId="srv-1"
        sessions={[session({ result: "Failed" })]}
      />,
    );
    await user.click(screen.getByText("Daily-Backup"));
    expect(
      screen.getByText(/same way it records a genuine failure/i),
    ).toBeInTheDocument();

    rerender(
      <VeeamSessionTable
        serverId="srv-1"
        sessions={[session({ result: "Success" })]}
      />,
    );
    expect(
      screen.queryByText(/same way it records a genuine failure/i),
    ).not.toBeInTheDocument();
  });

  it("shows the backup mode and transferred size", () => {
    renderWithProviders(
      <VeeamSessionTable serverId="srv-1" sessions={[session()]} />,
    );
    expect(screen.getByText("Increment")).toBeInTheDocument();
    expect(screen.getByText("00:10:00")).toBeInTheDocument();
  });
});

// A job's or run's controls take execute:veeam, and its History view:veeam
// with the audit log (history-buttons.test.tsx): with neither, no Actions column.
describe.each<[string, () => ReactElement]>([
  ["job", () => <VeeamJobTable serverId="srv-1" jobs={[job()]} />],
  ["run", () => <VeeamSessionTable serverId="srv-1" sessions={[session()]} />],
])("the %s table's Actions column", (_, table) => {
  afterEach(() => {
    grantPermissions();
  });

  it.each<[string[], boolean]>([
    [[], false],
    [["execute:veeam"], true],
  ])("with %j is there: %s", (permissions, shown) => {
    grantPermissions(...permissions);
    renderWithProviders(table());
    expect(
      screen.queryByRole("columnheader", { name: "Actions" }) !== null,
    ).toBe(shown);
  });
});
