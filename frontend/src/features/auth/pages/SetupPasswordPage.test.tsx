import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { useLocation } from "react-router-dom";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { SetupPasswordPage } from "./SetupPasswordPage";

const CHECK = "/api/v1/auth/password-setup/check";
const SETUP = "/api/v1/auth/password-setup";
const TOKEN = "tok-not-a-real-secret";
const GOOD = "Sup3r-secret!";

const expired = () =>
  new Response(
    JSON.stringify({
      error: "link_expired",
      message: "This link has expired or was already used.",
    }),
    { status: 410, headers: { "Content-Type": "application/json" } },
  );

// What the router holds as its location: the token must not stay in it.
function Where() {
  const { pathname, search, hash } = useLocation();
  return <output data-testid="where">{pathname + search + hash}</output>;
}

function open(hash = `#token=${TOKEN}`) {
  return renderWithProviders(
    <>
      <SetupPasswordPage />
      <Where />
    </>,
    { router: { initialEntries: [`/setup${hash}`] } },
  );
}

async function fill(user: ReturnType<typeof userEvent.setup>, pw: string) {
  await user.type(await screen.findByLabelText("Password"), pw);
  await user.type(screen.getByLabelText("Confirm password"), pw);
}

beforeEach(() => {
  vi.spyOn(console, "error").mockImplementation(() => undefined);
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("SetupPasswordPage", () => {
  it("takes the token out of the address bar and keeps it out of the cache", async () => {
    stubApi({}, { [`POST ${CHECK}`]: { email: "alice@example.com" } });
    const { queryClient } = open();
    expect(await screen.findByText(/alice@example.com/)).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/setup$/);
    expect(bodiesOf("POST", CHECK)).toEqual([{ token: TOKEN }]);
    expect(JSON.stringify(queryClient.getQueryCache().getAll())).not.toContain(
      TOKEN,
    );
    expect(queryClient.getMutationCache().getAll()).toEqual([]);
  });

  it("sets the password, then offers sign-in", async () => {
    const api = stubApi(
      {},
      { [`POST ${CHECK}`]: { email: "alice@example.com" } },
    );
    const user = userEvent.setup();
    const { queryClient } = open();
    await fill(user, GOOD);
    await user.click(screen.getByRole("button", { name: "Set password" }));
    expect(await screen.findByText("Password set")).toBeInTheDocument();
    expect(bodiesOf("POST", SETUP)).toEqual([{ token: TOKEN, password: GOOD }]);
    expect(screen.getByRole("link", { name: "Go to sign in" })).toHaveAttribute(
      "href",
      "/login",
    );
    expect(api.writes()).toEqual([`POST ${CHECK}`, `POST ${SETUP}`]);
    // Neither the token nor the password enters a cache.
    expect(queryClient.getMutationCache().getAll()).toEqual([]);
    expect(JSON.stringify(queryClient.getQueryCache().getAll())).not.toMatch(
      new RegExp(`${TOKEN}|${GOOD}`),
    );
  });

  // The reset link's page is this one with its own routes and words.
  it("sets a new password through a reset link", async () => {
    const RESET = "/api/v1/auth/password-reset";
    const api = stubApi(
      {},
      { [`POST ${RESET}/check`]: { email: "alice@example.com" } },
    );
    const user = userEvent.setup();
    renderWithProviders(<SetupPasswordPage kind="reset" />, {
      router: { initialEntries: [`/reset#token=${TOKEN}`] },
    });
    expect(
      await screen.findByText(/signs you out everywhere/),
    ).toBeInTheDocument();
    await fill(user, GOOD);
    await user.click(screen.getByRole("button", { name: "Set new password" }));
    expect(await screen.findByText(/Your password is changed/)).toBeVisible();
    expect(bodiesOf("POST", RESET)).toEqual([{ token: TOKEN, password: GOOD }]);
    expect(api.writes()).toEqual([`POST ${RESET}/check`, `POST ${RESET}`]);
  });

  // The server's policy, mirrored: each password breaks exactly one rule.
  it.each([
    ["Ab1!", "Use at least 8 characters."],
    ["alllower1!", "Add an uppercase letter."],
    ["ALLUPPER1!", "Add a lowercase letter."],
    ["NoDigits!!", "Add a digit."],
    ["NoSymbol11", "Add a symbol."],
    [`Aa1!${"x".repeat(69)}`, "Use at most 72 bytes."],
  ])("refuses %s", async (pw, message) => {
    stubApi({}, { [`POST ${CHECK}`]: { email: "alice@example.com" } });
    const user = userEvent.setup();
    open();
    await fill(user, pw);
    expect(screen.getByText(message)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Set password" })).toBeDisabled();
  });

  it("holds the button until the two passwords match", async () => {
    stubApi({}, { [`POST ${CHECK}`]: { email: "alice@example.com" } });
    const user = userEvent.setup();
    open();
    await user.type(await screen.findByLabelText("Password"), GOOD);
    await user.type(screen.getByLabelText("Confirm password"), "other");
    expect(screen.getByText("The passwords do not match.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Set password" })).toBeDisabled();
  });

  it.each([
    ["a link the server refuses", `#token=${TOKEN}`, true],
    ["no token", "", false],
  ])("shows the expired page for %s", async (_name, hash, refused) => {
    stubApi({}, refused ? { [`POST ${CHECK}`]: expired } : {});
    open(hash);
    expect(await screen.findByText(/Ask whoever invited you/)).toBeVisible();
  });

  it("shows the expired page when the link is spent between check and submit", async () => {
    stubApi(
      {},
      {
        [`POST ${CHECK}`]: { email: "alice@example.com" },
        [`POST ${SETUP}`]: expired,
      },
    );
    const user = userEvent.setup();
    open();
    await fill(user, GOOD);
    await user.click(screen.getByRole("button", { name: "Set password" }));
    await waitFor(() => {
      expect(screen.getByText(/Ask whoever invited you/)).toBeInTheDocument();
    });
  });

  // Only a 410 says the link is spent; anything else may be a moment's trouble,
  // so Retry asks again with the token still held.
  it.each([
    [
      "a 429",
      () =>
        new Response(JSON.stringify({ error: "rate_limited", message: "x" }), {
          status: 429,
          headers: { "Content-Type": "application/json" },
        }),
    ],
    ["a 503", () => new Response("", { status: 503 })],
    [
      "a dropped connection",
      () => {
        throw new TypeError("Failed to fetch");
      },
    ],
  ])("offers a retry after %s, not the expired page", async (_n, answer) => {
    let calls = 0;
    stubApi(
      {},
      {
        [`POST ${CHECK}`]: () =>
          calls++ === 0
            ? answer()
            : new Response(JSON.stringify({ email: "alice@example.com" }), {
                status: 200,
                headers: { "Content-Type": "application/json" },
              }),
      },
    );
    const user = userEvent.setup();
    open();
    expect(
      await screen.findByText("We couldn't check this link right now."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Ask whoever invited you/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(/alice@example.com/)).toBeInTheDocument();
    expect(bodiesOf("POST", CHECK)).toEqual([
      { token: TOKEN },
      { token: TOKEN },
    ]);
  });
});
