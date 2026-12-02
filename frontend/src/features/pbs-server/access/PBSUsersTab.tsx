import { useState } from "react";
import { Eye, LockOpen, Pencil, Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { DateTime } from "@/components/DateTime";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Panel } from "@/components/page/Panel";
import { SelfCredentialConfirm } from "@/features/access/components/SelfCredentialConfirm";
import { isOverridable } from "@/features/access/components/selfCredentialRefusal";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { toast } from "sonner";
import {
  useDeletePBSUser,
  usePBSUsers,
  useUnlockPBSUserTFA,
  type PBSUser,
} from "./api/pbs-access-queries";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { PBSShowPermissionsDialog } from "./components/PBSShowPermissionsDialog";
import { PBSUserDialog } from "./components/PBSUserDialog";
import {
  isEnabled,
  isExpired,
  isOwnUser,
  isTfaLocked,
  nameOf,
  realmOf,
} from "./lib/pbs-access";

/** PBS's User Management (www/config/UserView.js), without Change Password: PBS refuses a token there. */
export function PBSUsersTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const query = usePBSUsers(pbsId);
  const del = useDeletePBSUser(pbsId);
  const unlock = useUnlockPBSUserTFA(pbsId);
  const settle = useSaveOutcome(null);
  const ownTokenId =
    usePBSServers().data?.find((s) => s.id === pbsId)?.token_id ?? "";

  const [editing, setEditing] = useState<string | null | undefined>(undefined);
  const [removing, setRemoving] = useState<PBSUser | null>(null);
  const [unlocking, setUnlocking] = useState<PBSUser | null>(null);
  const [showing, setShowing] = useState<string | null>(null);
  const [override, setOverride] = useState<{
    userid: string;
    message: string;
  } | null>(null);

  const writable = can.server("manage", "pbs") && can.server("manage", "access");
  const removable = can.server("delete", "pbs") && can.server("manage", "access");
  const now = Date.now() / 1000;
  const users = query.data ?? [];
  const onlyOwn =
    users.length === 1 && users[0] !== undefined && isOwnUser(users[0].userid, ownTokenId);

  const remove = (user: PBSUser, force: boolean) => {
    settle(del.mutateAsync({ userid: user.userid, force }), {
      action: t("users.removing", { userid: user.userid }),
      onSuccess: () => {
        setOverride(null);
      },
      onError: (err) => {
        if (isOverridable(err)) {
          setOverride({ userid: user.userid, message: err.message });
          return;
        }
        setOverride(null);
        toast.error(describeError(err) || t("users.saveFailed"));
      },
    });
  };

  return (
    <div className="space-y-4">
      <Panel
        title={t("users.title")}
        flush
        actions={
          <Button
            size="sm"
            disabled={!writable}
            onClick={() => {
              setEditing(null);
            }}
          >
            <Plus className="mr-1.5 h-4 w-4" />
            {t("users.add")}
          </Button>
        }
      >
        {query.isError ? (
          <div className="space-y-3 px-4 pb-4">
            <PBSPrivilegeNotice error={query.error} />
            <QueryStateNotice
              query={query}
              subject={t("users.title").toLowerCase()}
              empty={t("users.empty")}
            />
          </div>
        ) : users.length === 0 ? (
          <div className="px-4 pb-4">
            <QueryStateNotice
              query={query}
              subject={t("users.title").toLowerCase()}
              empty={t("users.empty")}
            />
          </div>
        ) : (
          <>
            {onlyOwn && (
              <p className="px-4 pb-3 text-sm text-muted-foreground">
                {t("common.onlyOwnUser")}
              </p>
            )}
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("users.name")}</TableHead>
                  <TableHead>{t("users.realm")}</TableHead>
                  <TableHead>{t("common.enabled")}</TableHead>
                  <TableHead>{t("users.expire")}</TableHead>
                  <TableHead>{t("users.fullName")}</TableHead>
                  <TableHead>{t("users.tfaLock")}</TableHead>
                  <TableHead>{t("common.comment")}</TableHead>
                  <TableHead className="w-0" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {users.map((user) => (
                  <TableRow key={user.userid}>
                    <TableCell className="font-mono text-[12.5px]">
                      {nameOf(user.userid)}
                    </TableCell>
                    <TableCell>{realmOf(user.userid)}</TableCell>
                    <TableCell>
                      {isEnabled(user) ? t("common:yes") : t("common:no")}
                    </TableCell>
                    <TableCell>
                      {(user.expire ?? 0) > 0 ? (
                        <span className="inline-flex items-center gap-1.5">
                          <DateTime value={(user.expire ?? 0) * 1000} />
                          {isExpired(user, now) && (
                            <Badge variant="destructive">
                              {t("common.expired")}
                            </Badge>
                          )}
                        </span>
                      ) : (
                        t("common.never")
                      )}
                    </TableCell>
                    <TableCell>
                      {[user.firstname, user.lastname]
                        .filter((p) => p !== undefined && p !== "")
                        .join(" ")}
                    </TableCell>
                    <TableCell>
                      {isTfaLocked(user, now) ? t("users.locked") : ""}
                    </TableCell>
                    <TableCell className="max-w-[16rem] truncate">
                      {user.comment}
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end gap-1">
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("users.edit")} ${user.userid}`}
                          disabled={!writable}
                          onClick={() => {
                            setEditing(user.userid);
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                        {isTfaLocked(user, now) && (
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`${t("users.unlockTfa")} ${user.userid}`}
                            disabled={!writable}
                            onClick={() => {
                              setUnlocking(user);
                            }}
                          >
                            <LockOpen className="h-4 w-4" />
                          </Button>
                        )}
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("common.showPermissions")} ${user.userid}`}
                          onClick={() => {
                            setShowing(user.userid);
                          }}
                        >
                          <Eye className="h-4 w-4" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("users.remove")} ${user.userid}`}
                          disabled={!removable}
                          onClick={() => {
                            setRemoving(user);
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </>
        )}
      </Panel>

      {editing !== undefined && (
        <PBSUserDialog
          pbsId={pbsId}
          userid={editing}
          onClose={() => {
            setEditing(undefined);
          }}
        />
      )}
      {showing !== null && (
        <PBSShowPermissionsDialog
          pbsId={pbsId}
          authId={showing}
          onClose={() => {
            setShowing(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        title={(u) => t("users.removeTitle", { userid: u.userid })}
        description={() => t("users.removeBody")}
        confirmLabel={t("users.remove")}
        onConfirm={(u) => {
          remove(u, false);
        }}
      />
      <ConfirmDeleteDialog
        target={unlocking}
        onClose={() => {
          setUnlocking(null);
        }}
        title={(u) => t("users.unlockTitle", { userid: u.userid })}
        description={(u) => t("users.unlockBody", { userid: u.userid })}
        confirmLabel={t("users.unlockTfa")}
        destructive={false}
        onConfirm={(u) => {
          settle(unlock.mutateAsync(u.userid), {
            action: t("users.unlocking", { userid: u.userid }),
            onSuccess: (res) => {
              toast.success(
                res.was_locked
                  ? t("users.unlocked", { userid: u.userid })
                  : t("users.wasNotLocked", { userid: u.userid }),
              );
            },
            onError: (err) => {
              toast.error(describeError(err) || t("users.saveFailed"));
            },
          });
        }}
      />
      {override !== null && (
        <SelfCredentialConfirm
          title={t("users.ownUserTitle")}
          message={override.message}
          warning={t("common.ownCredentialWarning")}
          confirmValue={override.userid}
          actionLabel={t("users.remove")}
          pending={del.isPending}
          onCancel={() => {
            setOverride(null);
          }}
          onConfirm={() => {
            remove({ userid: override.userid }, true);
          }}
        />
      )}
    </div>
  );
}

