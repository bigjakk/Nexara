import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MoreHorizontal, Plus } from "lucide-react";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { DateTime } from "@/components/DateTime";
import { Panel } from "@/components/page/Panel";
import type { UserListItem } from "@/types/api";
import { useUpdateUser } from "../api/rbac-queries";
import { CreateServiceUserDialog } from "./CreateServiceUserDialog";
import { ServiceUserKeysDialog } from "./ServiceUserKeysDialog";

interface ServiceUsersPanelProps {
  users: UserListItem[];
  canManageRoles: boolean;
  onManageRoles: (userId: string) => void;
  onDelete: (user: UserListItem) => void;
}

/** The accounts programs use through API keys, which nobody signs in to. */
export function ServiceUsersPanel({
  users,
  canManageRoles,
  onManageRoles,
  onDelete,
}: ServiceUsersPanelProps) {
  const { t } = useTranslation("admin");
  const updateUser = useUpdateUser();
  const [creating, setCreating] = useState(false);
  const [keysOf, setKeysOf] = useState<UserListItem | null>(null);
  // The row as the list has it now; a new one is not in it yet.
  const keysUser = users.find((u) => u.id === keysOf?.id) ?? keysOf;

  return (
    <>
      <Panel
        flush
        title={t("serviceUsers.title")}
        actions={
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              setCreating(true);
            }}
          >
            <Plus className="h-4 w-4" />
            {t("serviceUsers.create")}
          </Button>
        }
      >
        {users.length === 0 ? (
          <p className="px-[18px] py-6 text-sm text-muted-foreground">
            {t("serviceUsers.about")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("serviceUsers.name")}</TableHead>
                <TableHead className="whitespace-nowrap">
                  {t("serviceUsers.activeKeys")}
                </TableHead>
                <TableHead className="whitespace-nowrap">
                  {t("serviceUsers.lastUsed")}
                </TableHead>
                <TableHead>{t("usersPage.roles")}</TableHead>
                <TableHead>{t("usersPage.active")}</TableHead>
                <TableHead>{t("usersPage.created")}</TableHead>
                <TableHead className="w-40">
                  <span className="sr-only">{t("common:actions")}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {users.map((user) => (
                <TableRow key={user.id}>
                  <TableCell>
                    <div className="whitespace-nowrap font-medium">
                      {user.email}
                    </div>
                    {user.display_name !== user.email && (
                      <div className="text-[12.5px] text-muted-foreground">
                        {user.display_name}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {user.api_key_count ?? 0}
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-muted-foreground">
                    <DateTime
                      value={user.api_key_last_used_at ?? null}
                      fallback={t("serviceUsers.never")}
                    />
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap gap-1">
                      {user.roles.length > 0 ? (
                        user.roles.map((role) => (
                          <Badge key={role} variant="secondary">
                            {role}
                          </Badge>
                        ))
                      ) : (
                        <span className="text-muted-foreground">
                          {t("usersPage.noRoles")}
                        </span>
                      )}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Switch
                      aria-label={t("usersPage.isActiveLabel", {
                        email: user.email,
                      })}
                      checked={user.is_active}
                      onCheckedChange={(checked) => {
                        updateUser.mutate({ id: user.id, is_active: checked });
                      }}
                    />
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-muted-foreground">
                    <DateTime value={user.created_at} kind="date" />
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center justify-end gap-1">
                      <Button
                        aria-label={t("serviceUsers.keysFor", {
                          name: user.email,
                        })}
                        variant="ghost"
                        size="sm"
                        onClick={() => {
                          setKeysOf(user);
                        }}
                      >
                        {t("serviceUsers.keys")}
                      </Button>
                      {canManageRoles && (
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => {
                            onManageRoles(user.id);
                          }}
                        >
                          {t("manageRoles")}
                        </Button>
                      )}
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button
                            aria-label={t("usersPage.moreActionsFor", {
                              email: user.email,
                            })}
                            variant="ghost"
                            size="icon"
                            className="h-8 w-8"
                          >
                            <MoreHorizontal className="h-4 w-4" />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem
                            className="text-destructive focus:text-destructive"
                            onClick={() => {
                              onDelete(user);
                            }}
                          >
                            {t("serviceUsers.delete")}
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {creating && (
        <CreateServiceUserDialog
          onClose={() => {
            setCreating(false);
          }}
          onCreated={(user) => {
            // It can do nothing without a key, so that comes next.
            setCreating(false);
            setKeysOf(user);
          }}
        />
      )}

      {keysUser && (
        <ServiceUserKeysDialog
          key={keysUser.id}
          user={keysUser}
          onClose={() => {
            setKeysOf(null);
          }}
        />
      )}
    </>
  );
}
