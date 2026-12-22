import { useState, type SyntheticEvent } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useAuthStore } from "@/stores/auth-store";
import type { UserListItem } from "@/types/api";
import { useChangeUserEmail } from "../api/rbac-queries";

interface EditUserDialogProps {
  user: UserListItem;
  onClose: () => void;
}

/**
 * Changes a local account's email address. The server decides who may
 * (handlers/users_email.go); this disables the field where the page can already
 * tell. Mounted only while open, and held open while the request is out.
 */
export function EditUserDialog({ user, onClose }: EditUserDialogProps) {
  const { t } = useTranslation("admin");
  const change = useChangeUserEmail();
  const settle = useSaveOutcome();
  const { hasGlobalPermission } = usePermissions();
  const self = useAuthStore((s) => s.user?.id) === user.id;
  const clearAuth = useAuthStore((s) => s.clearAuth);
  const [email, setEmail] = useState(user.email);
  const [error, setError] = useState<string | null>(null);

  // Your own account needs nothing more; another's takes what it holds.
  const blocked =
    user.auth_source !== "local"
      ? "notLocal"
      : self
        ? null
        : (user.role === "admin" || user.roles.length > 0) &&
            !hasGlobalPermission("manage", "role")
          ? "needsRoles"
          : (user.portal_machines ?? 0) > 0 &&
              !hasGlobalPermission("manage", "portal")
            ? "needsPortal"
            : null;
  const changed = email.trim() !== "" && email.trim() !== user.email;

  const save = (e: SyntheticEvent) => {
    e.preventDefault();
    if (!changed || blocked !== null || change.isPending) return;
    setError(null);
    // The server ended every session of this account, this one too.
    const signOut = () => {
      clearAuth({ byUser: true, notice: "emailChanged", announce: true });
    };
    const done = (saved: UserListItem) => {
      if (self) {
        signOut();
        return;
      }
      if (saved.invite_needed === true) {
        toast.warning(t("editUser.inviteAgain"));
      }
    };
    settle(change.mutateAsync({ id: user.id, email: email.trim() }), {
      action: t("editUser.saving", { email: user.email }),
      onSuccess: (saved) => {
        done(saved);
        onClose();
      },
      onLateSuccess: done,
      onError: (err) => {
        setError(
          describeError(err) ||
            "The request failed — check your connection and try again.",
        );
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !change.isPending) onClose();
      }}
    >
      <DialogContent aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>{t("editUser.title")}</DialogTitle>
        </DialogHeader>
        <form onSubmit={save} noValidate className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="edit-user-email">{t("editUser.email")}</Label>
            <Input
              id="edit-user-email"
              type="email"
              value={email}
              readOnly={blocked !== null}
              aria-invalid={error !== null}
              aria-describedby="edit-user-email-note"
              onChange={(e) => {
                setEmail(e.target.value);
                setError(null);
              }}
            />
            <div id="edit-user-email-note" className="space-y-1 text-sm">
              {blocked !== null && (
                <p className="text-muted-foreground">
                  {t(`editUser.${blocked}`)}
                </p>
              )}
              {blocked === null && changed && (
                <p>{t(self ? "editUser.warningSelf" : "editUser.warning")}</p>
              )}
              {error !== null && (
                <p role="alert" className="text-destructive">
                  {error}
                </p>
              )}
            </div>
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={change.isPending}
              onClick={onClose}
            >
              {t("common:cancel")}
            </Button>
            <Button
              type="submit"
              disabled={!changed || blocked !== null || change.isPending}
            >
              {change.isPending ? t("common:saving") : t("common:save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
