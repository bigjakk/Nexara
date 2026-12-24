import { useTranslation } from "react-i18next";

import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { PERMISSION_GROUPS } from "@/features/portal/lib/permissions";
import { setAllowed } from "../lib/denied-permissions";
import { FieldError } from "./FieldError";

interface AllowedActionsProps {
  idPrefix: string;
  /** What is off for the machine's owner and people. */
  denied: readonly string[];
  onChange: (denied: string[]) => void;
  kind: "vm" | "container";
  hint: string;
  error: string | undefined;
}

/**
 * What a customer can do with a machine: a switch for each area, and while one
 * is on, a box for each action in it.
 */
export function AllowedActions({
  idPrefix,
  denied,
  onChange,
  kind,
  hint,
  error,
}: AllowedActionsProps) {
  const { t } = useTranslation("portal-admin");
  const { t: tPortal } = useTranslation("portal");
  return (
    <fieldset className="space-y-3">
      <legend className="text-sm font-medium">{t("allow.title")}</legend>
      <p className="max-w-[65ch] text-[13px] text-muted-foreground">{hint}</p>
      <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
        {/* Settings is a VM's only: a container has no password to reset. */}
        {PERMISSION_GROUPS.filter(
          ({ group }) => group !== "settings" || kind === "vm",
        ).map(({ group, permissions }) => {
          const on = permissions.some((p) => !denied.includes(p));
          const id = `${idPrefix}-allow-${group}`;
          return (
            <div key={group} className="space-y-2">
              <div className="flex items-center gap-2">
                <Switch
                  id={id}
                  checked={on}
                  onCheckedChange={(next) => {
                    onChange(setAllowed(denied, permissions, next));
                  }}
                />
                <Label htmlFor={id}>{t(`allow.groups.${group}`)}</Label>
              </div>
              {on && permissions.length > 1 && (
                <div className="space-y-1.5 pl-11">
                  {permissions.map((p) => (
                    <div key={p} className="flex items-start gap-2">
                      <Checkbox
                        id={`${idPrefix}-allow-${p}`}
                        checked={!denied.includes(p)}
                        onCheckedChange={(c) => {
                          onChange(setAllowed(denied, [p], c === true));
                        }}
                      />
                      <Label
                        htmlFor={`${idPrefix}-allow-${p}`}
                        className="font-normal"
                      >
                        {tPortal(`perm.names.${p}`)}
                      </Label>
                    </div>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
      <FieldError message={error} />
    </fieldset>
  );
}
