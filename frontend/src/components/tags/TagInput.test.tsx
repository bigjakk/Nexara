import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { TagInput } from "./TagInput";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

describe("TagInput", () => {
  it("clicking its label removes no tag, and a tag cannot start with - + or .", async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    renderWithProviders(
      <label>
        Tags
        <TagInput
          value="a;b"
          original="a;b"
          onChange={onChange}
          clusterId="c1"
        />
      </label>,
    );
    await user.click(screen.getByText("Tags"));
    expect(onChange).not.toHaveBeenCalled();
    await user.type(screen.getByPlaceholderText("Add a tag"), "-.+x{Enter}");
    expect(onChange).toHaveBeenCalledWith("a;b;x");
  });
});
