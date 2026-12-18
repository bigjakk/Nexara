import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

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
import { PermissionBoxes } from "@/features/portal/components/PermissionBoxes";
import { PERMISSION_GROUPS } from "@/features/portal/lib/permissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import type { AddStaffPortalPerson, PortalMailOutcome } from "@/types/api";
import { useAddPortalPerson } from "../api/portal-admin-queries";
import { riskCodesOf } from "../lib/container-risks";
import { fieldErrorsOf } from "../lib/portal-mail";
import { FieldError } from "./FieldError";
import { SaveError } from "./SaveError";

// Every box is open to staff: the server asks them for the whole handover set instead.
const EVERY_BOX = PERMISSION_GROUPS.flatMap((g) => g.permissions);

interface AddPersonDialogProps {
  clusterId: string;
  vmid: number;
  guestName: string;
  kind: "vm" | "container";
  /** The owner the tab showed as the dialog opened: the person is for their machine. */
  ownerId: string;
  onClose: () => void;
  /** The person was added; what became of their email. */
  onAdded: (mail: PortalMailOutcome) => void;
}

/** Staff add a person to a handed-over guest: their address and the boxes they get. */
export function AddPersonDialog({
  clusterId,
  vmid,
  guestName,
  kind,
  ownerId,
  onClose,
  onAdded,
}: AddPersonDialogProps) {
  const { t } = useTranslation("portal-admin");
  const add = useAddPortalPerson(clusterId, vmid);
  const settle = useSaveOutcome();
  // Held from the moment the dialog opened: a refetch behind it must not move the person to a new owner.
  const [expectedOwner] = useState(ownerId);
  const [email, setEmail] = useState("");
  const [chosen, setChosen] = useState<string[]>([]);
  const [error, setError] = useState<unknown>(null);
  // The request a container_risks refusal turned down, with the inputs it was made from: Add anyway
  // resends exactly it, and only while the dialog still shows those inputs.
  const [refused, setRefused] = useState<{
    body: AddStaffPortalPerson;
    key: string;
  } | null>(null);

  const inputsKey = JSON.stringify([email.trim(), [...chosen].sort()]);
  const canSend = email.trim() !== "" && !add.isPending;
  const submit = (body: AddStaffPortalPerson) => {
    setError(null);
    setRefused(null);
    settle(add.mutateAsync(body), {
      action: `Adding a person to guest ${String(vmid)}`,
      onSuccess: (result) => {
        onAdded(result.mail);
      },
      onError: (err) => {
        setError(err);
        setRefused({ body, key: inputsKey });
      },
    });
  };
  // A risk refusal says nothing about inputs that have changed since.
  const riskShown =
    riskCodesOf(error) !== null &&
    refused !== null &&
    refused.key === inputsKey;
  const fields = fieldErrorsOf(error);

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
            {t("guest.addPersonTitle", { guest: guestName })}
          </DialogTitle>
          <DialogDescription>{t("guest.addPersonBody")}</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSend) {
              submit({
                email: email.trim(),
                permissions: chosen,
                expected_owner_id: expectedOwner,
              });
            }
          }}
        >
          <div className="space-y-1.5">
            <Label htmlFor="portal-add-person-email">
              {t("guest.personEmail")}
            </Label>
            <Input
              id="portal-add-person-email"
              type="email"
              autoComplete="off"
              value={email}
              onChange={(e) => {
                setEmail(e.target.value);
              }}
            />
            <FieldError message={fields["email"]} />
          </div>
          <PermissionBoxes
            chosen={chosen}
            onChange={setChosen}
            held={EVERY_BOX}
            kind={kind}
          />
          <FieldError message={fields["permissions"]} />
          {error !== null && (riskCodesOf(error) === null || riskShown) && (
            <SaveError
              error={error}
              acknowledgeLabel={t("guest.addAnyway")}
              onAcknowledge={() => {
                if (refused !== null) {
                  submit({ ...refused.body, acknowledge_risks: true });
                }
              }}
            />
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              {t("guest.cancel")}
            </Button>
            <Button type="submit" disabled={!canSend}>
              {add.isPending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : null}
              {t("guest.add")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
