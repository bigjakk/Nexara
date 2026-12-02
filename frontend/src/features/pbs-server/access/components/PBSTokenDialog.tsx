import { useRef, useState } from "react";
import { toast } from "sonner";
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
  useCreatePBSToken,
  usePBSToken,
  useUpdatePBSToken,
  type PBSToken,
} from "../api/pbs-access-queries";
import { isEnabled } from "../lib/pbs-access";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/** What a token's secret dialog needs: the id, and the secret, held by the caller alone. */
export interface NewTokenSecret {
  tokenId: string;
  secret: string;
}

/** PBS's Add and Edit API Token (www/window/TokenEdit.js). */
export function PBSTokenDialog({
  pbsId,
  target,
  users,
  defaultUser,
  onClose,
  onSecret,
}: {
  pbsId: string;
  /** The token edited; null adds one. */
  target: { userid: string; name: string } | null;
  /** The users a new token may belong to. */
  users: readonly string[];
  /** The user a new token defaults to. */
  defaultUser: string;
  onClose: () => void;
  /** PBS's one-time answer of a create: the caller shows it and drops it. */
  onSecret: (secret: NewTokenSecret) => void;
}) {
  const { t } = useTranslation("pbs-access");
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
            {target === null
              ? t("tokens.addTitle")
              : t("tokens.editTitle", {
                  tokenid: `${target.userid}!${target.name}`,
                })}
          </DialogTitle>
          <DialogDescription className="sr-only">
            {t("tokens.title")}
          </DialogDescription>
        </DialogHeader>
        {target === null ? (
          <CreateToken
            pbsId={pbsId}
            users={users}
            defaultUser={defaultUser}
            onClose={onClose}
            onSecret={onSecret}
          />
        ) : (
          <EditToken
            pbsId={pbsId}
            userid={target.userid}
            name={target.name}
            onClose={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

interface TokenDraft {
  expire: string;
  enable: boolean;
  comment: string;
}

function CreateToken({
  pbsId,
  users,
  defaultUser,
  onClose,
  onSecret,
}: {
  pbsId: string;
  users: readonly string[];
  defaultUser: string;
  onClose: () => void;
  onSecret: (secret: NewTokenSecret) => void;
}) {
  const { t } = useTranslation("pbs-access");
  const create = useCreatePBSToken(pbsId);
  const settle = useSaveOutcome();
  const [userid, setUserid] = useState(defaultUser);
  const [name, setName] = useState("");
  const [draft, setDraft] = useState<TokenDraft>({
    expire: "",
    enable: true,
    comment: "",
  });
  const [error, setError] = useState("");
  const sending = useRef(false);
  const choices = [...new Set([userid, ...users])].filter((u) => u !== "");
  const valid = userid !== "" && name.trim() !== "";

  const onSave = () => {
    if (sending.current || !valid) return;
    sending.current = true;
    setError("");
    const tokenId = `${userid}!${name.trim()}`;
    const expire = dateInputToEpoch(draft.expire);
    const sent = create.mutateAsync({
      userid,
      name: name.trim(),
      ...(draft.enable ? {} : { enable: false }),
      ...(expire > 0 ? { expire } : {}),
      ...(draft.comment.trim() !== "" ? { comment: draft.comment.trim() } : {}),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("tokens.creating", { tokenid: tokenId }),
      onSuccess: (answer) => {
        // The secret goes to the caller's state and nowhere else.
        onSecret({ tokenId: answer.tokenid, secret: answer.secret });
        onClose();
      },
      // A secret that arrives after the dialog was dismissed has nowhere to be
      // shown: the operator is told the token exists and needs regenerating.
      onLateSuccess: () => {
        toast.warning(t("tokens.secretLost", { tokenid: tokenId }));
      },
      onError: (err) => {
        setError(describeError(err) || t("tokens.saveFailed"));
      },
    });
  };

  return (
    <>
      <FieldGrid>
        <Field label={t("tokens.user")} htmlFor="pbs-token-user">
          <select
            id="pbs-token-user"
            className={selectClass}
            value={userid}
            onChange={(e) => {
              setUserid(e.target.value);
            }}
          >
            {choices.map((u) => (
              <option key={u} value={u}>
                {u}
              </option>
            ))}
          </select>
        </Field>
        <Field label={t("tokens.name")} htmlFor="pbs-token-name">
          <Input
            id="pbs-token-name"
            value={name}
            autoComplete="off"
            onChange={(e) => {
              setName(e.target.value);
            }}
          />
        </Field>
        <TokenFields draft={draft} setDraft={setDraft} />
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
        <Button disabled={!valid || create.isPending} onClick={onSave}>
          {create.isPending ? t("common.working") : t("tokens.add")}
        </Button>
      </DialogFooter>
    </>
  );
}

function TokenFields({
  draft,
  setDraft,
}: {
  draft: TokenDraft;
  setDraft: (next: (d: TokenDraft) => TokenDraft) => void;
}) {
  const { t } = useTranslation("pbs-access");
  return (
    <>
      <ExpireField
        id="pbs-token-expire"
        label={t("users.expire")}
        value={draft.expire}
        onChange={(expire) => {
          setDraft((d) => ({ ...d, expire }));
        }}
      />
      <CheckField
        id="pbs-token-enable"
        label={t("common.enabled")}
        checked={draft.enable}
        onCheckedChange={(enable) => {
          setDraft((d) => ({ ...d, enable }));
        }}
      />
      <Field
        label={t("common.comment")}
        htmlFor="pbs-token-comment"
        className="sm:col-span-2"
      >
        <Input
          id="pbs-token-comment"
          value={draft.comment}
          onChange={(e) => {
            const comment = e.target.value;
            setDraft((d) => ({ ...d, comment }));
          }}
        />
      </Field>
    </>
  );
}

function EditToken({
  pbsId,
  userid,
  name,
  onClose,
}: {
  pbsId: string;
  userid: string;
  name: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const query = usePBSToken(pbsId, userid, name);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">{t("common.loadFailed")}</p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
        </DialogFooter>
      </>
    ) : (
      <Skeleton className="h-40" />
    );
  }
  return (
    <EditTokenForm
      key={generation}
      pbsId={pbsId}
      userid={userid}
      name={name}
      opened={opened}
      reload={reload}
      onClose={onClose}
    />
  );
}

function EditTokenForm({
  pbsId,
  userid,
  name,
  opened,
  reload,
  onClose,
}: {
  pbsId: string;
  userid: string;
  name: string;
  opened: PBSToken;
  reload: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const tokenId = `${userid}!${name}`;
  const update = useUpdatePBSToken(pbsId);
  const settle = useSaveOutcome();
  const [draft, setDraft] = useState<TokenDraft>({
    expire: epochToDateInput(opened.expire),
    enable: isEnabled(opened),
    comment: opened.comment ?? "",
  });
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const [conflict, setConflict] = useState<string | null>(null);
  const sending = useRef(false);

  const set: Record<string, string | boolean | number> = {};
  const clear: string[] = [];
  const comment = draft.comment.trim();
  if (comment !== (opened.comment ?? "")) {
    if (comment === "") clear.push("comment");
    else set["comment"] = comment;
  }
  if (draft.enable !== isEnabled(opened)) set["enable"] = draft.enable;
  // The day, as the field shows it (see userChange): not the epoch, which a
  // stored expiry that is not midnight never matches.
  if (draft.expire !== epochToDateInput(opened.expire)) {
    set["expire"] = dateInputToEpoch(draft.expire);
  }
  const unchanged = Object.keys(set).length === 0 && clear.length === 0;

  const send = (force: boolean) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync({
      userid,
      name,
      ...set,
      ...(clear.length > 0 ? { delete: clear } : {}),
      ...(opened.digest !== undefined ? { digest: opened.digest } : {}),
      ...(force ? { force: true } : {}),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("tokens.saving", { tokenid: tokenId }),
      onSuccess: onClose,
      onError: (err) => {
        if (isOverridable(err)) {
          setConflict(err.message);
        } else if (err instanceof ApiClientError && err.status === 409) {
          setStale(true);
        } else {
          setError(describeError(err) || t("tokens.saveFailed"));
        }
      },
    });
  };

  return (
    <>
      <FieldGrid>
        <Field label={t("tokens.user")}>
          <p className="font-mono text-sm">{userid}</p>
        </Field>
        <Field label={t("tokens.name")}>
          <p className="font-mono text-sm">{name}</p>
        </Field>
        <TokenFields draft={draft} setDraft={setDraft} />
      </FieldGrid>
      {stale && (
        <div className="flex items-center gap-3 text-sm">
          <p className="text-destructive">{t("tokens.stale")}</p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void reload();
            }}
          >
            {t("tokens.reload")}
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
          title={t("tokens.ownTitle")}
          message={conflict}
          warning={t("common.ownCredentialWarning")}
          confirmValue={tokenId}
          actionLabel={t("tokens.ownAction")}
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
