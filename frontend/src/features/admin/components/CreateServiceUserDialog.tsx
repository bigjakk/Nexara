import { useState, type SyntheticEvent } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import type { UserListItem } from "@/types/api";
import { useCreateServiceUser } from "../api/service-user-queries";

/** The server's rule (serviceUserNamePattern, internal/api/registry_users.go). */
const NAME = /^[a-z0-9]([a-z0-9._-]{0,62}[a-z0-9])?$/;

interface CreateServiceUserDialogProps {
  onClose: () => void;
  onCreated: (user: UserListItem) => void;
}

/** Mounted only while open, and held open while the request is out. */
export function CreateServiceUserDialog({
  onClose,
  onCreated,
}: CreateServiceUserDialogProps) {
  const { t } = useTranslation("admin");
  const create = useCreateServiceUser();
  const settle = useSaveOutcome();
  const [name, setName] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [role, setRole] = useState<"viewer" | "none">("viewer");
  const [error, setError] = useState<string | null>(null);
  const valid = NAME.test(name);

  const save = (e: SyntheticEvent) => {
    e.preventDefault();
    if (!valid || create.isPending) return;
    setError(null);
    settle(
      create.mutateAsync({
        name,
        rbac_role: role,
        ...(displayName.trim() === ""
          ? {}
          : { display_name: displayName.trim() }),
      }),
      {
        action: t("serviceUsers.creatingAction", { name }),
        onSuccess: onCreated,
        onError: (err) => {
          setError(describeError(err) || t("serviceUsers.createFailed"));
        },
      },
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !create.isPending) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("serviceUsers.create")}</DialogTitle>
          <DialogDescription>{t("serviceUsers.about")}</DialogDescription>
        </DialogHeader>
        <form onSubmit={save} noValidate className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="service-user-name">{t("serviceUsers.name")}</Label>
            <Input
              id="service-user-name"
              value={name}
              placeholder="backup-bot"
              maxLength={64}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
              aria-describedby="service-user-name-hint"
              aria-invalid={name !== "" && !valid}
              onChange={(e) => {
                setName(e.target.value.toLowerCase());
                setError(null);
              }}
            />
            <p
              id="service-user-name-hint"
              className="text-xs text-muted-foreground"
            >
              {t("serviceUsers.nameHint")}
            </p>
          </div>
          <div className="space-y-2">
            <Label htmlFor="service-user-display-name">
              {t("serviceUsers.displayName")}
            </Label>
            <Input
              id="service-user-display-name"
              value={displayName}
              placeholder={t("serviceUsers.optional")}
              maxLength={200}
              onChange={(e) => {
                setDisplayName(e.target.value);
              }}
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="service-user-role">
              {t("createUserDialog.role")}
            </Label>
            <Select
              value={role}
              onValueChange={(value) => {
                setRole(value === "none" ? "none" : "viewer");
              }}
            >
              <SelectTrigger id="service-user-role">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="viewer">
                  {t("createUserDialog.roleViewer")}
                </SelectItem>
                <SelectItem value="none">
                  {t("serviceUsers.roleNone")}
                </SelectItem>
              </SelectContent>
            </Select>
            <p className="text-xs text-muted-foreground">
              {t("serviceUsers.roleHint")}
            </p>
          </div>
          {error !== null && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={create.isPending}
              onClick={onClose}
            >
              {t("common:cancel")}
            </Button>
            <Button type="submit" disabled={!valid || create.isPending}>
              {create.isPending
                ? t("common:creating")
                : t("serviceUsers.create")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
