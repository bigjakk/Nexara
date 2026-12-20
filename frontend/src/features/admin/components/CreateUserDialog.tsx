import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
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
import { useCreateUser } from "../api/rbac-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";

interface CreateUserDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function CreateUserDialog({
  open,
  onOpenChange,
}: CreateUserDialogProps) {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");
  // The global role the account gets: none for a portal customer.
  const [rbacRole, setRbacRole] = useState<"viewer" | "none">("viewer");
  const [error, setError] = useState("");
  const { t } = useTranslation("admin");
  const createUser = useCreateUser();
  // The dialog shows a failure itself (the hook opts out of the app's toast),
  // and one that lands after it was closed is toasted instead.
  const settle = useSaveOutcome(open);

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError("");

    if (!email || !password) {
      setError(t("createUserDialog.required"));
      return;
    }

    const payload: {
      email: string;
      password: string;
      display_name?: string;
      rbac_role: "viewer" | "none";
    } = {
      email,
      password,
      rbac_role: rbacRole,
    };
    if (displayName) {
      payload.display_name = displayName;
    }

    // The dialog stays mounted while closed and is not reset on opening, so a
    // create that lands after it was closed clears the form too: reopened, it
    // would offer the new user's email and password again.
    const clear = () => {
      setEmail("");
      setPassword("");
      setDisplayName("");
      setRbacRole("viewer");
    };
    settle(createUser.mutateAsync(payload), {
      action: t("createUserDialog.creatingAction", { email }),
      onSuccess: () => {
        clear();
        onOpenChange(false);
      },
      onLateSuccess: (_result, now) => {
        if (!now.open) clear();
      },
      onError: (err: unknown) => {
        const msg =
          err instanceof Error
            ? err.message
            : t("createUserDialog.createFailed");
        setError(msg);
      },
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("usersPage.createUser")}</DialogTitle>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="email">Email</Label>
            <Input
              id="email"
              type="email"
              value={email}
              onChange={(e) => {
                setEmail(e.target.value);
              }}
              placeholder="user@example.com"
              required
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="display-name">Display name</Label>
            <Input
              id="display-name"
              value={displayName}
              onChange={(e) => {
                setDisplayName(e.target.value);
              }}
              placeholder="Optional"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="password">Password</Label>
            <Input
              id="password"
              type="password"
              value={password}
              onChange={(e) => {
                setPassword(e.target.value);
              }}
              placeholder="Minimum 8 characters"
              required
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="create-user-role">
              {t("createUserDialog.role")}
            </Label>
            <Select
              value={rbacRole}
              onValueChange={(value) => {
                setRbacRole(value === "none" ? "none" : "viewer");
              }}
            >
              <SelectTrigger id="create-user-role">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="viewer">
                  {t("createUserDialog.roleViewer")}
                </SelectItem>
                <SelectItem value="none">
                  {t("createUserDialog.roleNone")}
                </SelectItem>
              </SelectContent>
            </Select>
            <p className="text-xs text-muted-foreground">
              {t("createUserDialog.roleHint")}
            </p>
          </div>
          {error && <p className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                onOpenChange(false);
              }}
            >
              {t("common:cancel")}
            </Button>
            <Button type="submit" disabled={createUser.isPending}>
              {createUser.isPending
                ? t("common:creating")
                : t("usersPage.createUser")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
