import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { ForgotPasswordPage } from "./ForgotPasswordPage";

const REQUEST = "/api/v1/auth/password-reset/request";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("ForgotPasswordPage", () => {
  // The server answers alike for every address; so does the page.
  it("sends the address and says the same whatever became of it", async () => {
    stubApi({}, { [`POST ${REQUEST}`]: { message: "ignored" } });
    const user = userEvent.setup();
    renderWithProviders(<ForgotPasswordPage />);
    await user.type(screen.getByLabelText("Email"), " alice@example.com ");
    await user.click(screen.getByRole("button", { name: "Send link" }));
    expect(await screen.findByText("Check your email")).toBeVisible();
    expect(
      screen.getByText(/If the address belongs to a portal account/),
    ).toBeVisible();
    expect(bodiesOf("POST", REQUEST)).toEqual([{ email: "alice@example.com" }]);
  });
});
