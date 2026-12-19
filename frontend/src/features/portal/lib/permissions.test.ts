import { describe, expect, it } from "vitest";
import { PERMISSION_GROUPS, withImplied } from "./permissions";

describe("the backup permissions", () => {
  it("are listed read, create, restore, delete", () => {
    expect(
      PERMISSION_GROUPS.find((g) => g.group === "backups")?.permissions,
    ).toEqual([
      "backup.read",
      "backup.create",
      "backup.restore",
      "backup.delete",
    ]);
  });

  it.each(["backup.create", "backup.restore", "backup.delete"])(
    "%s implies backup.read",
    (p) => {
      expect(withImplied([p]).sort()).toEqual([p, "backup.read"].sort());
    },
  );
});
