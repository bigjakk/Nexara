import { useRef, useState, type ReactNode } from "react";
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
import { Skeleton } from "@/components/ui/skeleton";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { ExpireField } from "@/features/access/components/UserForms";
import { SelfCredentialConfirm } from "@/features/access/components/SelfCredentialConfirm";
import { isOverridable } from "@/features/access/components/selfCredentialRefusal";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { dateInputToEpoch, epochToDateInput } from "@/lib/format";
import {
  useCreatePBSUser,
  usePBSRealms,
  usePBSUser,
  useUpdatePBSUser,
  type PBSUser,
} from "../api/pbs-access-queries";
import { isEnabled, nameOf, realmOf } from "../lib/pbs-access";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50";

/** The realm types whose users have a password PBS sets (the auth domains with pwchange: pam and pbs). */
const PASSWORD_REALMS = new Set(["pam", "pbs"]);

interface UserDraft {
  name: string;
  realm: string;
  password: string;
  confirm: string;
  expire: string;
  enable: boolean;
  firstname: string;
  lastname: string;
  email: string;
  comment: string;
}

function draftOf(user: PBSUser | null): UserDraft {
  return {
    name: user ? nameOf(user.userid) : "",
    realm: user ? realmOf(user.userid) : "pbs",
    password: "",
    confirm: "",
    expire: epochToDateInput(user?.expire),
    enable: user ? isEnabled(user) : true,
    firstname: user?.firstname ?? "",
    lastname: user?.lastname ?? "",
    email: user?.email ?? "",
    comment: user?.comment ?? "",
  };
}

const TEXT_FIELDS = ["firstname", "lastname", "email", "comment"] as const;

/**
 * What an edit sends PBS: only what moved, with a cleared text field as a
 * delete, as PBS's own editor sends it.
 */
function userChange(opened: PBSUser, draft: UserDraft) {
  const set: Record<string, string | boolean | number> = {};
  const clear: string[] = [];
  for (const key of TEXT_FIELDS) {
    const before = opened[key] ?? "";
    const now = draft[key].trim();
    if (now === before) continue;
    if (now === "") clear.push(key);
    else set[key] = now;
  }
  if (draft.enable !== isEnabled(opened)) set["enable"] = draft.enable;
  // The day, as the field shows it: a stored expiry that is not midnight would
  // otherwise read as changed after the round trip through the date input.
  if (draft.expire !== epochToDateInput(opened.expire)) {
    set["expire"] = dateInputToEpoch(draft.expire);
  }
  return { set, clear };
}

