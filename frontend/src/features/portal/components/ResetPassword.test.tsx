import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { ResetPassword } from "./ResetPassword";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const URL = "/api/v1/portal/machines/m1/password";
const SECRET = "s3cret-pass";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

async function fill(user: ReturnType<typeof userEvent.setup>, again = SECRET) {
  await user.type(await screen.findByLabelText("New password"), SECRET);
  await user.type(screen.getByLabelText("Repeat the password"), again);
}

describe("ResetPassword", () => {
  it("says to install the guest agent when there is no way to reset", async () => {
    stubApi({ [URL]: { method: "none" } });
    renderWithProviders(<ResetPassword machineId="m1" />);
    expect(
      await screen.findByText(
        "Install the QEMU guest agent to reset passwords here.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("New password")).toBeNull();
  });

  it("shows the plain form by the guest agent, with no start-time or SSH warning", async () => {
    stubApi({ [URL]: { method: "agent" } });
    renderWithProviders(<ResetPassword machineId="m1" />);
    await screen.findByLabelText("New password");
    expect(
      screen.queryByText(/SSH host keys|next time the machine starts/),
    ).toBeNull();
  });

  it("sends the password once, then keeps it nowhere", async () => {
    const stub = stubApi(
      { [URL]: { method: "agent" } },
      { [`POST ${URL}`]: { method: "agent" } },
    );
    const user = userEvent.setup({ delay: null });
    const { queryClient } = renderWithProviders(
      <ResetPassword machineId="m1" />,
    );
    await fill(user);
    await user.click(screen.getByRole("button", { name: "Reset password" }));

    expect(bodiesOf("POST", URL)).toEqual([
      { username: "root", password: SECRET },
    ]);
    expect(stub.writes()).toHaveLength(1);
    expect(screen.getByLabelText("New password")).toHaveValue("");
    await vi.waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("The password was changed.");
    });
    await vi.waitFor(() => {
      expect(
        JSON.stringify(
          queryClient
            .getMutationCache()
            .getAll()
            .map((m) => m.state.variables),
        ),
      ).not.toContain(SECRET);
    });
    expect(JSON.stringify(vi.mocked(toast.success).mock.calls)).not.toContain(
      SECRET,
    );
  });

  it("holds the button shut for a mismatch or an invalid user name", async () => {
    stubApi({ [URL]: { method: "agent" } });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<ResetPassword machineId="m1" />);
    await fill(user, "other-pass");
    expect(screen.getByText("The passwords don't match.")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Reset password" }),
    ).toBeDisabled();
    await user.clear(screen.getByLabelText("Repeat the password"));
    await user.type(screen.getByLabelText("Repeat the password"), SECRET);
    expect(
      screen.getByRole("button", { name: "Reset password" }),
    ).toBeEnabled();
    await user.clear(screen.getByLabelText("User name"));
    await user.type(screen.getByLabelText("User name"), "-bad");
    expect(
      screen.getByRole("button", { name: "Reset password" }),
    ).toBeDisabled();
  });

  it.each([
    [429, "too_many_resets", "Too many resets for now. Try again in an hour."],
    [
      409,
      "agent_unavailable",
      "Install the QEMU guest agent to reset passwords here.",
    ],
    [
      503,
      "unavailable",
      "Password reset is unavailable right now. Try again later.",
    ],
    [422, "invalid_password", "That password isn't valid."],
  ])(
    "reports %i %s by its code, never with the password",
    async (status, code, sentence) => {
      stubApi(
        { [URL]: { method: "agent" } },
        {
          [`POST ${URL}`]: () =>
            new Response(JSON.stringify({ error: code, message: "x" }), {
              status,
              headers: { "Content-Type": "application/json" },
            }),
        },
      );
      const user = userEvent.setup({ delay: null });
      renderWithProviders(<ResetPassword machineId="m1" />);
      await fill(user);
      await user.click(screen.getByRole("button", { name: "Reset password" }));
      await vi.waitFor(() => {
        expect(toast.error).toHaveBeenCalledWith(sentence);
      });
      expect(JSON.stringify(vi.mocked(toast.error).mock.calls)).not.toContain(
        SECRET,
      );
    },
  );
});
