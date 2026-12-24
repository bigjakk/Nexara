import type { Dispatch, SetStateAction } from "react";
import { useTranslation } from "react-i18next";

import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
  isImpliedBy,
  PERMISSION_GROUPS,
  withImplied,
} from "../lib/permissions";

interface PermissionBoxesProps {
  /** The boxes ticked, the reads they imply included. */
  chosen: readonly string[];
  onChange: Dispatch<SetStateAction<string[]>>;
  /** What the one giving them holds: the only boxes they may tick. */
  held: readonly string[];
  /** Why the other boxes are locked; by default, that the one giving them lacks them. */
  notHeldNote?: string;
  kind: "vm" | "container";
}

/**
 * The portal's permission boxes in their groups: an owner inviting someone and
 * staff adding someone tick the same ones.
 */
export function PermissionBoxes({
  chosen,
  onChange,
  held,
  notHeldNote,
  kind,
}: PermissionBoxesProps) {
  const { t } = useTranslation("portal");

  const toggle = (permission: string, on: boolean) => {
    onChange((cur) =>
      on
        ? withImplied([...cur, permission])
        : cur.filter((p) => p !== permission),
    );
  };

  return (
    <fieldset className="space-y-3">
      <legend className="sr-only">{t("people.permissions")}</legend>
      {PERMISSION_GROUPS.map(({ group, permissions: all }) => {
        // Settings is a VM's only: a container has no password to reset.
        const permissions = all.filter(
          (p) => p !== "settings.password" || kind === "vm",
        );
        if (permissions.length === 0) return null;
        return (
          <div key={group} className="space-y-1.5">
            <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
              {t(`perm.groups.${group}`)}
            </p>
            {permissions.map((p) => {
              const implied = isImpliedBy(p, chosen);
              const notHeld = !held.includes(p);
              const id = `portal-perm-${p}`;
              const note = notHeld
                ? (notHeldNote ?? t("perm.notHeld"))
                : implied
                  ? t("perm.implied")
                  : p === "control.console" && kind === "container"
                    ? t("perm.shell")
                    : null;
              return (
                <div key={p} className="flex items-start gap-2">
                  <Checkbox
                    id={id}
                    checked={chosen.includes(p)}
                    disabled={notHeld || implied}
                    onCheckedChange={(c) => {
                      toggle(p, c === true);
                    }}
                  />
                  <div className="space-y-0.5">
                    <Label htmlFor={id} className="font-normal">
                      {t(`perm.names.${p}`)}
                    </Label>
                    {note !== null && (
                      <p className="text-xs text-muted-foreground">{note}</p>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        );
      })}
    </fieldset>
  );
}
