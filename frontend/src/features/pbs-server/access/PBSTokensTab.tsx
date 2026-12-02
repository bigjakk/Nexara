import { useState } from "react";
import { Eye, KeyRound, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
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
import { TokenSecretDialog } from "@/features/access/components/TokenSecretDialog";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  useDeletePBSToken,
  usePBSUsers,
  useRotatePBSToken,
  useUpdatePBSToken,
} from "./api/pbs-access-queries";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { PBSShowPermissionsDialog } from "./components/PBSShowPermissionsDialog";
import {
  PBSTokenDialog,
  type NewTokenSecret,
} from "./components/PBSTokenDialog";
import {
  isEnabled,
  isExpired,
  isOwnAuthId,
  tokenNameOf,
  userOfAuthId,
} from "./lib/pbs-access";

interface TokenRow {
  userid: string;
  name: string;
  tokenid: string;
  enable: boolean;
  expire: number;
  comment: string;
}

/** PBS's API Token view (www/config/TokenView.js): every user's tokens, never a secret. */
export function PBSTokensTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const query = usePBSUsers(pbsId, { includeTokens: true });
  const update = useUpdatePBSToken(pbsId);
  const del = useDeletePBSToken(pbsId);
  const rotate = useRotatePBSToken(pbsId);
  const settle = useSaveOutcome(null);
  const version = usePBSVersion(pbsId);
  const ownTokenId =
    usePBSServers().data?.find((s) => s.id === pbsId)?.token_id ?? "";

  // The one place a token's secret lives: dropped when its dialog closes.
  const [secret, setSecret] = useState<NewTokenSecret | null>(null);
  const [dialog, setDialog] = useState<
    { userid: string; name: string } | null | undefined
  >(undefined);
  const [removing, setRemoving] = useState<TokenRow | null>(null);
  const [regenerating, setRegenerating] = useState<TokenRow | null>(null);
  const [rotating, setRotating] = useState(false);
  const [showing, setShowing] = useState<string | null>(null);
  const [override, setOverride] = useState<{
    row: TokenRow;
    message: string;
  } | null>(null);

  const writable = can.server("manage", "pbs") && can.server("manage", "access");
  const removable = can.server("delete", "pbs") && can.server("manage", "access");
  const canRegenerate = pbsOffers(version, PBS_FEATURES.TOKEN_REGENERATE);
  const now = Date.now() / 1000;
  const users = query.data ?? [];
  const rows: TokenRow[] = users.flatMap((u) =>
    (u.tokens ?? []).map((tok) => ({
      userid: u.userid,
      name: tokenNameOf(tok.tokenid),
      tokenid: tok.tokenid,
      enable: isEnabled(tok),
      expire: tok.expire ?? 0,
      comment: tok.comment ?? "",
    })),
  );

  const remove = (row: TokenRow, force: boolean) => {
    settle(del.mutateAsync({ userid: row.userid, name: row.name, force }), {
      action: t("tokens.removing", { tokenid: row.tokenid }),
      onSuccess: () => {
        setOverride(null);
      },
      onError: (err) => {
        if (isOverridable(err)) {
          setOverride({ row, message: err.message });
          return;
        }
        setOverride(null);
        toast.error(describeError(err) || t("tokens.saveFailed"));
      },
    });
  };

  const regenerate = (row: TokenRow) => {
    settle(
      update.mutateAsync({
        userid: row.userid,
        name: row.name,
        regenerate: true,
      }),
      {
        action: t("tokens.regenerating", { tokenid: row.tokenid }),
        onSuccess: (answer) => {
          if (answer.secret !== undefined) {
            setSecret({ tokenId: row.tokenid, secret: answer.secret });
          }
          // This tab observes the mutation, so it would keep the answer, the
          // secret in it, in the cache while the tab is open.
          update.reset();
        },
        onLateSuccess: () => {
          update.reset();
          toast.warning(t("tokens.secretLost", { tokenid: row.tokenid }));
        },
        onError: (err) => {
          toast.error(describeError(err) || t("tokens.saveFailed"));
        },
      },
    );
  };

  return (
    <div className="space-y-4">
      <Panel
        title={t("tokens.title")}
        flush
        actions={
          <Button
            size="sm"
            disabled={!writable}
            onClick={() => {
              setDialog(null);
            }}
          >
            <Plus className="mr-1.5 h-4 w-4" />
            {t("tokens.add")}
          </Button>
        }
      >
        {rows.length === 0 ? (
          <div className="space-y-3 px-4 pb-4">
            {query.isError && <PBSPrivilegeNotice error={query.error} />}
            <QueryStateNotice
              query={query}
              subject={t("tokens.title").toLowerCase()}
              empty={t("tokens.empty")}
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("tokens.user")}</TableHead>
                <TableHead>{t("tokens.name")}</TableHead>
                <TableHead>{t("common.enabled")}</TableHead>
                <TableHead>{t("users.expire")}</TableHead>
                <TableHead>{t("common.comment")}</TableHead>
                <TableHead className="w-0" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => {
                const own = isOwnAuthId(row.tokenid, ownTokenId);
                return (
                  <TableRow key={row.tokenid}>
                    <TableCell className="font-mono text-[12.5px]">
                      {row.userid}
                    </TableCell>
                    <TableCell className="font-mono text-[12.5px]">
                      {row.name}
                    </TableCell>
                    <TableCell>
                      {row.enable ? t("common:yes") : t("common:no")}
                    </TableCell>
                    <TableCell>
                      {row.expire > 0 ? (
                        <span className="inline-flex items-center gap-1.5">
                          <DateTime value={row.expire * 1000} />
                          {isExpired({ expire: row.expire }, now) && (
                            <Badge variant="destructive">
                              {t("common.expired")}
                            </Badge>
                          )}
                        </span>
                      ) : (
                        t("common.never")
                      )}
                    </TableCell>
                    <TableCell className="max-w-[16rem] truncate">
                      {row.comment}
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end gap-1">
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("tokens.edit")} ${row.tokenid}`}
                          disabled={!writable}
                          onClick={() => {
                            setDialog({ userid: row.userid, name: row.name });
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                        {own ? (
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`${t("tokens.rotate")} ${row.tokenid}`}
                            disabled={!writable || !canRegenerate}
                            onClick={() => {
                              setRotating(true);
                            }}
                          >
                            <RefreshCw className="h-4 w-4" />
                          </Button>
                        ) : (
                          canRegenerate && (
                            <Button
                              variant="ghost"
                              size="icon"
                              aria-label={`${t("tokens.regenerate")} ${row.tokenid}`}
                              disabled={!writable}
                              onClick={() => {
                                setRegenerating(row);
                              }}
                            >
                              <KeyRound className="h-4 w-4" />
                            </Button>
                          )
                        )}
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("common.showPermissions")} ${row.tokenid}`}
                          onClick={() => {
                            setShowing(row.tokenid);
                          }}
                        >
                          <Eye className="h-4 w-4" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`${t("tokens.remove")} ${row.tokenid}`}
                          disabled={!removable}
                          onClick={() => {
                            setRemoving(row);
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Panel>

      {dialog !== undefined && (
        <PBSTokenDialog
          pbsId={pbsId}
          target={dialog}
          users={users.map((u) => u.userid)}
          defaultUser={userOfAuthId(ownTokenId)}
          onClose={() => {
            setDialog(undefined);
          }}
          onSecret={setSecret}
        />
      )}
      {secret !== null && (
        <TokenSecretDialog
          fullTokenId={secret.tokenId}
          secret={secret.secret}
          onClose={() => {
            setSecret(null);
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
        title={(r) => t("tokens.removeTitle", { tokenid: r.tokenid })}
        description={() => t("tokens.removeBody")}
        confirmLabel={t("tokens.remove")}
        onConfirm={(r) => {
          remove(r, false);
        }}
      />
      <ConfirmDeleteDialog
        target={regenerating}
        onClose={() => {
          setRegenerating(null);
        }}
        title={(r) => t("tokens.regenerateTitle", { tokenid: r.tokenid })}
        description={(r) => t("tokens.regenerateBody", { tokenid: r.tokenid })}
        confirmLabel={t("tokens.regenerate")}
        onConfirm={regenerate}
      />
      <ConfirmDeleteDialog
        target={rotating ? ownTokenId : null}
        onClose={() => {
          setRotating(false);
        }}
        title={() => t("tokens.rotateTitle")}
        description={() => t("tokens.rotateBody")}
        confirmLabel={t("tokens.rotate")}
        onConfirm={() => {
          settle(rotate.mutateAsync(), {
            action: t("tokens.rotating"),
            onSuccess: () => {
              toast.success(t("tokens.rotated"));
            },
            onError: (err) => {
              toast.error(describeError(err) || t("tokens.saveFailed"));
            },
          });
        }}
      />
      {override !== null && (
        <SelfCredentialConfirm
          title={t("tokens.ownTitle")}
          message={override.message}
          warning={t("common.ownCredentialWarning")}
          confirmValue={override.row.tokenid}
          actionLabel={t("tokens.remove")}
          pending={del.isPending}
          onCancel={() => {
            setOverride(null);
          }}
          onConfirm={() => {
            remove(override.row, true);
          }}
        />
      )}
    </div>
  );
}
