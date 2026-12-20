import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  useCreatePBSOpenIDRealm,
  usePBSOpenIDRealm,
  useUpdatePBSOpenIDRealm,
  type PBSOpenIDRealmRead,
} from "./api/pbs-realm-queries";
import {
  isEmptyChange,
  openIdRealmChange,
  openIdRealmCreateBody,
  openIdRealmDraft,
  realmChangeBody,
  type OpenIDRealmDraft,
} from "./lib/realm-forms";
import { selectClass } from "@/components/realms/RealmShell";
import { PinnedRealmRead, RealmDialog } from "./RealmEditShell";

/** Offered, not enforced: PBS's Prompt takes any id as well. */
const PROMPTS = ["none", "login", "consent", "select_account"];
const CLAIMS = ["subject", "username", "email"];

/** PBS's Add and Edit OpenID Connect Server (widget-toolkit AuthEditOpenId.js). */
export function PBSOpenIDRealmDialog({
  pbsId,
  realm,
  onClose,
}: {
  pbsId: string;
  /** The realm edited; null adds one. */
  realm: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  return (
    <RealmDialog
      title={
        realm === null
          ? t("realms.addOpenId")
          : t("realms.editTitle", { realm })
      }
      onClose={onClose}
    >
      {realm === null ? (
        <OpenIDForm pbsId={pbsId} opened={null} onClose={onClose} />
      ) : (
        <EditOpenID pbsId={pbsId} realm={realm} onClose={onClose} />
      )}
    </RealmDialog>
  );
}

function EditOpenID({
  pbsId,
  realm,
  onClose,
}: {
  pbsId: string;
  realm: string;
  onClose: () => void;
}) {
  const query = usePBSOpenIDRealm(pbsId, realm);
  return (
    <PinnedRealmRead query={query} onClose={onClose}>
      {(opened, reload) => (
        <OpenIDForm
          pbsId={pbsId}
          opened={opened}
          reload={reload}
          onClose={onClose}
        />
      )}
    </PinnedRealmRead>
  );
}

function OpenIDForm({
  pbsId,
  opened,
  reload,
  onClose,
}: {
  pbsId: string;
  opened: PBSOpenIDRealmRead | null;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const create = useCreatePBSOpenIDRealm(pbsId);
  const update = useUpdatePBSOpenIDRealm(pbsId, opened?.realm ?? "");
  const settle = useSaveOutcome();
  const version = usePBSVersion(pbsId);
  const offersAudiences = pbsOffers(version, PBS_FEATURES.OPENID_AUDIENCES);
  const offersDefault = pbsOffers(version, PBS_FEATURES.SIMPLE_REALM_CONFIG);
  const [draft, setDraft] = useState(() => openIdRealmDraft(opened));
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const sending = useRef(false);
  const patch = (next: Partial<OpenIDRealmDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };

  const change = opened === null ? null : openIdRealmChange(opened, draft);
  // PBS would send the stored client key to a new issuer: it is entered again.
  const keyRequired =
    opened !== null &&
    opened["client-key-set"] &&
    draft.issuerUrl.trim() !== opened["issuer-url"];
  const complete =
    (!keyRequired || draft.clientKey !== "" || draft.clearKey) &&
    draft.issuerUrl.trim() !== "" &&
    draft.clientId.trim() !== "" &&
    (opened !== null || draft.realm.trim().length >= 2);
  const unchanged =
    change === null || isEmptyChange(change, opened?.default, draft.default);
  const pending = create.isPending || update.isPending;

  const onSave = () => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const release = () => {
      sending.current = false;
    };
    const fail = (err: unknown) => {
      if (err instanceof ApiClientError && err.status === 409) setStale(true);
      else setError(describeError(err) || t("realms.saveFailed"));
    };
    if (opened === null) {
      const sent = create.mutateAsync(openIdRealmCreateBody(draft));
      sent.then(release, release);
      settle(sent, {
        action: t("realms.adding", { realm: draft.realm.trim() }),
        onSuccess: onClose,
        onError: fail,
      });
      return;
    }
    if (change === null) return;
    const sent = update.mutateAsync(realmChangeBody(change, opened.save_token));
    sent.then(release, release);
    settle(sent, {
      action: t("realms.saving", { realm: opened.realm }),
      onSuccess: onClose,
      onError: fail,
    });
  };

  return (
    <>
      <div className="space-y-4">
        <Field label={t("realms.issuerUrl")} htmlFor="pbs-openid-issuer">
          <Input
            id="pbs-openid-issuer"
            value={draft.issuerUrl}
            autoComplete="off"
            onChange={(e) => {
              patch({ issuerUrl: e.target.value });
            }}
          />
        </Field>
        <FieldGrid>
          <Field label={t("realms.realm")} htmlFor="pbs-openid-realm">
            {opened === null ? (
              <Input
                id="pbs-openid-realm"
                value={draft.realm}
                autoComplete="off"
                onChange={(e) => {
                  patch({ realm: e.target.value });
                }}
              />
            ) : (
              <p className="font-mono text-sm">{opened.realm}</p>
            )}
          </Field>
          <Field label={t("realms.clientId")} htmlFor="pbs-openid-client-id">
            <Input
              id="pbs-openid-client-id"
              value={draft.clientId}
              autoComplete="off"
              onChange={(e) => {
                patch({ clientId: e.target.value });
              }}
            />
          </Field>
          <Field
            label={t("realms.clientKey")}
            htmlFor="pbs-openid-client-key"
            hint={
              draft.clearKey && draft.clientKey === ""
                ? undefined
                : keyRequired
                  ? t("realms.clientKeyRequired")
                  : opened?.["client-key-set"] === true
                    ? t("realms.clientKeyKept")
                    : t("realms.clientKeyHint")
            }
          >
            <Input
              id="pbs-openid-client-key"
              type="password"
              autoComplete="new-password"
              value={draft.clientKey}
              onChange={(e) => {
                patch({ clientKey: e.target.value });
              }}
            />
          </Field>
          {opened?.["client-key-set"] === true && (
            <CheckField
              id="pbs-openid-clear-key"
              label={t("realms.clearClientKey")}
              checked={draft.clearKey && draft.clientKey === ""}
              disabled={draft.clientKey !== ""}
              onCheckedChange={(v) => {
                patch({ clearKey: v });
              }}
            />
          )}
          <Field label={t("realms.usernameClaim")} htmlFor="pbs-openid-claim">
            {opened === null ? (
              <select
                id="pbs-openid-claim"
                className={selectClass}
                value={draft.usernameClaim}
                onChange={(e) => {
                  patch({ usernameClaim: e.target.value });
                }}
              >
                <option value="">{t("realms.defaultOption")}</option>
                {CLAIMS.map((claim) => (
                  <option key={claim} value={claim}>
                    {claim}
                  </option>
                ))}
              </select>
            ) : (
              <p className="text-sm">
                {opened["username-claim"] ?? t("realms.defaultOption")}
              </p>
            )}
          </Field>
          <Field label={t("realms.scopes")} htmlFor="pbs-openid-scopes">
            <Input
              id="pbs-openid-scopes"
              value={draft.scopes}
              placeholder={t("realms.scopesDefault")}
              onChange={(e) => {
                patch({ scopes: e.target.value });
              }}
            />
          </Field>
          <Field label={t("realms.prompt")} htmlFor="pbs-openid-prompt">
            <Input
              id="pbs-openid-prompt"
              list="pbs-openid-prompts"
              placeholder={t("realms.promptDefault")}
              autoComplete="off"
              value={draft.prompt}
              onChange={(e) => {
                patch({ prompt: e.target.value });
              }}
            />
            <datalist id="pbs-openid-prompts">
              {PROMPTS.map((prompt) => (
                <option key={prompt} value={prompt} />
              ))}
            </datalist>
          </Field>
          <Field label={t("realms.acrValues")} htmlFor="pbs-openid-acr">
            <Input
              id="pbs-openid-acr"
              value={draft.acrValues}
              onChange={(e) => {
                patch({ acrValues: e.target.value });
              }}
            />
          </Field>
          {offersAudiences && (
            <Field label={t("realms.audiences")} htmlFor="pbs-openid-audiences">
              <Input
                id="pbs-openid-audiences"
                value={draft.audiences}
                onChange={(e) => {
                  patch({ audiences: e.target.value });
                }}
              />
            </Field>
          )}
        </FieldGrid>
        <Field label={t("common.comment")} htmlFor="pbs-openid-comment">
          <Input
            id="pbs-openid-comment"
            value={draft.comment}
            onChange={(e) => {
              patch({ comment: e.target.value });
            }}
          />
        </Field>
        <div className="space-y-3">
          <CheckField
            id="pbs-openid-autocreate"
            label={t("realms.autocreate")}
            hint={t("realms.autocreateHint")}
            checked={draft.autocreate}
            onCheckedChange={(checked) => {
              patch({ autocreate: checked });
            }}
          />
          {offersDefault && (
            <CheckField
              id="pbs-openid-default"
              label={t("realms.default")}
              hint={t("realms.defaultHint")}
              checked={draft.default}
              onCheckedChange={(checked) => {
                patch({ default: checked });
              }}
            />
          )}
        </div>
      </div>
      {stale && reload !== undefined && (
        <div className="flex items-center gap-3 text-sm">
          <p className="text-destructive">{t("realms.stale")}</p>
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
          disabled={!complete || (opened !== null && unchanged) || pending}
          onClick={onSave}
        >
          {pending
            ? t("common.working")
            : opened === null
              ? t("realms.add")
              : t("realms.save")}
        </Button>
      </DialogFooter>
    </>
  );
}
