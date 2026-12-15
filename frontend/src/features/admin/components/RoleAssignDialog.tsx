import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Trash2 } from "lucide-react";
import {
  useUserRoles,
  useRoles,
  useAssignRole,
  useRevokeRole,
} from "../api/rbac-queries";
import { useAuth } from "@/hooks/useAuth";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { ConfirmRequiredWarning } from "@/components/ConfirmRequiredWarning";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";
import type { RBACUserRole } from "@/types/api";

interface RoleAssignDialogProps {
  userId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function RoleAssignDialog({
  userId,
  open,
  onOpenChange,
}: RoleAssignDialogProps) {
  const { data: userRoles, isLoading: rolesLoading } = useUserRoles(userId);
  const { data: allRoles } = useRoles();
  const assignRole = useAssignRole();
  const revokeRole = useRevokeRole();
  const { user } = useAuth();
  const [pendingRevoke, setPendingRevoke] = useState<RBACUserRole | null>(null);

  const [selectedRoleId, setSelectedRoleId] = useState("");
  const { t } = useTranslation("portal-admin");
  const settle = useSaveOutcome(open);
  const [confirm, setConfirm] = useState<ConfirmRequired | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [askedRole, setAskedRole] = useState("");

  // `acknowledged` is the answer to the portal-account prompt, which the server
  // asks for when the account owns or belongs to a portal machine.
  // The role is the one the request was sent for, and the prompt resends that
  // one: the selection may have moved while the request was out.
  const handleAssign = (roleId: string, acknowledged = false) => {
    if (!roleId) return;
    setError(null);
    settle(
      assignRole.mutateAsync({
        userId,
        role_id: roleId,
        scope_type: "global",
        ...(acknowledged ? { acknowledge_portal_account: true } : {}),
      }),
      {
        action: "Assigning the role",
        onSuccess: () => {
          setSelectedRoleId("");
          setConfirm(null);
        },
        onError: (err) => {
          const gate = confirmRequiredFromError(
            err,
            ["portal_account_ack_required"],
            userId,
          );
          setConfirm(gate);
          setAskedRole(roleId);
          if (gate === null) setError(describeError(err));
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>Manage role assignments</DialogTitle>
        </DialogHeader>

        <div className="space-y-4">
          {/* Current roles */}
          <div className="space-y-2">
            <h3 className="text-sm font-medium">Assigned roles</h3>
            {rolesLoading ? (
              <p className="text-sm text-muted-foreground">Loading...</p>
            ) : userRoles?.length === 0 ? (
              <p className="text-sm text-muted-foreground">No roles assigned</p>
            ) : (
              <div className="divide-y border-y">
                {userRoles?.map((ur) => (
                  <div
                    key={ur.id}
                    className="flex items-center justify-between gap-3 py-1.5"
                  >
                    <div className="flex min-w-0 flex-wrap items-center gap-2 text-sm">
                      <span className="font-medium">{ur.role_name}</span>
                      <span className="text-muted-foreground">
                        {ur.scope_type}
                      </span>
                      {ur.is_builtin && (
                        <Badge variant="secondary" className="text-xs">
                          built-in
                        </Badge>
                      )}
                    </div>
                    <Button
                      aria-label={`Revoke ${ur.role_name} at ${ur.scope_type} scope`}
                      variant="ghost"
                      size="icon"
                      className="h-7 w-7 shrink-0 text-muted-foreground hover:text-destructive"
                      onClick={() => {
                        setPendingRevoke(ur);
                      }}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Assign new role */}
          <div className="space-y-2">
            <h3 className="text-sm font-medium">Assign new role</h3>
            <div className="flex items-center gap-2">
              <Select
                value={selectedRoleId}
                onValueChange={(id) => {
                  // The acknowledgement was for the role asked about.
                  setConfirm(null);
                  setSelectedRoleId(id);
                }}
              >
                <SelectTrigger className="flex-1">
                  <SelectValue placeholder="Select a role..." />
                </SelectTrigger>
                <SelectContent>
                  {allRoles?.map((role) => (
                    <SelectItem key={role.id} value={role.id}>
                      {role.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Button
                onClick={() => {
                  handleAssign(selectedRoleId);
                }}
                disabled={!selectedRoleId || assignRole.isPending}
                size="sm"
              >
                Assign
              </Button>
            </div>
            {error !== null && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            {confirm !== null && confirm.target === userId && (
              <ConfirmRequiredWarning
                title={t("roleAck.title")}
                message={confirm.message}
                confirmLabel={t("roleAck.confirm")}
                pending={assignRole.isPending}
                onConfirm={() => {
                  handleAssign(askedRole, true);
                }}
                onCancel={() => {
                  setConfirm(null);
                }}
              />
            )}
          </div>
        </div>
        <ConfirmDeleteDialog
          target={pendingRevoke}
          onClose={() => {
            setPendingRevoke(null);
          }}
          onConfirm={(ur) => {
            revokeRole.mutate({
              userId: ur.user_id,
              assignmentId: ur.id,
            });
          }}
          title={(ur) => `Revoke ${ur.role_name} at ${ur.scope_type} scope?`}
          // RevokeUserRole deletes the one user_roles row and calls
          // RBACEngine.InvalidateUser, which drops the cached permission set,
          // so the next request is checked against what is left. The server
          // has no last-administrator guard.
          description={(ur) => (
            <>
              The permissions this assignment grants are withdrawn from the
              user&apos;s next request, unless another assignment also grants
              them.
              {user !== null && ur.user_id === user.id && (
                <>
                  {" "}
                  <strong>
                    This is your own account. If this role is what lets you
                    manage roles, you will not be able to assign it back —
                    another administrator will have to.
                  </strong>
                </>
              )}
            </>
          )}
          confirmLabel="Revoke"
        />
      </DialogContent>
    </Dialog>
  );
}
