import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { PortalMember } from "@/types/api";
import {
  isImpliedBy,
  PERMISSION_GROUPS,
  withImplied,
} from "../lib/permissions";

interface PersonDialogProps {
  /** The person to edit; null invites someone new. */
  member: PortalMember | null;
  /** What the caller holds: the only boxes they may tick. */
  held: readonly string[];
  kind: "vm" | "container";
  busy: boolean;
  onClose: () => void;
  onSave: (email: string, permissions: string[]) => void;
}

/** Invite someone, or edit their permissions: the same boxes either way. */
export function PersonDialog({
  member,
  held,
  kind,
  busy,
  onClose,
  onSave,
}: PersonDialogProps) {
  const { t } = useTranslation("portal");
  const [email, setEmail] = useState(member?.email ?? "");
  const [chosen, setChosen] = useState<string[]>(
    withImplied(member?.permissions ?? []),
  );
  const canSend = (member !== null || email.trim() !== "") && !busy;

  const toggle = (permission: string, on: boolean) => {
    setChosen((cur) =>
      on
        ? withImplied([...cur, permission])
        : cur.filter((p) => p !== permission),
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {member === null
              ? t("people.inviteTitle")
              : t("people.editTitle", { email: member.email })}
          </DialogTitle>
          <DialogDescription>{t("people.hint")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {member === null && (
            <div className="space-y-1.5">
              <Label htmlFor="portal-person-email">{t("people.email")}</Label>
              <Input
                id="portal-person-email"
                type="email"
                autoComplete="off"
                value={email}
                onChange={(e) => {
                  setEmail(e.target.value);
                }}
              />
            </div>
          )}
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
                      ? t("perm.notHeld")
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
                            <p className="text-xs text-muted-foreground">
                              {note}
                            </p>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              );
            })}
          </fieldset>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("people.cancel")}
          </Button>
          <Button
            disabled={!canSend}
            onClick={() => {
              onSave(email.trim(), chosen);
            }}
          >
            {member === null ? t("people.send") : t("people.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
