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
  it.each([
    [{}, /^Install and start the QEMU guest agent in this machine/],
    [
      { os: "windows", reason: "no_agent" },
      /^Install the QEMU Guest Agent from the VirtIO drivers/,
    ],
    [
      { os: "windows", reason: "not_running" },
      /^Start the machine to reset a password here/,
    ],
  ])("says why there is no way to reset (%o)", async (answer, why) => {
    stubApi({ [URL]: { method: "none", ...answer } });
    renderWithProviders(<ResetPassword machineId="m1" state="running" />);
    expect(await screen.findByText(why)).toBeInTheDocument();
    expect(screen.queryByLabelText("New password")).toBeNull();
  });

  it("asks again when the machine starts", async () => {
    let started = false;
    const answer = () =>
      new Response(
        JSON.stringify(
          started
            ? { method: "agent", os: "linux" }
            : { method: "none", os: "linux", reason: "not_running" },
        ),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    stubApi({ [URL]: answer });
    const { rerender } = renderWithProviders(
      <ResetPassword machineId="m1" state="stopped" />,
    );
    expect(await screen.findByText(/^Start the machine/)).toBeInTheDocument();
    started = true;
    rerender(<ResetPassword machineId="m1" state="running" />);
    expect(await screen.findByLabelText("User name")).toHaveValue("root");
  });

  it.each([
    ["windows", "Administrator", /local Windows account/],
    ["linux", "root", /a user on this machine/],
  ])("offers the %s machine's own administrator", async (os, name, aside) => {
    stubApi({ [URL]: { method: "agent", os } });
    renderWithProviders(<ResetPassword machineId="m1" state="running" />);
    expect(await screen.findByLabelText("User name")).toHaveValue(name);
    expect(screen.getByText(aside)).toBeInTheDocument();
  });

  it("shows the plain form by the guest agent, with no start-time or SSH warning", async () => {
    stubApi({ [URL]: { method: "agent" } });
    renderWithProviders(<ResetPassword machineId="m1" state="running" />);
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
      <ResetPassword machineId="m1" state="running" />,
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
    renderWithProviders(<ResetPassword machineId="m1" state="running" />);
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
    [
      422,
      "password_refused",
      "The machine refused the change. Check the user name and that the password meets its rules; if both are right, ask your provider.",
    ],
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
      renderWithProviders(<ResetPassword machineId="m1" state="running" />);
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
