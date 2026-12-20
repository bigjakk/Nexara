import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { PinnedRealmRead, RealmDialog } from "@/components/realms/RealmShell";
import { realmChangeBody } from "@/components/realms/realm-forms";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  useAccessDomain,
  type AccessDomainDetail,
} from "../../api/access-queries";
import {
  useCreateAccessRealm,
  useUpdateAccessRealm,
} from "../../api/realm-queries";
import {
  openIdChange,
  openIdCreateBody,
  openIdDraft,
  type OpenIdDraft,
} from "../../lib/openid-forms";
import { isEmptyRealmChange, realmOffers } from "../../lib/realm-forms";
import { RealmBaseFields } from "./RealmFields";
import { RealmSaveBar } from "./RealmSave";
import { useRealmSave } from "./useRealmSave";

/** Offered, not enforced: Proxmox's Prompt takes any value as well. */
const PROMPTS = ["none", "login", "consent", "select_account"] as const;

/** Proxmox's Add and Edit OpenID Connect Server (dc/AuthEditOpenId.js). */
export function OpenIDRealmDialog({
  clusterId,
  realm,
  onClose,
}: {
  clusterId: string;
  /** The realm edited; null adds one. */
  realm: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  return (
    <RealmDialog
      wide
      title={
        realm === null
          ? t("realms.form.addOpenid")
          : t("realms.form.editTitle", { realm })
      }
      onClose={onClose}
    >
      {realm === null ? (
        <OpenIdForm clusterId={clusterId} opened={null} onClose={onClose} />
      ) : (
        <EditOpenId clusterId={clusterId} realm={realm} onClose={onClose} />
      )}
    </RealmDialog>
  );
}

function EditOpenId({
  clusterId,
  realm,
  onClose,
}: {
  clusterId: string;
  realm: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const query = useAccessDomain(clusterId, realm);
  return (
    <PinnedRealmRead
      query={query}
      onClose={onClose}
      subject={t("realms.details.subject")}
    >
      {(opened, reload) => (
        <OpenIdForm
          clusterId={clusterId}
          opened={opened}
          reload={reload}
          onClose={onClose}
        />
      )}
    </PinnedRealmRead>
  );
}

function OpenIdForm({
  clusterId,
  opened,
  reload,
  onClose,
}: {
  clusterId: string;
  opened: AccessDomainDetail | null;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const offers = {
    groups: realmOffers(release, "REALM_OIDC_GROUPS"),
    audiences: realmOffers(release, "REALM_OIDC_AUDIENCES"),
  };
  const create = useCreateAccessRealm(clusterId);
  const update = useUpdateAccessRealm(clusterId, opened?.realm ?? "");
  const [draft, setDraft] = useState(() => openIdDraft(opened));
  const patch = (next: Partial<OpenIdDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const save = useRealmSave(
    opened === null
      ? t("realms.form.adding", { realm: draft.realm.trim() })
      : t("realms.form.saving", { realm: opened.realm }),
    opened?.realm ?? null,
    onClose,
  );
  const change = opened === null ? null : openIdChange(opened, draft, offers);
  // The stored client key goes to the new issuer: it is entered again.
  const moved =
    opened !== null &&
    draft.issuerUrl.trim() !== (opened["issuer-url"] ?? "") &&
    opened.client_key_set === true;
  const complete =
    draft.issuerUrl.trim() !== "" &&
    draft.clientId.trim() !== "" &&
    (opened !== null || draft.realm.trim().length >= 2) &&
    (!moved || draft.clientKey !== "" || draft.clearKey);

  const onSave = () => {
    if (opened === null) {
      save.run(() => create.mutateAsync(openIdCreateBody(draft, offers)));
    } else if (change !== null) {
      save.run(() =>
        update.mutateAsync(realmChangeBody(change, opened.save_token ?? "")),
      );
    }
  };

  const text = (
    id: string,
    label: string,
    value: string,
    set: (v: string) => void,
    extra?: {
      placeholder?: string;
      type?: string;
      hint?: string | undefined;
    },
  ) => (
    <Field label={label} htmlFor={id} hint={extra?.hint}>
      <Input
        id={id}
        type={extra?.type ?? "text"}
        value={value}
        placeholder={extra?.placeholder}
        autoComplete={extra?.type === "password" ? "new-password" : "off"}
        onChange={(e) => {
          set(e.target.value);
        }}
      />
    </Field>
  );

  return (
    <>
      <FieldGrid>
        <div className="sm:col-span-2">
          {text(
            "realm-oidc-issuer",
            t("realms.details.issuerUrl"),
            draft.issuerUrl,
            (v) => {
              patch({ issuerUrl: v });
            },
          )}
        </div>
        <RealmBaseFields
          prefix="realm-oidc"
          realm={opened?.realm ?? draft.realm}
          creating={opened === null}
          onRealm={(realm) => {
            patch({ realm });
          }}
          isDefault={draft.default}
          onDefault={(v) => {
            patch({ default: v });
          }}
          comment={draft.comment}
          onComment={(v) => {
            patch({ comment: v });
          }}
        />
        {text(
          "realm-oidc-client",
          t("realms.details.clientId"),
          draft.clientId,
          (v) => {
            patch({ clientId: v });
          },
        )}
        {text(
          "realm-oidc-key",
          t("realms.details.clientKey"),
          draft.clientKey,
          (v) => {
            patch({ clientKey: v });
          },
          {
            type: "password",
            placeholder:
              opened?.client_key_set === true ? t("realms.form.unchanged") : "",
            hint:
              moved && !draft.clearKey
                ? t("realms.form.clientKeyMoved")
                : undefined,
          },
        )}
        {opened?.client_key_set === true && (
          <CheckField
            id="realm-oidc-clear-key"
            label={t("realms.form.clearClientKey")}
            checked={draft.clearKey && draft.clientKey === ""}
            disabled={draft.clientKey !== ""}
            onCheckedChange={(v) => {
              patch({ clearKey: v });
            }}
            className="sm:col-span-2"
          />
        )}
        {text(
          "realm-oidc-scopes",
          t("realms.details.scopes"),
          draft.scopes,
          (v) => {
            patch({ scopes: v });
          },
          { placeholder: t("realms.details.defaultScopes") },
        )}
        <CheckField
          id="realm-oidc-autocreate"
          label={t("realms.details.autocreate")}
          checked={draft.autocreate}
          onCheckedChange={(v) => {
            patch({ autocreate: v });
          }}
        />
        <Field
          label={t("realms.details.usernameClaim")}
          htmlFor="realm-oidc-claim"
        >
          <Input
            id="realm-oidc-claim"
            list="realm-oidc-claims"
            value={draft.usernameClaim}
            disabled={opened !== null}
            placeholder={t("realms.form.default")}
            autoComplete="off"
            onChange={(e) => {
              patch({ usernameClaim: e.target.value });
            }}
          />
          <datalist id="realm-oidc-claims">
            <option value="subject" />
            <option value="username" />
            <option value="email" />
          </datalist>
        </Field>
        {offers.groups && (
          <>
            <CheckField
              id="realm-oidc-gcreate"
              label={t("realms.details.groupsAutocreate")}
              checked={draft.groupsAutocreate}
              onCheckedChange={(v) => {
                patch({ groupsAutocreate: v });
              }}
            />
            {text(
              "realm-oidc-gclaim",
              t("realms.details.groupsClaim"),
              draft.groupsClaim,
              (v) => {
                patch({ groupsClaim: v });
              },
              { placeholder: t("realms.details.defaultNone") },
            )}
            <CheckField
              id="realm-oidc-goverwrite"
              label={t("realms.details.groupsOverwrite")}
              checked={draft.groupsOverwrite}
              onCheckedChange={(v) => {
                patch({ groupsOverwrite: v });
              }}
            />
          </>
        )}
        <Field label={t("realms.details.prompt")} htmlFor="realm-oidc-prompt">
          <Input
            id="realm-oidc-prompt"
            list="realm-oidc-prompts"
            value={draft.prompt}
            placeholder={t("realms.details.promptDefault")}
            autoComplete="off"
            onChange={(e) => {
              patch({ prompt: e.target.value });
            }}
          />
          <datalist id="realm-oidc-prompts">
            {PROMPTS.map((p) => (
              <option key={p} value={p} />
            ))}
          </datalist>
        </Field>
        {text(
          "realm-oidc-acr",
          t("realms.details.acrValues"),
          draft.acrValues,
          (v) => {
            patch({ acrValues: v });
          },
        )}
        {offers.groups && (
          <CheckField
            id="realm-oidc-userinfo"
            label={t("realms.details.queryUserinfo")}
            checked={draft.queryUserinfo}
            onCheckedChange={(v) => {
              patch({ queryUserinfo: v });
            }}
          />
        )}
        {offers.audiences &&
          text(
            "realm-oidc-audiences",
            t("realms.details.audiences"),
            draft.audiences,
            (v) => {
              patch({ audiences: v });
            },
          )}
      </FieldGrid>
      <RealmSaveBar
        save={save}
        reload={reload}
        onClose={onClose}
        pending={create.isPending || update.isPending}
        disabled={!complete || (change !== null && isEmptyRealmChange(change))}
        label={opened === null ? t("realms.form.add") : t("realms.form.save")}
        onSave={onSave}
      />
    </>
  );
}
