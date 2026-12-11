import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { rows, schema } from "@/test/list-search.fixtures";
import * as engine from "@/lib/list-search/engine";
import { EMPTY_QUERY, filterRows } from "@/lib/list-search/engine";
import type { ListQuery } from "@/lib/list-search/types";
import { ListSearch } from "./ListSearch";
import { FacetPanel } from "./FacetPanel";

vi.mock("@/lib/list-search/engine", async (original) => {
  const actual = await original<typeof import("@/lib/list-search/engine")>();
  return { ...actual, valueCounts: vi.fn(actual.valueCounts) };
});

function Harness({ panel = false }: { panel?: boolean }) {
  const [query, setQuery] = useState<ListQuery>(EMPTY_QUERY);
  return (
    <>
      <ListSearch
        schema={schema}
        rows={rows}
        query={query}
        onQueryChange={setQuery}
        aria-label="Search guests"
      />
      {panel && (
        <FacetPanel
          schema={schema}
          rows={rows}
          query={query}
          onQueryChange={setQuery}
        />
      )}
      <ul aria-label="Shown">
        {filterRows(schema, rows, query).map((r) => (
          <li key={r.name}>{r.name}</li>
        ))}
      </ul>
    </>
  );
}

const shown = () =>
  within(screen.getByRole("list", { name: "Shown" }))
    .queryAllByRole("listitem")
    .map((li) => li.textContent);

describe("ListSearch", () => {
  it("reads a typed value as the field that holds it", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness />);
    await user.type(screen.getByRole("combobox"), "pve-02");
    expect(
      screen.getByRole("option", { name: /Node is pve-02/ }),
    ).toBeVisible();

    await user.keyboard("{ArrowDown}{Enter}");

    expect(
      screen.getByRole("button", { name: "Change filter: Node is pve-02" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("combobox")).toHaveValue("");
    expect(shown()).toEqual(["web02", "linux01"]);
  });

  // Enter turns the search syntax into chips; Backspace takes the last back.
  it("makes chips of the search syntax and drops one with Backspace", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness />);
    await user.type(screen.getByRole("combobox"), "-status:off cpu>50{Enter}");
    expect(
      screen.getByRole("button", {
        name: "Change filter: Status is not Stopped",
      }),
    ).toBeInTheDocument();
    expect(shown()).toEqual(["web01", "win01"]);

    await user.keyboard("{Backspace}");

    expect(
      screen.queryByRole("button", { name: "Change filter: CPU above 50%" }),
    ).not.toBeInTheDocument();
    expect(shown()).toEqual(["web01", "linux01", "win01"]);
  });

  it("changes a filter in its chip's editor", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness />);
    await user.type(screen.getByRole("combobox"), "node:pve-02{Enter}");
    await user.click(
      screen.getByRole("button", { name: "Change filter: Node is pve-02" }),
    );

    await user.click(
      screen.getByRole("checkbox", { name: /^pve-03, 1 result/ }),
    );

    expect(
      screen.getByRole("button", {
        name: "Change filter: Node is pve-02 or pve-03",
      }),
    ).toBeInTheDocument();
    expect(shown()).toEqual(["web02", "linux01", "win01"]);
  });

  // A chip whose op changes stays the same chip, its editor open.
  it("keeps a chip's editor open when its op changes", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness />);
    await user.type(screen.getByRole("combobox"), "node:pve-02{Enter}");
    await user.click(
      screen.getByRole("button", { name: "Change filter: Node is pve-02" }),
    );

    await user.click(screen.getByRole("button", { name: "is not" }));

    expect(screen.getByRole("dialog", { name: "Node" })).toBeInTheDocument();
    expect(shown()).toEqual(["web01", "win01"]);
  });

  it("changes a bound in its chip's editor", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness />);
    await user.type(screen.getByRole("combobox"), "cpu>50{Enter}");
    await user.click(
      screen.getByRole("button", { name: "Change filter: CPU above 50%" }),
    );

    await user.click(screen.getByRole("button", { name: /^Above 80%/ }));

    expect(
      screen.getByRole("button", { name: "Change filter: CPU above 80%" }),
    ).toBeInTheDocument();
    expect(shown()).toEqual(["web01"]);
  });

  // The panel's own bound row shows a bound typed in the box, not a stale one.
  it("shows a typed bound in the panel's custom row", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness panel />);
    await user.type(
      screen.getByRole("combobox", { name: "Search guests" }),
      "cpu<5{Enter}",
    );

    expect(
      screen.getByRole("combobox", { name: "CPU: comparison" }),
    ).toHaveValue("lt");
    expect(screen.getByRole("spinbutton", { name: "CPU: value" })).toHaveValue(
      5,
    );
    expect(
      screen.getByRole("button", { name: "CPU: custom bound" }),
    ).toHaveAttribute("aria-pressed", "true");
  });

  // A field's counts leave its own filter out.
  it("counts each value in the filters panel", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness panel />);
    await user.click(
      screen.getByRole("checkbox", { name: /^pve-02, 2 results/ }),
    );

    expect(shown()).toEqual(["web02", "linux01"]);
    expect(
      screen.getByRole("checkbox", { name: /^pve-03, 1 result/ }),
    ).not.toBeChecked();
  });

  // A filter still being written changes nothing the counts read.
  it("keeps the panel's counts while a filter is being written", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness panel />);
    const box = screen.getByRole("combobox", { name: "Search guests" });
    await user.click(box);
    const before = vi.mocked(engine.valueCounts).mock.calls.length;

    await user.paste("node:");

    expect(box).toHaveValue("node:");
    expect(vi.mocked(engine.valueCounts).mock.calls.length).toBe(before);
  });

  // Pressing Any drops only the bound the editor shows; the other end stays.
  it("counts Any with the field's other bound kept", async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness panel />);
    await user.type(
      screen.getByRole("combobox", { name: "Search guests" }),
      "cpu>50 cpu<80{Enter}",
    );

    const [, group] = screen.getAllByRole("group", { name: "CPU" });
    expect(
      within(group as HTMLElement).getByRole("button", { name: /^Any\s*2$/ }),
    ).toBeInTheDocument();
  });
});
