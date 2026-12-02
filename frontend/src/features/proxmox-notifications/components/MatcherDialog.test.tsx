import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { pveNotifySource } from "../api/notify-queries";
import { MatcherDialog } from "./MatcherDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const BASE = `/api/v1/clusters/${CLUSTER}/notifications/matchers/match01`;
const source = (expressions: boolean) =>
  pveNotifySource(
    CLUSTER,
    { webhook: true, expressions, defaultMailAuthor: "Proxmox VE" },
    true,
  );

describe("MatcherDialog on an existing matcher", () => {
  // Where every node has expressions the matcher is read through
  // migrate-to-expression and edited as a tree; elsewhere as its flat options.
  it.each([
    [true, `${BASE}?migrate_to_expression=true`],
    [false, BASE],
  ])("with expressions %s reads %s and saves what changed", async (expressions, path) => {
    vi.mocked(apiClient.get).mockResolvedValue({
      name: "match01",
      comment: "old",
      target: ["hook01"],
      expression: expressions ? '{"constant":true}' : undefined,
      "match-severity": expressions ? undefined : ["error"],
      digest: "d1",
    });
    vi.mocked(apiClient.list).mockResolvedValue([
      { name: "hook01", type: "webhook" },
    ]);
    vi.mocked(apiClient.put).mockResolvedValue({});
    renderWithProviders(
      <MatcherDialog
        source={source(expressions)}
        target={{ mode: "edit", name: "match01" }}
        onClose={() => undefined}
      />,
    );

    const comment = await screen.findByLabelText("Comment");
    expect(apiClient.get).toHaveBeenCalledWith(path);
    await userEvent.clear(comment);
    await userEvent.type(comment, "new");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(apiClient.put).toHaveBeenCalledWith(BASE, {
      comment: "new",
      digest: "d1",
    });
  });
});
