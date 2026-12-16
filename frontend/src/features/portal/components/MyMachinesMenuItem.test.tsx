import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { MyMachinesMenuItem } from "./MyMachinesMenuItem";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("MyMachinesMenuItem", () => {
  it.each([
    [{ enabled: true, staff: true, machine_count: 2 }, true],
    [{ enabled: true, staff: true, machine_count: 0 }, false],
    [{ enabled: false, staff: true, machine_count: 2 }, false],
  ])("for %j the entry shows: %s", async (me, shown) => {
    const { sent } = stubApi({ "/api/v1/portal/me": me });
    renderWithProviders(
      <DropdownMenu open>
        <DropdownMenuTrigger>menu</DropdownMenuTrigger>
        <DropdownMenuContent>
          <MyMachinesMenuItem />
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    if (shown) {
      expect(
        await screen.findByRole("menuitem", { name: "My machines" }),
      ).toBeInTheDocument();
    } else {
      await vi.waitFor(() => {
        expect(sent).toContain("GET /api/v1/portal/me");
      });
      expect(screen.queryByRole("menuitem")).toBeNull();
    }
  });
});
