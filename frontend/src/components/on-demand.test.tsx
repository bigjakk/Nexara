import { expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { ErrorBoundary } from "./ErrorBoundary";
import { onDemand } from "./on-demand";

const Page = () => <p>the page</p>;
const Wait = () => <p>wait</p>;

it("draws the wait until the code is here, and none for code fetched ahead", async () => {
  const load = vi.fn(() => Promise.resolve(Page));
  const Late = onDemand(load, Wait);
  render(<Late />);
  expect(screen.getByText("wait")).toBeInTheDocument();
  expect(await screen.findByText("the page")).toBeInTheDocument();

  const Ahead = onDemand(load, () => <p>too late</p>);
  Ahead.fetchAhead();
  await Promise.resolve();
  render(<Ahead />);
  expect(screen.queryByText("too late")).toBeNull();
  expect(load).toHaveBeenCalledTimes(2);
});

it("throws a failure to the boundary where it is drawn, and Retry asks again", async () => {
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  const load = vi
    .fn<() => Promise<typeof Page>>()
    .mockRejectedValueOnce(new Error("ahead"))
    .mockRejectedValueOnce(new Error("gone"))
    .mockResolvedValueOnce(Page);
  const Once = onDemand(load, Wait);
  Once.fetchAhead();
  await vi.waitFor(() => {
    expect(load).toHaveBeenCalledTimes(1);
  });
  render(
    <ErrorBoundary>
      <Once />
    </ErrorBoundary>,
  );
  expect(await screen.findByText("gone")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByText("the page")).toBeInTheDocument();
});
