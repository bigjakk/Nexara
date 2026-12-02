import { useId, useRef, useState } from "react";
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
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { SelfCredentialConfirm } from "@/features/access/components/SelfCredentialConfirm";
import { isOverridable } from "@/features/access/components/selfCredentialRefusal";
import { usePBSDatastores } from "@/features/backup/api/backup-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  usePBSRoles,
  usePBSUsers,
  useUpdatePBSACL,
} from "../api/pbs-access-queries";
import { aclPathChoices } from "../lib/acl-paths";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/** PBS's Add User Permission and Add API Token Permission (www/window/ACLEdit.js). */
export function PBSACLDialog({
  pbsId,
  kind,
  path: fixedPath,
  onClose,
}: {
  pbsId: string;
  kind: "user" | "token";
  /** The path the grid is limited to, which the entry starts on. */
  path?: string | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const update = useUpdatePBSACL(pbsId);
  const settle = useSaveOutcome();
  const users = usePBSUsers(pbsId, { includeTokens: kind === "token" });
  const roles = usePBSRoles(pbsId);
  const stores = usePBSDatastores(pbsId);
  const listId = useId();

  const subjects = (users.data ?? []).flatMap((u) =>
    kind === "user" ? [u.userid] : (u.tokens ?? []).map((tok) => tok.tokenid),
  );
  const roleNames = [
    ...new Set(["NoAccess", ...(roles.data ?? []).map((r) => r.roleid)]),
  ];

  const [path, setPath] = useState(fixedPath ?? "/");
  const [authId, setAuthId] = useState("");
  const [role, setRole] = useState("NoAccess");
  const [propagate, setPropagate] = useState(true);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState<string | null>(null);
  const sending = useRef(false);

  const subject = authId === "" ? (subjects[0] ?? "") : authId;
  const valid = path.trim() !== "" && subject !== "";

  const send = (force: boolean) => {
    if (sending.current || !valid) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync({
      path: path.trim(),
      role,
      authId: subject,
      propagate,
      ...(force ? { force: true } : {}),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("permissions.granting", { role, authId: subject }),
      onSuccess: onClose,
      onError: (err) => {
        if (isOverridable(err)) {
          setConflict(err.message);
        } else {
          setError(describeError(err) || t("permissions.saveFailed"));
        }
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {kind === "user"
              ? t("permissions.addUserTitle")
              : t("permissions.addTokenTitle")}
          </DialogTitle>
          <DialogDescription className="sr-only">
            {t("permissions.tabTitle")}
          </DialogDescription>
        </DialogHeader>
        <FieldGrid>
          <Field label={t("permissions.path")} htmlFor="pbs-acl-path">
            <Input
              id="pbs-acl-path"
              list={listId}
              value={path}
              autoComplete="off"
              onChange={(e) => {
                setPath(e.target.value);
              }}
            />
            <datalist id={listId}>
              {aclPathChoices((stores.data ?? []).map((s) => s.store)).map(
                (p) => (
                  <option key={p} value={p} />
                ),
              )}
            </datalist>
          </Field>
          <Field
            label={
              kind === "user"
                ? t("permissions.userField")
                : t("permissions.apiToken")
            }
            htmlFor="pbs-acl-subject"
          >
            <select
              id="pbs-acl-subject"
              className={selectClass}
              value={subject}
              onChange={(e) => {
                setAuthId(e.target.value);
              }}
            >
              {subjects.length === 0 && (
                <option value="">{t("permissions.noUsers")}</option>
              )}
              {subjects.map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t("permissions.role")} htmlFor="pbs-acl-role">
            <select
              id="pbs-acl-role"
              className={selectClass}
              value={role}
              onChange={(e) => {
                setRole(e.target.value);
              }}
            >
              {roleNames.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </Field>
          <CheckField
            id="pbs-acl-propagate"
            label={t("permissions.propagate")}
            checked={propagate}
            onCheckedChange={setPropagate}
          />
        </FieldGrid>
        {error !== "" && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            disabled={!valid || update.isPending}
            onClick={() => {
              send(false);
            }}
          >
            {update.isPending ? t("common.working") : t("permissions.add")}
          </Button>
        </DialogFooter>
        {conflict !== null && (
          <SelfCredentialConfirm
            title={t("permissions.ownTitle")}
            message={conflict}
            warning={t("common.ownCredentialWarning")}
            confirmValue={subject}
            actionLabel={t("permissions.ownAction")}
            pending={update.isPending}
            onCancel={() => {
              setConflict(null);
            }}
            onConfirm={() => {
              setConflict(null);
              send(true);
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
