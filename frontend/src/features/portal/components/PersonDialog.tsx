import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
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
import { withImplied } from "../lib/permissions";
import { PermissionBoxes } from "./PermissionBoxes";

interface PersonDialogProps {
  /** The person to edit; null invites someone new. */
  member: PortalMember | null;
  /** What the caller holds: the only boxes they may tick. */
  held: readonly string[];
  /** The owner lacks only what the provider turned off. */
  isOwner: boolean;
  kind: "vm" | "container";
  busy: boolean;
  onClose: () => void;
  onSave: (email: string, permissions: string[]) => void;
}

/** Invite someone, or edit their permissions: the same boxes either way. */
export function PersonDialog({
  member,
  held,
  isOwner,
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
          <PermissionBoxes
            chosen={chosen}
            onChange={setChosen}
            held={held}
            {...(isOwner ? { notHeldNote: t("perm.turnedOff") } : {})}
            kind={kind}
          />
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
