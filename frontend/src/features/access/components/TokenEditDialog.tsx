import { useState } from "react";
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
import { WarningCallout } from "@/components/WarningCallout";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { dateInputToEpoch, epochToDateInput } from "@/lib/format";

import {
  type AccessPermissions,
  type AccessToken,
  type AccessTokenCreated,
  useCreateAccessToken,
  useUpdateAccessToken,
} from "../api/access-queries";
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
}

interface TokenEditDialogProps {
  clusterId: string;
  /** The user who owns the token. */
  userid: string;
  /** The token to edit; null adds one. */
  token: AccessToken | null;
  /** Nexara's own privilege map, for the warning below. */
  privileges: AccessPermissions | undefined;
  onClose: () => void;
  /** A save answered with a secret while this dialog was open. */
  onSecret: (result: AccessTokenCreated) => void;
  /** A save answered with a secret once nothing was left to show it. */
  onLateSecret: (tokenid: string, regenerated: boolean) => void;
}

/**
 * Proxmox's token dialog (TokenEdit.js), for Add and Edit: Token ID,
 * Privilege Separation (ticked), Expire (empty is never) and Comment. An Edit
 * sends the fields touched and nothing else, a day left as it was included: the
 * field holds a day, and resending it would move the stored expiry to the start
 * of that day. A comment cleared is sent as "".
 *
 * Mounted only while open, and held open while its request is out, as the
 * confirmations are: an edit of Nexara's own token can be refused with an
 * override, which must land on the dialog it answers.
 */
export function TokenEditDialog({
  clusterId,
  userid,
  token,
  privileges,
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
  const settle = useSaveOutcome();

  const isAdd = token === null;
  // On Add every field is the form's own; on Edit null is "untouched".
  const [tokenid, setTokenid] = useState("");
  const [privsep, setPrivsep] = useState<boolean | null>(isAdd ? true : null);
  const [expire, setExpire] = useState<string | null>(isAdd ? "" : null);
  const [comment, setComment] = useState<string | null>(isAdd ? "" : null);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState<{
    message: string;
    edit: TokenEdit;
  } | null>(null);

  const name = isAdd ? tokenid.trim() : token.tokenid;
  const full = `${userid}!${name}`;
  const storedExpire = epochToDateInput(token?.expire);
  const currentPrivsep = privsep ?? token?.privsep ?? true;
  const currentExpire = expire ?? storedExpire;
  const currentComment = comment ?? token?.comment ?? "";
  const pending = createToken.isPending || updateToken.isPending;

  const changes: TokenEdit = {
    ...(privsep !== null ? { privsep } : {}),
    ...(expire !== null && expire !== storedExpire
      ? { expire: dateInputToEpoch(expire) }
      : {}),
    ...(comment !== null ? { comment } : {}),
  };
  const ready = isAdd ? TOKEN_ID.test(name) : Object.keys(changes).length > 0;

  const create = () => {
    setError("");
    const expireAt = dateInputToEpoch(currentExpire);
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
        onLateSecret(name, false);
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
        if (updated.value) onLateSecret(name, true);
      },
    });
  };

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (!ready || pending) return;
    if (isAdd) create();
    else save(changes, false);
  };

  // Saving a token that ends up unseparated, as Proxmox checks it from 9.2.1.
  const privilegeWarning =
    !currentPrivsep && lacksTokenOwnerPrivileges(privileges, realmOf(userid));
  const commentWarning =
    !isAdd &&
    comment === "" &&
    (token.comment ?? "") !== "" &&
    keepsClearedTokenComment(release);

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
            {isAdd
              ? t("tokens.createTitle", { user: userid })
              : t("editTitle", { name: full })}
          </DialogTitle>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="space-y-4">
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
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={currentPrivsep}
              onChange={(e) => {
                setPrivsep(e.target.checked);
              }}
            />
            {t("tokens.privilegeSeparation")}
          </label>
          <ExpireField
            id="token-expire"
            label={t("users.expire")}
            value={currentExpire}
            onChange={setExpire}
          />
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
