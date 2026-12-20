import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { servePlainHttp } from "@/test/plain-http";
import { joinInformationText, type JoinInformation } from "../../lib/join-info";
import { JoinInformationDialog } from "./JoinInformationDialog";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const INFO: JoinInformation = {
  ipAddress: "192.0.2.11",
  fingerprint: "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99",
  peerLinks: { 0: "192.0.2.11" },
  ring_addr: ["192.0.2.11"],
  totem: {},
};

describe("JoinInformationDialog", () => {
  // On plain HTTP there is no navigator.clipboard: the copy comes from the
  // dialog's own field, as a field outside it would lose focus to the trap.
  it("copies the join information on a plain-HTTP install", async () => {
    const user = userEvent.setup({ delay: null });
    render(<JoinInformationDialog info={INFO} />);
    await user.click(screen.getByRole("button", { name: "Join information" }));

    const http = servePlainHttp();
    try {
      await user.click(
        screen.getByRole("button", { name: "Copy information" }),
      );
      expect(http.copied).toEqual([joinInformationText(INFO)]);
      expect(http.copiedFrom).toEqual([
        screen.getByLabelText("Join information"),
      ]);
      expect(toast.error).not.toHaveBeenCalled();
    } finally {
      http.restore();
    }
  });
});
