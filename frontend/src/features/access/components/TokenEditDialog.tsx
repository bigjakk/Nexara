import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { WarningCallout } from "@/components/WarningCallout";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  dateInputToEpoch,
  epochToDateInput,
  formatExactDate,
} from "@/lib/format";

import {
  type AccessPermissions,
  type AccessToken,
  type AccessTokenCreated,
  useCreateAccessToken,
  useTokenPolicy,
  useUpdateAccessToken,
} from "../api/access-queries";
import {
  latestExpire,
  mayClearExpire,
  tokenPolicyRules,
} from "../lib/token-policy";
import {
  keepsClearedTokenComment,
  lacksTokenOwnerPrivileges,
  realmOf,
} from "../lib/tokens";
import { errorMessage, useInCluster, useSingleFlight } from "./accessSaves";
import { holdFocusInDialog } from "./holdFocusInDialog";
import { SelfCredentialConfirm } from "./SelfCredentialConfirm";
import { isOverridable, refusedBeyondOverride } from "./selfCredentialRefusal";
import { ExpireField } from "./UserForms";

/** Proxmox's token-subid: a letter, then one or more letters, digits, ".", "-" or "_". */
const TOKEN_ID = /^[A-Za-z][A-Za-z0-9._-]+$/;

/** What an Edit sends: the fields touched, and nothing else. */
interface TokenEdit {
  comment?: string;
  expire?: number;
  privsep?: boolean;
  regenerate?: boolean;
}

interface TokenEditDialogProps {
  clusterId: string;
  /** The user who owns the token, or whom Add starts at. */
  userid: string;
  /**
   * Add picks the owner from these, as Proxmox's dialog does from its User
   * field; none is picked to start with, so a token is never made for an
   * account nobody chose.
   */
  users?: readonly string[] | undefined;
  /** The token to edit; null adds one. */
  token: AccessToken | null;
  /** Nexara's own privilege map, for the warning below. */
  privileges: AccessPermissions | undefined;
  /** Every node can regenerate a secret (pve-manager 9.1.10). */
  canRegenerate: boolean;
  onClose: () => void;
  /** A save answered with a secret while this dialog was open. */
  onSecret: (result: AccessTokenCreated) => void;
  /** A save answered with a secret once nothing was left to show it: the full token id. */
  onLateSecret: (fullTokenId: string, regenerated: boolean) => void;
}

/**
 * Proxmox's token dialog (TokenEdit.js), for Add and Edit: Token ID,
 * Privilege Separation (ticked), Expire (empty is never) and Comment, under the
 * datacenter token policy, read again on each open (lib/token-policy.ts has the
 * rules). An Edit sends the fields touched and nothing else, a day left as it
 * was included: the field holds a day, and resending it would move the stored
 * expiry to the start of that day. A comment cleared is sent as "".
 *
 * Mounted only while open, and held open while its request is out, as the
 * confirmations are: an edit of Nexara's own token can be refused with an
 * override, which must land on the dialog it answers.
 */
