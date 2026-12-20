import { useState } from "react";
import { Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";
import type { QueryStateLike } from "@/hooks/useSettledQueryError";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { DateTime } from "@/components/DateTime";
import { WarningCallout } from "@/components/WarningCallout";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";

import {
  type AccessPermissions,
  type AccessToken,
  type AccessTokenCreated,
  useAccessTokens,
  useDeleteAccessToken,
  useUpdateAccessToken,
} from "../api/access-queries";
import {
  lacksTokenOwnerPrivileges,
  mayReadPermissionsOf,
  realmOf,
  tokenOwnerPrivilegesChecked,
  tokenRegenerateSupported,
} from "../lib/tokens";
import { errorMessage, useInCluster, useSingleFlight } from "./accessSaves";
import { ErrorBanner } from "./ErrorBanner";
import { holdFocusInDialog } from "./holdFocusInDialog";
import { PermissionsButton } from "./PermissionsButton";
import { PermissionsDialog } from "./PermissionsDialog";
import { SelfCredentialConfirm } from "./SelfCredentialConfirm";
import { isOverridable, refusedBeyondOverride } from "./selfCredentialRefusal";
import { TokenEditDialog } from "./TokenEditDialog";
import { TokenSecretDialog } from "./TokenSecretDialog";

/**
 * How long a notice that a token's secret could not be shown stays up. Long,
 * because it is the one thing such a toast has to be read for: Proxmox shows a
 * secret once, so the operator has to regenerate the token, and after a
 * regenerate the old secret is already dead. The default of a few seconds is
 * easily missed by someone who has just navigated away from the page that would
 * have shown it. (sonner pauses a toast under the pointer, and the Toaster has
 * a close button.)
 *
 * Finite, all the same. It is about a moment: once the operator has
 * regenerated the token, or given up on it, a notice that is still there
 * misleads, and nothing takes it down but them. And it does not have to outlive
 * its session to be wrong. A sign-out and a change of user dismiss every toast
 * (stores/session-reset.ts, auth-store), and useSaveOutcome raises none for a
 * session that has ended, so this one cannot reach the next user's Toaster. But
 * that dismissal only reports a failure of sonner's and carries on, and a bound
 * keeps a notice that it did not reach from lasting for ever.
 */
const SECRET_NOTICE_MS = 30_000;

/**
 * What each token override says. Its title names the action it confirms and its
 * button is that action's verb; kept as pairs so a title and its button cannot
 * be crossed. Which request the button sends is chosen in onConfirm.
 */
const TOKEN_OVERRIDE = {
  revoke: {
    title: "tokens.revokeConflictTitle",
    actionLabel: "tokens.revokeToken",
  },
  regenerate: {
    title: "tokens.regenerateConflictTitle",
    actionLabel: "tokens.regenerateToken",
  },
} as const;

/** Renders a PVE expiry timestamp; 0 or absent means "never". */
export function ExpiryLabel({ expire }: { expire: number | undefined }) {
  const { t } = useTranslation("access");
  return (
    <DateTime
      value={expire === undefined ? null : expire * 1000}
      kind="date"
      fallback={t("tokens.never")}
    />
  );
}

/** A token's full id, "user@realm!name". */
function fullTokenId(token: Pick<AccessToken, "userid" | "tokenid">): string {
  return `${token.userid}!${token.tokenid}`;
}

/**
 * The API tokens belonging to one user, rendered inside its expanded row.
 *
 * Tokens are fetched lazily on expand rather than prefetched for every user:
 * each is a separate upstream call, and a cluster can have many users.
 */
export function UserTokens({
  clusterId,
  userid,
  manageable,
  privileges,
  ownTokenId,
}: {
  clusterId: string;
  userid: string;
  manageable: boolean;
  privileges: AccessPermissions | undefined;
  ownTokenId: string | undefined;
}) {
  const { t } = useTranslation("access");
  const tokensQuery = useAccessTokens(clusterId, userid);
  return (
    <div className="space-y-3">
      <div className="text-sm font-semibold">{t("tokens.title")}</div>
      <TokenList
        clusterId={clusterId}
        tokens={tokensQuery.data}
        read={tokensQuery}
        manageable={manageable}
        privileges={privileges}
        ownTokenId={ownTokenId}
        owner={userid}
      />
    </div>
  );
}

/**
 * A table of API tokens with their actions: Permissions, Edit, Regenerate and
 * Revoke, and Create, for `owner` or, without one, for any of `users`.
 *
 * Regenerate needs every node at pve-manager 9.1.10 or later (a node whose
 * version is not known does not hold it back); otherwise it is disabled, with
 * what to do instead.
 */
export function TokenList({
  clusterId,
  tokens,
  read,
  manageable,
  privileges,
  ownTokenId,
  owner,
  users = [],
}: {
  clusterId: string;
  tokens: AccessToken[] | undefined;
  /** The read the tokens come from: its loading, failed and paused states. */
  read: QueryStateLike;
  manageable: boolean;
  privileges: AccessPermissions | undefined;
  /** The full token id Nexara reaches the cluster with, when known. */
  ownTokenId: string | undefined;
  /**
   * The user whose tokens these are, whom Create adds one to; null for every
   * user's, which then shows a User column and lets Create pick from `users`.
   */
  owner: string | null;
  users?: readonly string[];
}) {
  const { t } = useTranslation("access");
  const updateToken = useUpdateAccessToken(clusterId);
  const deleteToken = useDeleteAccessToken(clusterId);
  const updateTokenOnce = useSingleFlight(updateToken.mutateAsync);
  const deleteTokenOnce = useSingleFlight(deleteToken.mutateAsync);
  const inCluster = useInCluster(clusterId);
  const nodes = useClusterNodes(clusterId).data ?? [];
  const canRegenerate = tokenRegenerateSupported(
    nodes.map((n) => n.pve_version),
  );
  // What the owner-privilege warnings read: nothing where a node is known to
  // run a Proxmox that does not ask for them (before access-control 9.2.1).
  const ownerPrivileges = tokenOwnerPrivilegesChecked(
    nodes.map((n) => n.pve_version),
  )
    ? privileges
    : undefined;

  // A row's buttons are named for the token; across users, by its full id.
  const label = (token: AccessToken) =>
    owner === null ? fullTokenId(token) : token.tokenid;

  const [error, setError] = useState("");
  const [minted, setMinted] = useState<AccessTokenCreated | null>(null);
  // The token Edit is open on; null with editing set is Create.
  const [editing, setEditing] = useState<{ token: AccessToken | null } | null>(
    null,
  );
  const [revokeTarget, setRevokeTarget] = useState<AccessToken | null>(null);
  const [regenTarget, setRegenTarget] = useState<AccessToken | null>(null);
  const [permissionsOf, setPermissionsOf] = useState<string | null>(null);
  const [selfConflict, setSelfConflict] = useState<{
    message: string;
    token: AccessToken;
    action: "revoke" | "regenerate";
  } | null>(null);

  // These hooks opt out of the global error toast, so each save settles
  // through its promise (see useSaveOutcome): a failure that comes after this
  // list has gone — collapsed, or the page left — is toasted instead of lost.
  // The confirmations are held while their request is out, so there is no
  // dialog to tell apart; the Create and Edit dialog settles its own.
  const settle = useSaveOutcome();

  // A secret is shown once, by the dialog this list raises when the answer
  // arrives, and Proxmox keeps no copy to show again. An answer that arrives
  // after the list has gone has nowhere to show it, so the operator is told what
  // became of the token instead — never the secret itself, which a toast would
  // leave on screen for anyone who looks. (And not at all once the session has
  // ended: useSaveOutcome stays silent then, so a secret never reaches the next
  // user's screen.)
  const secretNotShown = (full: string, regenerated: boolean) => {
    const token = inCluster(full);
    toast.error(
      regenerated
        ? t("tokens.regeneratedSecretNotShown", { token })
        : t("tokens.createdSecretNotShown", { token }),
      { duration: SECRET_NOTICE_MS },
    );
  };

  const handleRevoke = (target: AccessToken, force: boolean) => {
    setError("");
    const action = inCluster(
      t("tokens.revokingAction", { token: fullTokenId(target) }),
    );
    const sent = deleteTokenOnce({
      userid: target.userid,
      tokenid: target.tokenid,
      force,
    });
    if (sent === null) return;
    settle(sent, {
      action,
      lateFailure: (err) =>
        isOverridable(err) ? refusedBeyondOverride(action) : undefined,
      onSuccess: () => {
        setSelfConflict(null);
        setRevokeTarget(null);
      },
      onError: (err) => {
        setRevokeTarget(null);
        if (isOverridable(err)) {
          setSelfConflict({
            message: err.message,
            token: target,
            action: "revoke",
          });
          return;
        }
        setSelfConflict(null);
        setError(errorMessage(err, t("tokens.revokeFailed")));
      },
    });
  };

  const handleRegenerate = (target: AccessToken, force: boolean) => {
    setError("");
    const action = inCluster(
      t("tokens.regeneratingAction", { token: fullTokenId(target) }),
    );
    const sent = updateTokenOnce({
      userid: target.userid,
      tokenid: target.tokenid,
      regenerate: true,
      force,
    });
    if (sent === null) return;
    settle(sent, {
      action,
      lateFailure: (err) =>
        isOverridable(err) ? refusedBeyondOverride(action) : undefined,
      onSuccess: (updated) => {
        setSelfConflict(null);
        setRegenTarget(null);
        setMinted(updated);
      },
      onError: (err) => {
        setRegenTarget(null);
        if (isOverridable(err)) {
          setSelfConflict({
            message: err.message,
            token: target,
            action: "regenerate",
          });
          return;
        }
        setSelfConflict(null);
        setError(errorMessage(err, t("tokens.regenerateFailed")));
      },
      // The old secret stopped working when the new one was issued.
      onLateSuccess: () => {
        secretNotShown(fullTokenId(target), true);
      },
    });
  };

  return (
    <div className="space-y-3">
      {!tokens || tokens.length === 0 ? (
        <QueryStateNotice
          query={read}
          subject={t("tokens.listSubject")}
          empty={owner === null ? t("tokens.noneAll") : t("tokens.none")}
          skeletonClassName="h-12 w-full"
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              {owner === null && (
                <TableHead className="pl-0">{t("tokens.user")}</TableHead>
              )}
              <TableHead className={owner === null ? undefined : "pl-0"}>
                {t("tokens.token")}
              </TableHead>
              <TableHead>{t("tokens.privileges")}</TableHead>
              <TableHead>{t("tokens.expires")}</TableHead>
              <TableHead>{t("users.comment")}</TableHead>
              <TableHead className="w-0 pr-0">
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {tokens.map((token) => (
              <TableRow key={fullTokenId(token)}>
                {owner === null ? (
                  <>
                    <TableCell className="pl-0 font-mono text-[12.5px]">
                      {token.userid}
                    </TableCell>
                    <TableCell className="font-mono text-[12.5px]">
                      {token.tokenid}
                    </TableCell>
                  </>
                ) : (
                  <TableCell className="pl-0 font-mono text-[12.5px]">
                    {fullTokenId(token)}
                  </TableCell>
                )}
                <TableCell>
                  {/* A token that carries all of its user's privileges is the
                      one worth a second look; a separated one is the norm. */}
                  {token.privsep ? (
                    t("tokens.separated")
                  ) : (
                    <Badge variant="warning">
                      {t("tokens.fullUserPrivileges")}
                    </Badge>
                  )}
                </TableCell>
                <TableCell className="text-muted-foreground">
                  <ExpiryLabel expire={token.expire} />
                </TableCell>
                <TableCell className="text-muted-foreground">
                  {token.comment || "—"}
                </TableCell>
                <TableCell className="whitespace-nowrap py-1 pr-0 text-right">
                  <PermissionsButton
                    name={label(token)}
                    allowed={mayReadPermissionsOf(
                      privileges,
                      fullTokenId(token),
                      ownTokenId,
                    )}
                    onOpen={() => {
                      setPermissionsOf(fullTokenId(token));
                    }}
                  />
                  {manageable && (
                    <>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground"
                        aria-label={t("editLabel", { name: label(token) })}
                        onClick={() => {
                          setEditing({ token });
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                      {/* A disabled button takes no pointer, so the reason is
                        on the span around it. */}
                      <span
                        title={
                          canRegenerate
                            ? undefined
                            : t("tokens.regenerateUnsupported")
                        }
                      >
                        <Button
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground"
                          aria-label={t("tokens.regenerateLabel", {
                            name: label(token),
                          })}
                          disabled={!canRegenerate}
                          onClick={() => {
                            setRegenTarget(token);
                          }}
                        >
                          <RefreshCw className="h-4 w-4" />
                        </Button>
                      </span>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        aria-label={t("tokens.revokeLabel", {
                          name: label(token),
                        })}
                        onClick={() => {
                          setRevokeTarget(token);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      {manageable && (
        <Button
          size="sm"
          variant="outline"
          onClick={() => {
            setEditing({ token: null });
          }}
        >
          <Plus className="h-4 w-4" />
          {t("tokens.createToken")}
        </Button>
      )}

      {error && (
        <ErrorBanner
          message={error}
          onDismiss={() => {
            setError("");
          }}
        />
      )}

      {permissionsOf !== null && (
        <PermissionsDialog
          clusterId={clusterId}
          id={permissionsOf}
          onClose={() => {
            setPermissionsOf(null);
          }}
        />
      )}

      {/* Keyed on the token, so nothing typed for one carries over to another. */}
      {editing && (
        <TokenEditDialog
          key={editing.token ? fullTokenId(editing.token) : "create"}
          clusterId={clusterId}
          userid={editing.token?.userid ?? owner ?? ""}
          users={owner === null ? users : undefined}
          token={editing.token}
          privileges={ownerPrivileges}
          canRegenerate={canRegenerate}
          onClose={() => {
            setEditing(null);
          }}
          onSecret={setMinted}
          onLateSecret={secretNotShown}
        />
      )}

      {/* The revoke and regenerate confirmations are held open while their
          request is in flight, for the reason the user delete's is (see
          AccessUsersSection). */}
      <AlertDialog
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open && !deleteToken.isPending) setRevokeTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("tokens.revokeTitle", {
                token: revokeTarget ? fullTokenId(revokeTarget) : "",
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("tokens.revokeDescription")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleteToken.isPending}>
              {t("common:cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              disabled={deleteToken.isPending}
              onClick={(e: React.MouseEvent) => {
                e.preventDefault();
                if (revokeTarget) {
                  handleRevoke(revokeTarget, false);
                  holdFocusInDialog(e);
                }
              }}
            >
              {deleteToken.isPending
                ? t("tokens.revoking")
                : t("tokens.revokeToken")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={regenTarget !== null}
        onOpenChange={(open) => {
          if (!open && !updateToken.isPending) setRegenTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("tokens.regenerateTitle", {
                token: regenTarget ? fullTokenId(regenTarget) : "",
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("tokens.regenerateDescription")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {regenTarget &&
            lacksTokenOwnerPrivileges(
              ownerPrivileges,
              realmOf(regenTarget.userid),
            ) && (
              <WarningCallout>
                {t("tokens.ownerPrivilegesWarning", {
                  realm: realmOf(regenTarget.userid),
                })}
              </WarningCallout>
            )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={updateToken.isPending}>
              {t("common:cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={updateToken.isPending}
              onClick={(e: React.MouseEvent) => {
                e.preventDefault();
                if (regenTarget) {
                  handleRegenerate(regenTarget, false);
                  holdFocusInDialog(e);
                }
              }}
            >
              {updateToken.isPending
                ? t("tokens.regenerating")
                : t("tokens.regenerate")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {minted && (
        <TokenSecretDialog
          fullTokenId={minted["full-tokenid"]}
          secret={minted.value}
          onClose={() => {
            setMinted(null);
          }}
        />
      )}

      {selfConflict && (
        <SelfCredentialConfirm
          // Likewise for another action or token: nothing typed carries over.
          key={`${selfConflict.action}:${fullTokenId(selfConflict.token)}`}
          title={t(TOKEN_OVERRIDE[selfConflict.action].title)}
          message={selfConflict.message}
          // The full "user@realm!name": the dialog body names the token that
          // way, so asking for the bare suffix would both mismatch what is on
          // screen and reduce the confirmation to a few characters.
          confirmValue={fullTokenId(selfConflict.token)}
          actionLabel={t(TOKEN_OVERRIDE[selfConflict.action].actionLabel)}
          // Held while either token request is out, not only the one this
          // override sends: the cautious hold, since either action can raise it.
          pending={deleteToken.isPending || updateToken.isPending}
          onCancel={() => {
            setSelfConflict(null);
          }}
          onConfirm={() => {
            if (selfConflict.action === "revoke")
              handleRevoke(selfConflict.token, true);
            else handleRegenerate(selfConflict.token, true);
          }}
        />
      )}
    </div>
  );
}
