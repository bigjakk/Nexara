import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { APIKeyTable } from "@/features/settings/components/APIKeyTable";
import { CreateAPIKeyDialog } from "@/features/settings/components/CreateAPIKeyDialog";
import { RevokeAPIKeyDialog } from "@/features/settings/components/RevokeAPIKeyDialog";
import { describeError } from "@/lib/api-error";
import type { APIKeyResponse, UserListItem } from "@/types/api";
import {
  useCreateServiceUserKey,
  useRevokeServiceUserKey,
  useServiceUserKeys,
} from "../api/service-user-queries";

interface ServiceUserKeysDialogProps {
  user: UserListItem;
  onClose: () => void;
}

/**
 * A service user's API keys. Mounted only while open, and held open while a
 * create is out: the new key is shown once, by the dialog inside this one.
 */
export function ServiceUserKeysDialog({
  user,
  onClose,
}: ServiceUserKeysDialogProps) {
  const { t } = useTranslation("admin");
  const { data: keys, error } = useServiceUserKeys(user.id);
  const create = useCreateServiceUserKey(user.id);
  const revoke = useRevokeServiceUserKey(user.id);
  const [creating, setCreating] = useState(false);
  const [showRevoked, setShowRevoked] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<APIKeyResponse | null>(null);
  const list = useRef<HTMLDivElement>(null);
  const focusList = () => list.current;

  const revoked = (keys ?? []).filter((k) => k.is_revoked).length;
  const shown = (keys ?? []).filter((k) => showRevoked || !k.is_revoked);

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !create.isPending) onClose();
      }}
    >
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {t("serviceUsers.keysTitle", { name: user.email })}
          </DialogTitle>
          <DialogDescription>
            {t(
              user.is_active
                ? "serviceUsers.keysAbout"
                : "serviceUsers.keysOff",
            )}
          </DialogDescription>
        </DialogHeader>
        <div
          ref={list}
          tabIndex={-1}
          className="min-w-0 space-y-3 outline-none"
        >
          <div className="flex flex-wrap items-center justify-end gap-2">
            {revoked > 0 && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setShowRevoked((v) => !v);
                }}
              >
                {showRevoked
                  ? t("serviceUsers.hideRevoked")
                  : t("serviceUsers.showRevoked", { count: revoked })}
              </Button>
            )}
            <Button
              size="sm"
              onClick={() => {
                setCreating(true);
              }}
            >
              <Plus className="h-4 w-4" />
              {t("serviceUsers.createKey")}
            </Button>
          </div>
          {error !== null ? (
            <p role="alert" className="text-sm text-destructive">
              {describeError(error)}
            </p>
          ) : keys === undefined ? (
            <p className="text-sm text-muted-foreground">
              {t("common:loading")}
            </p>
          ) : (
            <APIKeyTable keys={shown} onRevoke={setRevokeTarget} />
          )}
        </div>

        <CreateAPIKeyDialog
          open={creating}
          onOpenChange={setCreating}
          create={create.mutateAsync}
          pending={create.isPending}
          fallbackFocus={focusList}
        />
        <RevokeAPIKeyDialog
          target={revokeTarget}
          onClose={() => {
            setRevokeTarget(null);
          }}
          revoke={revoke.mutateAsync}
          pending={revoke.isPending}
          fallbackFocus={focusList}
        />
      </DialogContent>
    </Dialog>
  );
}