export function TokenEditDialog({
  clusterId,
  userid: initialUser,
  users,
  token,
  privileges,
  canRegenerate,
  onClose,
  onSecret,
  onLateSecret,
}: TokenEditDialogProps) {
  const { t } = useTranslation("access");
  const createToken = useCreateAccessToken(clusterId);
  const updateToken = useUpdateAccessToken(clusterId);
  const createOnce = useSingleFlight(createToken.mutateAsync);
  const updateOnce = useSingleFlight(updateToken.mutateAsync);
  const inCluster = useInCluster(clusterId);
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const policyQuery = useTokenPolicy(clusterId);
  const settle = useSaveOutcome();

  const isAdd = token === null;
  // null is "untouched": the stored value, or what the policy starts an Add at.
  const [userid, setUserid] = useState(initialUser);
  const [tokenid, setTokenid] = useState("");
  const [privsep, setPrivsep] = useState<boolean | null>(null);
  const [expire, setExpire] = useState<string | null>(null);
  const [lifetime, setLifetime] = useState<string | null>(null);
  const [comment, setComment] = useState<string | null>(null);
  const [regenerate, setRegenerate] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState<{
    message: string;
    edit: TokenEdit;
  } | null>(null);

  // The server's clock, from the answer the policy came with.
  const read = policyQuery.data;
  const readAt = policyQuery.dataUpdatedAt;
  const serverNow = () =>
    read
      ? read.now + Math.floor((Date.now() - readAt) / 1000)
      : Math.floor(Date.now() / 1000);
  const storedExpire = token?.expire ?? 0;
  const stored = useMemo(
    () =>
      token === null
        ? null
        : { expire: token.expire ?? 0, privsep: token.privsep ?? true },
    [token],
  );
  // Computed once per read, so a prefilled default cannot drift past its bound.
  const rules = useMemo(
    () =>
      tokenPolicyRules(
        read?.token_policy ?? null,
        read
          ? read.now + Math.floor((Date.now() - readAt) / 1000)
          : Math.floor(Date.now() / 1000),
        stored,
      ),
    [read, readAt, stored],
  );
  const waiting =
    policyQuery.isPending && policyQuery.fetchStatus === "fetching";

  const name = isAdd ? tokenid.trim() : token.tokenid;
  const full = `${userid}!${name}`;
  const regenerating = regenerate && rules.regenerateExtends && canRegenerate;
  const currentPrivsep = rules.privsepLocked
    ? true
    : (privsep ?? stored?.privsep ?? true);
  const prefill = isAdd ? rules.defaultDay : "";
  const storedDay = epochToDateInput(storedExpire);
  const currentExpire = expire ?? (isAdd ? prefill : storedDay);
  const currentLifetime =
    lifetime ??
    (isAdd && rules.defaultLifetime !== undefined
      ? String(rules.defaultLifetime)
      : "");
  const currentComment = comment ?? token?.comment ?? "";
  const pending = createToken.isPending || updateToken.isPending;

  // The latest day the date field may hold, and the longest lifetime.
  const bound = isAdd
    ? rules.maxExpire
    : latestExpire(rules, storedExpire, regenerating);
  const boundDay = bound === undefined ? undefined : epochToDateInput(bound);
  const lifetimeMax =
    rules.maxLifetime === undefined
      ? undefined
      : !isAdd && rules.noExtension && !regenerating
        ? Math.min(rules.maxLifetime, storedExpire - serverNow())
        : rules.maxLifetime;
  const lifetimeShown =
    rules.useLifetimeField && (lifetimeMax === undefined || lifetimeMax >= 1);
  const lifetimeSeconds = Number(currentLifetime);

  /** The expiry this save sets, by the server's clock: 0 for none, undefined to keep it. */
  const expiryToSend = (): number | undefined => {
    if (rules.useLifetimeField) {
      if (!lifetimeShown || currentLifetime.trim() === "")
        return isAdd ? 0 : undefined;
      const at = serverNow() + lifetimeSeconds;
      // The time left shrinks while the dialog is open; never past the stored one.
      return !isAdd && rules.noExtension && !regenerating
        ? Math.min(at, storedExpire)
        : at;
    }
    if (isAdd) return dateInputToEpoch(currentExpire);
    return expire !== null && expire !== storedDay
      ? dateInputToEpoch(expire)
      : undefined;
  };

  const problem = ((): string => {
    if (rules.useLifetimeField) {
      if (currentLifetime.trim() === "") {
        return isAdd && rules.expiryRequired && !rules.apiFillsExpiry
          ? t("tokens.policyExpiryRequired")
          : "";
      }
      if (!Number.isInteger(lifetimeSeconds) || lifetimeSeconds < 1) {
        return t("tokens.lifetimeInvalid");
      }
      return lifetimeMax !== undefined && lifetimeSeconds > lifetimeMax
        ? t("tokens.policyLifetimeMax", { max: lifetimeMax })
        : "";
    }
    if (currentExpire === "") {
      if (isAdd) {
        return rules.expiryRequired && !rules.apiFillsExpiry
          ? t("tokens.policyExpiryRequired")
          : "";
      }
      return expire !== null &&
        !mayClearExpire(rules, storedExpire, regenerating)
        ? t("tokens.policyExpiryKept")
        : "";
    }
    const touched = isAdd || (expire !== null && expire !== storedDay);
    return touched && boundDay !== undefined && currentExpire > boundDay
      ? t("tokens.policyExpiryLatest", {
          date: formatExactDate((bound ?? 0) * 1000),
        })
      : "";
  })();

  const editChanges = (): TokenEdit => {
    const expireAt = expiryToSend();
    return {
      ...(privsep !== null && !rules.privsepLocked ? { privsep } : {}),
      ...(expireAt !== undefined ? { expire: expireAt } : {}),
      ...(comment !== null ? { comment } : {}),
      ...(regenerating ? { regenerate: true } : {}),
    };
  };
  const ready =
    problem === "" &&
    (isAdd
      ? userid !== "" && TOKEN_ID.test(name)
      : Object.keys(editChanges()).length > 0);

  const create = () => {
    setError("");
    const expireAt = expiryToSend() ?? 0;
    const sent = createOnce({
      userid,
      tokenid: name,
      privsep: currentPrivsep,
      ...(expireAt > 0 ? { expire: expireAt } : {}),
      ...(currentComment ? { comment: currentComment } : {}),
    });
    if (sent === null) return;
    settle(sent, {
      action: inCluster(t("tokens.creatingAction", { token: full })),
      onSuccess: (created) => {
        onSecret(created);
        onClose();
      },
      onError: (err) => {
        setError(errorMessage(err, t("tokens.createFailed")));
      },
      onLateSuccess: () => {
        onLateSecret(full, false);
      },
    });
  };

  const save = (edit: TokenEdit, force: boolean) => {
    setError("");
    const action = inCluster(t("tokens.savingAction", { token: full }));
    const sent = updateOnce({ userid, tokenid: name, ...edit, force });
    if (sent === null) return;
    settle(sent, {
      action,
      lateFailure: (err) =>
        !force && isOverridable(err)
          ? refusedBeyondOverride(action)
          : undefined,
      onSuccess: (updated) => {
        setConflict(null);
        if (updated.value) onSecret(updated);
        onClose();
      },
      onError: (err) => {
        if (!force && isOverridable(err)) {
          setConflict({ message: err.message, edit });
          return;
        }
        setConflict(null);
        setError(errorMessage(err, t("tokens.saveFailed")));
      },
      onLateSuccess: (updated) => {
        if (updated.value) onLateSecret(full, true);
      },
    });
  };

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (!ready || pending) return;
    if (isAdd) create();
    else save(editChanges(), false);
  };

  // A save that leaves the token unseparated, or regenerates it, as Proxmox
  // checks it from pve-access-control 9.2.1.
  const privilegeWarning =
    (!currentPrivsep || regenerating) &&
    lacksTokenOwnerPrivileges(privileges, realmOf(userid));
  const commentWarning =
    !isAdd &&
    comment === "" &&
    (token.comment ?? "") !== "" &&
    keepsClearedTokenComment(release);
  const expireHint =
    isAdd && rules.apiFillsExpiry ? t("tokens.policyFillsExpiry") : undefined;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>
            {!isAdd
              ? t("editTitle", { name: full })
              : userid === ""
                ? t("tokens.createTitleAny")
                : t("tokens.createTitle", { user: userid })}
          </DialogTitle>
        </DialogHeader>
        {waiting ? (
          <Skeleton className="h-48 w-full" />
        ) : (
          <form onSubmit={handleSubmit} className="space-y-4">
            {isAdd && users !== undefined && (
              <div className="space-y-2">
                <Label htmlFor="token-user">{t("tokens.user")}</Label>
                <select
                  id="token-user"
                  className="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring"
                  value={userid}
                  onChange={(e) => {
                    setUserid(e.target.value);
                  }}
                >
                  <option value="" disabled>
                    {t("tokens.pickUser")}
                  </option>
                  {users.map((u) => (
                    <option key={u} value={u}>
                      {u}
                    </option>
                  ))}
                </select>
              </div>
            )}
            {isAdd && (
              <div className="space-y-2">
                <Label htmlFor="token-id">{t("tokens.tokenId")}</Label>
                <Input
                  id="token-id"
                  value={tokenid}
                  onChange={(e) => {
                    setTokenid(e.target.value);
                  }}
                  placeholder="automation"
                  required
                />
                {name !== "" && !TOKEN_ID.test(name) && (
                  <p className="text-xs text-destructive">
                    {t("tokens.tokenIdInvalid")}
                  </p>
                )}
              </div>
            )}
            <div className="space-y-1">
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={currentPrivsep}
                  disabled={rules.privsepLocked}
                  onChange={(e) => {
                    setPrivsep(e.target.checked);
                  }}
                />
                {t("tokens.privilegeSeparation")}
              </label>
              {rules.privsepLocked && (
                <p className="text-xs text-muted-foreground">
                  {t("tokens.policyPrivsep")}
                </p>
              )}
            </div>
            {(!rules.useLifetimeField || !isAdd) && (
              <ExpireField
                id="token-expire"
                label={t("users.expire")}
                value={currentExpire}
                onChange={setExpire}
                max={boundDay}
                required={
                  isAdd
                    ? rules.expiryRequired && !rules.apiFillsExpiry
                    : storedExpire > 0 &&
                      !mayClearExpire(rules, storedExpire, regenerating)
                }
                disabled={rules.useLifetimeField}
                hint={expireHint}
              />
            )}
            {lifetimeShown && (
              <div className="space-y-2">
                <Label htmlFor="token-lifetime">{t("tokens.lifetime")}</Label>
                <Input
                  id="token-lifetime"
                  type="number"
                  min={1}
                  max={lifetimeMax}
                  step={1}
                  value={currentLifetime}
                  placeholder={isAdd ? undefined : t("tokens.lifetimeKeep")}
                  onChange={(e) => {
                    setLifetime(e.target.value);
                  }}
                />
              </div>
            )}
            {!isAdd && rules.regenerateExtends && canRegenerate && (
              <div className="space-y-1">
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={regenerate}
                    onChange={(e) => {
                      setRegenerate(e.target.checked);
                    }}
                  />
                  {t("tokens.regenerateSecret")}
                </label>
                <p className="text-xs text-muted-foreground">
                  {regenerate
                    ? t("tokens.regenerateSecretAfter")
                    : t("tokens.regenerateSecretHint")}
                </p>
              </div>
            )}
            <div className="space-y-2">
              <Label htmlFor="token-comment">{t("users.comment")}</Label>
              <Input
                id="token-comment"
                value={currentComment}
                onChange={(e) => {
                  setComment(e.target.value);
                }}
              />
            </div>
            {problem && <p className="text-sm text-destructive">{problem}</p>}
            {privilegeWarning && (
              <WarningCallout>
                {t("tokens.ownerPrivilegesWarning", { realm: realmOf(userid) })}
              </WarningCallout>
            )}
            {commentWarning && (
              <WarningCallout>{t("tokens.commentKeptWarning")}</WarningCallout>
            )}
            {error && <p className="text-sm text-destructive">{error}</p>}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={pending}
                onClick={onClose}
              >
                {t("common:cancel")}
              </Button>
              <Button
                type="submit"
                disabled={!ready || pending}
                onClick={(e) => {
                  holdFocusInDialog(e);
                }}
              >
                {isAdd
                  ? pending
                    ? t("common:creating")
                    : t("common:create")
                  : pending
                    ? t("common:saving")
                    : t("common:save")}
              </Button>
            </DialogFooter>
          </form>
        )}
        {/* Stacked over this dialog, which stays open beneath it. */}
        {conflict && (
          <SelfCredentialConfirm
            title={t("tokens.saveConflictTitle")}
            message={conflict.message}
            confirmValue={full}
            actionLabel={t("users.saveAnyway")}
            pending={updateToken.isPending}
            onCancel={() => {
              setConflict(null);
            }}
            onConfirm={() => {
              save(conflict.edit, true);
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
