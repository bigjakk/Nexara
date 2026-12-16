import { useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Loader2, Mail, Pencil, Trash2, UserPlus } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useIsMobile } from "@/hooks/useIsMobile";
import type { PortalMachineDetail, PortalMember } from "@/types/api";
import {
  usePortalInviteResend,
  usePortalPeople,
  usePortalPersonRemove,
  usePortalPersonSave,
} from "../api/portal-people";
import { isImpliedBy, PERMISSION_GROUPS } from "../lib/permissions";
import { PersonDialog } from "./PersonDialog";

const CHECKBOXES = PERMISSION_GROUPS.flatMap((g) => g.permissions);

function summary(
  m: PortalMember,
  t: TFunction<"portal">,
  kind: "vm" | "container",
): string {
  if (m.is_owner) return t("perm.summaryAll");
  const names = m.permissions
    .filter((p) => CHECKBOXES.some((c) => c === p))
    // A read that another box implies adds nothing to the line.
    .filter((p) => !isImpliedBy(p, m.permissions))
    .filter((p) => p !== "settings.password" || kind === "vm")
    .map((p) => t(`perm.names.${p}`));
  return names.length === 0 ? t("perm.summaryNone") : names.join(", ");
}

/** The people on the machine: invite, edit, remove, resend. */
export function PeopleTab({ machine }: { machine: PortalMachineDetail }) {
  const { t } = useTranslation("portal");
  const isMobile = useIsMobile();
  const query = usePortalPeople(machine.id);
  const save = usePortalPersonSave(machine.id);
  const remove = usePortalPersonRemove(machine.id);
  const resend = usePortalInviteResend(machine.id);
  // `null` closed; `"invite"` the empty dialog; a member edits them.
  const [dialog, setDialog] = useState<"invite" | PortalMember | null>(null);
  const [removing, setRemoving] = useState<PortalMember | null>(null);

  if (query.isPending) return <Skeleton className="h-32 w-full" />;
  if (query.data === undefined) {
    return (
      <p role="alert" className="text-sm text-muted-foreground">
        {t("people.loadFailed")}
      </p>
    );
  }
  const { items, limit, invites_ready } = query.data;
  const canInvite = machine.permissions.includes("user.create");
  const readOnly = machine.suspended || !machine.available;
  // A lowered limit keeps everyone, so "over" counts as full too.
  const full = items.filter((m) => !m.is_owner).length >= limit;

  const submit = (email: string, permissions: string[]) => {
    const editing = dialog !== null && dialog !== "invite" ? dialog : null;
    save.mutate(
      { userId: editing?.id ?? null, email, permissions },
      {
        onSuccess: (r) => {
          setDialog(null);
          if (r.mail === "sent") toast.success(t("people.invitedSent"));
          else if (r.mail === "failed") toast.error(t("people.mailFailed"));
        },
      },
    );
  };

  return (
    <Panel
      title={t("people.title")}
      aside={t("people.count", {
        count: items.filter((m) => !m.is_owner).length,
        limit,
      })}
      actions={
        canInvite && (
          <Button
            size="sm"
            disabled={!invites_ready || readOnly || full}
            onClick={() => {
              setDialog("invite");
            }}
          >
            <UserPlus className="h-4 w-4" />
            {t("people.invite")}
          </Button>
        )
      }
    >
      {canInvite && !invites_ready && (
        <p className="mb-3 text-sm text-muted-foreground">
          {t("people.invitesNotReady")}
        </p>
      )}
      {canInvite && invites_ready && full && (
        <p className="mb-3 text-sm text-muted-foreground">
          {limit === 0
            ? t("people.invitesOff")
            : t("people.errors.too_many_people")}
        </p>
      )}
      {items.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("people.empty")}</p>
      ) : (
        <ul className="divide-y">
          {items.map((m) => (
            <li
              key={m.id}
              className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="break-all text-sm font-medium">
                    {m.email}
                  </span>
                  {m.is_you && (
                    <span className="text-xs text-muted-foreground">
                      {t("people.you")}
                    </span>
                  )}
                  <Badge variant={m.is_owner ? "default" : "secondary"}>
                    {m.is_owner
                      ? t("people.owner")
                      : m.status === "invited"
                        ? t("people.invited")
                        : t("people.active")}
                  </Badge>
                </div>
                <p className="break-words text-xs text-muted-foreground">
                  {summary(m, t, machine.kind)}
                </p>
              </div>
              {m.can_manage && (
                <div
                  className={
                    isMobile ? "flex w-full flex-wrap gap-2" : "flex gap-2"
                  }
                >
                  {m.status === "invited" && canInvite && (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={readOnly || resend.isPending}
                      onClick={() => {
                        resend.mutate(m.id);
                      }}
                    >
                      {resend.isPending && resend.variables === m.id ? (
                        <Loader2 className="h-4 w-4 animate-spin" />
                      ) : (
                        <Mail className="h-4 w-4" />
                      )}
                      {t("people.resend")}
                    </Button>
                  )}
                  {machine.permissions.includes("user.update") && (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={readOnly}
                      onClick={() => {
                        setDialog(m);
                      }}
                    >
                      <Pencil className="h-4 w-4" />
                      {t("people.edit")}
                    </Button>
                  )}
                  {machine.permissions.includes("user.delete") && (
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setRemoving(m);
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                      {t("people.remove")}
                    </Button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {dialog !== null && (
        <PersonDialog
          key={dialog === "invite" ? "invite" : dialog.id}
          member={dialog === "invite" ? null : dialog}
          held={machine.permissions}
          kind={machine.kind}
          busy={save.isPending}
          onClose={() => {
            setDialog(null);
          }}
          onSave={submit}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(m) => {
          remove.mutate(m.id);
        }}
        title={(m) => t("people.removeTitle", { email: m.email })}
        description={() => t("people.removeDescription")}
        confirmLabel={t("people.removeConfirm")}
        cancelLabel={t("people.cancel")}
      />
    </Panel>
  );
}
