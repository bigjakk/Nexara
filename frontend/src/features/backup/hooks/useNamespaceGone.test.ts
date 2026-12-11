import { describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";
import { useNamespaceGone } from "./useNamespaceGone";

describe("useNamespaceGone", () => {
  // After a Move the target is picked before PBS lists it; only a namespace
  // that was listed and then vanished is gone.
  it("is gone only once a listed pick stops being listed", () => {
    const { result, rerender } = renderHook(
      ({ key, listed }) => useNamespaceGone(key, listed),
      { initialProps: { key: "s\0ns01" as string | null, listed: true } },
    );
    expect(result.current).toBe(false);
    rerender({ key: "s\0ns02", listed: false });
    expect(result.current).toBe(false);
    rerender({ key: "s\0ns02", listed: true });
    rerender({ key: "s\0ns02", listed: false });
    expect(result.current).toBe(true);
  });
});
