import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { SHOW_MORE_FIRST, useShowMore } from "@/hooks/useShowMore";
import { ShowMoreToggle } from "./ShowMoreToggle";

const range = (n: number) => Array.from({ length: n }, (_, i) => i);

function Rows({ items }: { items: readonly number[] }) {
  const list = useShowMore(items.length);
  return (
    <>
      <ul>
        {items.map((n, i) => (
          <li key={n} hidden={list.isHidden(i)}>
            {n}
          </li>
        ))}
      </ul>
      <ShowMoreToggle list={list} />
    </>
  );
}

describe("useShowMore", () => {
  // Folding away one row saves nothing: the toggle would take its place.
  it.each([
    [SHOW_MORE_FIRST, SHOW_MORE_FIRST, null],
    [SHOW_MORE_FIRST + 1, SHOW_MORE_FIRST + 1, null],
    [SHOW_MORE_FIRST + 2, SHOW_MORE_FIRST, "Show 2 more"],
  ])("%i rows show %i, with toggle %j", (count, shown, toggle) => {
    renderWithProviders(<Rows items={range(count)} />);
    expect(screen.getAllByRole("listitem")).toHaveLength(shown);
    expect(screen.queryByRole("button")?.textContent ?? null).toBe(toggle);
  });

  it("opens the list, and folds it again with the toggle kept in view", async () => {
    // Scrolled to once the rows are gone, or it aims where the toggle was.
    const rowsAtScroll: number[] = [];
    const scroll = vi
      .spyOn(Element.prototype, "scrollIntoView")
      .mockImplementation(() => {
        rowsAtScroll.push(screen.getAllByRole("listitem").length);
      });
    renderWithProviders(<Rows items={range(25)} />);
    await userEvent.click(screen.getByRole("button", { name: "Show 15 more" }));
    expect(screen.getAllByRole("listitem")).toHaveLength(25);
    const fewer = screen.getByRole("button", { name: "Show fewer" });
    expect(fewer).toHaveAttribute("aria-expanded", "true");
    await userEvent.click(fewer);
    expect(screen.getAllByRole("listitem")).toHaveLength(SHOW_MORE_FIRST);
    expect(scroll.mock.contexts).toEqual([
      screen.getByRole("button", { name: "Show 15 more" }),
    ]);
    expect(rowsAtScroll).toEqual([SHOW_MORE_FIRST]);
    scroll.mockRestore();
  });
});