/** PBS's Add and Edit User (www/window/UserEdit.js). A user is added or read afresh to be edited. */
export function PBSUserDialog({
  pbsId,
  userid,
  onClose,
}: {
  pbsId: string;
  /** The user edited; null adds one. */
  userid: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {userid === null
              ? t("users.addTitle")
              : t("users.editTitle", { userid })}
          </DialogTitle>
          <DialogDescription className="sr-only">
            {t("users.title")}
          </DialogDescription>
        </DialogHeader>
        {userid === null ? (
          <CreateUser pbsId={pbsId} onClose={onClose} />
        ) : (
          <EditUser pbsId={pbsId} userid={userid} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function CreateUser({
  pbsId,
  onClose,
}: {
  pbsId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const create = useCreatePBSUser(pbsId);
  const settle = useSaveOutcome();
  const realms = usePBSRealms(pbsId);
  const [draft, setDraft] = useState(() => draftOf(null));
  const [error, setError] = useState("");
  const sending = useRef(false);

  const patch = (next: Partial<UserDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const realmType = realms.data?.find((r) => r.realm === draft.realm)?.type;
  const maySetPassword =
    realmType === undefined
      ? draft.realm === "pbs" || draft.realm === "pam"
      : PASSWORD_REALMS.has(realmType);
  const passwordSet = maySetPassword && draft.password !== "";
  const mismatch = passwordSet && draft.password !== draft.confirm;
  const short =
    passwordSet && (draft.password.length < 8 || draft.password.length > 64);
  const valid = draft.name.trim() !== "" && !mismatch && !short;

  const onSave = () => {
    if (sending.current || !valid) return;
    sending.current = true;
    setError("");
    const id = `${draft.name.trim()}@${draft.realm}`;
    const expire = dateInputToEpoch(draft.expire);
    const sent = create.mutateAsync({
      userid: id,
      ...(passwordSet ? { password: draft.password } : {}),
      ...(draft.enable ? {} : { enable: false }),
      ...(expire > 0 ? { expire } : {}),
      ...Object.fromEntries(
        TEXT_FIELDS.flatMap((key) =>
          draft[key].trim() === "" ? [] : [[key, draft[key].trim()]],
        ),
      ),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("users.adding", { userid: id }),
      onSuccess: onClose,
      onError: (err) => {
        setError(describeError(err) || t("users.saveFailed"));
      },
    });
  };

  return (
    <>
      <UserFields
        draft={draft}
        patch={patch}
        realmField={
          <Field label={t("users.realm")} htmlFor="pbs-user-realm">
            <select
              id="pbs-user-realm"
              className={selectClass}
              value={draft.realm}
              onChange={(e) => {
                patch({ realm: e.target.value });
              }}
            >
              {[
                ...new Set([draft.realm, ...(realms.data ?? []).map((r) => r.realm)]),
              ].map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </Field>
        }
        nameField={
          <Field label={t("users.name")} htmlFor="pbs-user-name">
            <Input
              id="pbs-user-name"
              value={draft.name}
              autoComplete="off"
              onChange={(e) => {
                patch({ name: e.target.value });
              }}
            />
          </Field>
        }
        passwordFields={
          maySetPassword ? (
            <>
              <Field
                label={t("users.password")}
                htmlFor="pbs-user-password"
                hint={t("users.passwordHint")}
                error={short ? t("users.passwordShort") : undefined}
              >
                <Input
                  id="pbs-user-password"
                  type="password"
                  autoComplete="new-password"
                  value={draft.password}
                  onChange={(e) => {
                    patch({ password: e.target.value });
                  }}
                />
              </Field>
              <Field
                label={t("users.confirmPassword")}
                htmlFor="pbs-user-confirm"
                error={mismatch ? t("users.passwordMismatch") : undefined}
              >
                <Input
                  id="pbs-user-confirm"
                  type="password"
                  autoComplete="new-password"
                  value={draft.confirm}
                  onChange={(e) => {
                    patch({ confirm: e.target.value });
                  }}
                />
              </Field>
            </>
          ) : null
        }
      />
      {error !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button disabled={!valid || create.isPending} onClick={onSave}>
          {create.isPending ? t("common.working") : t("users.add")}
        </Button>
      </DialogFooter>
    </>
  );
}

function EditUser({
  pbsId,
  userid,
  onClose,
}: {
  pbsId: string;
  userid: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const query = usePBSUser(pbsId, userid);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">{t("common.loadFailed")}</p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={() => {
              void query.refetch();
            }}
          >
            {t("common:refresh")}
          </Button>
        </DialogFooter>
      </>
    ) : (
      <Skeleton className="h-48" />
    );
  }
  return (
    <EditUserForm
      key={generation}
      pbsId={pbsId}
      opened={opened}
      reload={reload}
      onClose={onClose}
    />
  );
}

function EditUserForm({
  pbsId,
  opened,
  reload,
  onClose,
}: {
  pbsId: string;
  opened: PBSUser;
  reload: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const update = useUpdatePBSUser(pbsId);
  const settle = useSaveOutcome();
  const [draft, setDraft] = useState(() => draftOf(opened));
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const [conflict, setConflict] = useState<string | null>(null);
  const sending = useRef(false);
  const change = userChange(opened, draft);
  const unchanged =
    Object.keys(change.set).length === 0 && change.clear.length === 0;

  const send = (force: boolean) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync({
      userid: opened.userid,
      ...change.set,
      ...(change.clear.length > 0 ? { delete: change.clear } : {}),
      ...(opened.digest !== undefined ? { digest: opened.digest } : {}),
      ...(force ? { force: true } : {}),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("users.saving", { userid: opened.userid }),
      onSuccess: onClose,
      onError: (err) => {
        if (isOverridable(err)) {
          setConflict(err.message);
        } else if (err instanceof ApiClientError && err.status === 409) {
          setStale(true);
        } else {
          setError(describeError(err) || t("users.saveFailed"));
        }
      },
    });
  };

  return (
    <>
      <UserFields
        draft={draft}
        patch={(next) => {
          setDraft((d) => ({ ...d, ...next }));
        }}
        nameField={
          <Field label={t("users.name")}>
            <p className="font-mono text-sm">{nameOf(opened.userid)}</p>
          </Field>
        }
        realmField={
          <Field label={t("users.realm")}>
            <p className="font-mono text-sm">{realmOf(opened.userid)}</p>
          </Field>
        }
      />
      {stale && (
        <div className="flex items-center gap-3 text-sm">
          <p className="text-destructive">{t("users.stale")}</p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void reload();
            }}
          >
            {t("users.reload")}
          </Button>
        </div>
      )}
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
          disabled={unchanged || stale || update.isPending}
          onClick={() => {
            send(false);
          }}
        >
          {update.isPending ? t("common.working") : t("common:save")}
        </Button>
      </DialogFooter>
      {conflict !== null && (
        <SelfCredentialConfirm
          title={t("users.ownUserTitle")}
          message={conflict}
          warning={t("common.ownCredentialWarning")}
          confirmValue={opened.userid}
          actionLabel={t("users.ownUserAction")}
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
    </>
  );
}

/** The fields of PBS's UserEdit that create and edit share, laid out as it lays them out. */
function UserFields({
  draft,
  patch,
  nameField,
  realmField,
  passwordFields,
}: {
  draft: UserDraft;
  patch: (next: Partial<UserDraft>) => void;
  nameField: ReactNode;
  realmField: ReactNode;
  passwordFields?: ReactNode;
}) {
  const { t } = useTranslation("pbs-access");
  return (
    <div className="space-y-4">
      <FieldGrid>
        {nameField}
        {realmField}
        {passwordFields}
        <ExpireField
          id="pbs-user-expire"
          label={t("users.expire")}
          value={draft.expire}
          onChange={(expire) => {
            patch({ expire });
          }}
        />
        <CheckField
          id="pbs-user-enable"
          label={t("common.enabled")}
          checked={draft.enable}
          onCheckedChange={(enable) => {
            patch({ enable });
          }}
        />
        <Field label={t("users.firstName")} htmlFor="pbs-user-firstname">
          <Input
            id="pbs-user-firstname"
            value={draft.firstname}
            onChange={(e) => {
              patch({ firstname: e.target.value });
            }}
          />
        </Field>
        <Field label={t("users.lastName")} htmlFor="pbs-user-lastname">
          <Input
            id="pbs-user-lastname"
            value={draft.lastname}
            onChange={(e) => {
              patch({ lastname: e.target.value });
            }}
          />
        </Field>
        <Field label={t("users.email")} htmlFor="pbs-user-email">
          <Input
            id="pbs-user-email"
            type="email"
            value={draft.email}
            onChange={(e) => {
              patch({ email: e.target.value });
            }}
          />
        </Field>
        <Field
          label={t("common.comment")}
          htmlFor="pbs-user-comment"
          className="sm:col-span-2"
        >
          <Input
            id="pbs-user-comment"
            value={draft.comment}
            onChange={(e) => {
              patch({ comment: e.target.value });
            }}
          />
        </Field>
      </FieldGrid>
    </div>
  );
}
