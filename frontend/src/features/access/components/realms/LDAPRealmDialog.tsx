import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import {
  CheckField,
  Field,
  FieldGrid,
  FormSection,
} from "@/components/page/Field";
import {
  PinnedRealmRead,
  RealmDialog,
  selectClass,
} from "@/components/realms/RealmShell";
import {
  REMOVE_VANISHED,
  realmChangeBody,
} from "@/components/realms/realm-forms";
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
  directoryChange,
  directoryCreateBody,
  directoryDraft,
  directoryNeedsPassword,
  isTls,
  portIsValid,
  type DirectoryDraft,
  type DirectoryKind,
} from "../../lib/directory-forms";
import {
  isEmptyRealmChange,
  realmOffers,
  tfaIsValid,
} from "../../lib/realm-forms";
import { RealmBaseFields, RealmTFAFields } from "./RealmFields";
import { RealmSaveBar } from "./RealmSave";
import { useRealmSave } from "./useRealmSave";

const MODES = [
  ["", "default"],
  ["ldap", "LDAP"],
  ["ldap+starttls", "STARTTLS"],
  ["ldaps", "LDAPS"],
] as const;

const SCOPES = ["users", "groups", "both"] as const;

const VANISHED_LABEL = {
  acl: "realms.details.vanishedAcl",
  entry: "realms.details.vanishedEntry",
  properties: "realms.details.vanishedProperties",
} as const;

/** Proxmox's Add and Edit LDAP Server and Active Directory Server (dc/AuthEditLDAP.js, AuthEditAD.js). */
export function LDAPRealmDialog({
  clusterId,
  kind,
  realm,
  onClose,
}: {
  clusterId: string;
  kind: DirectoryKind;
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
          ? t(kind === "ldap" ? "realms.form.addLdap" : "realms.form.addAd")
          : t("realms.form.editTitle", { realm })
      }
      onClose={onClose}
    >
      {realm === null ? (
        <DirectoryForm
          clusterId={clusterId}
          kind={kind}
          opened={null}
          onClose={onClose}
        />
      ) : (
        <EditDirectory
          clusterId={clusterId}
          kind={kind}
          realm={realm}
          onClose={onClose}
        />
      )}
    </RealmDialog>
  );
}

function EditDirectory({
  clusterId,
  kind,
  realm,
  onClose,
}: {
  clusterId: string;
  kind: DirectoryKind;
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
        <DirectoryForm
          clusterId={clusterId}
          kind={kind}
          opened={opened}
          reload={reload}
          onClose={onClose}
        />
      )}
    </PinnedRealmRead>
  );
}

function DirectoryForm({
  clusterId,
  kind,
  opened,
  reload,
  onClose,
}: {
  clusterId: string;
  kind: DirectoryKind;
  opened: AccessDomainDetail | null;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const offersCheck = realmOffers(release, "REALM_CHECK_CONNECTION");
  const create = useCreateAccessRealm(clusterId);
  const update = useUpdateAccessRealm(clusterId, opened?.realm ?? "");
  const [draft, setDraft] = useState(() => directoryDraft(opened));
  const patch = (next: Partial<DirectoryDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const save = useRealmSave(
    opened === null
      ? t("realms.form.adding", { realm: draft.realm.trim() })
      : t("realms.form.saving", { realm: opened.realm }),
    opened?.realm ?? null,
    onClose,
  );
  const isLdap = kind === "ldap";
  const tls = isTls(draft.mode);

  const change =
    opened === null ? null : directoryChange(kind, opened, draft, offersCheck);
  // The stored bind password goes to the new place: it is entered again.
  const moves = opened !== null && directoryNeedsPassword(opened, draft);
  const anonymous = draft.bindDn.trim() === "";
  const passwordRequired = moves && !anonymous;
  // A new realm may leave the bind password out, as Proxmox's Add does.
  const complete =
    (!passwordRequired || draft.password !== "") &&
    draft.server1.trim() !== "" &&
    portIsValid(draft.port) &&
    (opened !== null || draft.realm.trim().length >= 2) &&
    (isLdap
      ? draft.baseDn.trim() !== "" && draft.userAttr.trim() !== ""
      : draft.domain.trim() !== "") &&
    tfaIsValid(draft.tfa, opened);

  const onSave = (acknowledged: boolean) => {
    const ack = acknowledged ? { acknowledge_insecure_tls: true } : {};
    if (opened === null) {
      save.run(() =>
        create.mutateAsync({
          ...directoryCreateBody(kind, draft, offersCheck),
          ...ack,
        }),
      );
    } else if (change !== null) {
      save.run(() =>
        update.mutateAsync({
          ...realmChangeBody(change, opened.save_token ?? ""),
          ...ack,
        }),
      );
    }
  };

  const text = (
    id: string,
    label: string,
    value: string,
    set: (v: string) => void,
    extra?: { placeholder?: string; hint?: string },
  ) => (
    <Field label={label} htmlFor={id} hint={extra?.hint}>
      <Input
        id={id}
        value={value}
        placeholder={extra?.placeholder}
        autoComplete="off"
        onChange={(e) => {
          set(e.target.value);
        }}
      />
    </Field>
  );

  return (
    <>
      <div className="space-y-5">
        <FormSection title={t("realms.details.general")}>
          <FieldGrid>
            <RealmBaseFields
              prefix="realm-dir"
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
            {isLdap
              ? text(
                  "realm-dir-base",
                  t("realms.details.baseDn"),
                  draft.baseDn,
                  (v) => {
                    patch({ baseDn: v });
                  },
                  { placeholder: "CN=Users,DC=Company,DC=net" },
                )
              : text(
                  "realm-dir-domain",
                  t("realms.details.domain"),
                  draft.domain,
                  (v) => {
                    patch({ domain: v });
                  },
                  { placeholder: "company.net" },
                )}
            {isLdap ? (
              text(
                "realm-dir-attr",
                t("realms.details.userAttr"),
                draft.userAttr,
                (v) => {
                  patch({ userAttr: v });
                },
                { placeholder: "uid / sAMAccountName" },
              )
            ) : (
              <CheckField
                id="realm-dir-case"
                label={t("realms.details.caseSensitive")}
                checked={draft.caseSensitive}
                onCheckedChange={(v) => {
                  patch({ caseSensitive: v });
                }}
              />
            )}
            {text(
              "realm-dir-server1",
              t("realms.details.server"),
              draft.server1,
              (v) => {
                patch({ server1: v });
              },
            )}
            {text(
              "realm-dir-server2",
              t("realms.details.fallbackServer"),
              draft.server2,
              (v) => {
                patch({ server2: v });
              },
            )}
            <Field
              label={t("realms.details.port")}
              htmlFor="realm-dir-port"
              error={
                portIsValid(draft.port)
                  ? undefined
                  : t("realms.form.portInvalid")
              }
            >
              <Input
                id="realm-dir-port"
                inputMode="numeric"
                value={draft.port}
                placeholder={t("realms.form.default")}
                onChange={(e) => {
                  patch({ port: e.target.value });
                }}
              />
            </Field>
            <Field label={t("realms.details.mode")} htmlFor="realm-dir-mode">
              <select
                id="realm-dir-mode"
                className={selectClass}
                value={draft.mode}
                onChange={(e) => {
                  const mode =
                    MODES.find(([v]) => v === e.target.value)?.[0] ?? "";
                  patch({ mode, verify: isTls(mode) ? draft.verify : false });
                }}
              >
                {MODES.map(([value, label]) => (
                  <option key={value} value={value}>
                    {value === "" ? t("realms.details.defaultMode") : label}
                  </option>
                ))}
              </select>
            </Field>
            <CheckField
              id="realm-dir-verify"
              label={t("realms.details.verify")}
              hint={t("realms.form.verifyHint")}
              checked={draft.verify && tls}
              disabled={!tls}
              onCheckedChange={(v) => {
                patch({ verify: v });
              }}
            />
            <RealmTFAFields
              prefix="realm-dir"
              draft={draft.tfa}
              opened={opened}
              onChange={(tfa) => {
                patch({ tfa });
              }}
            />
            {offersCheck && (
              <CheckField
                id="realm-dir-check"
                label={t("realms.form.checkConnection")}
                hint={t("realms.form.checkConnectionHint")}
                checked={draft.checkConnection}
                onCheckedChange={(v) => {
                  patch({ checkConnection: v });
                }}
              />
            )}
          </FieldGrid>
        </FormSection>
        <FormSection title={t("realms.details.syncOptions")}>
          <FieldGrid>
            {text(
              "realm-dir-binddn",
              t("realms.details.bindUser"),
              draft.bindDn,
              (v) => {
                patch({ bindDn: v });
              },
              { placeholder: t("realms.form.none") },
            )}
            <Field
              label={t("realms.details.bindPassword")}
              htmlFor="realm-dir-password"
              hint={
                passwordRequired ? t("realms.form.passwordRequired") : undefined
              }
            >
              <Input
                id="realm-dir-password"
                type="password"
                autoComplete="new-password"
                value={draft.password}
                placeholder={opened === null ? "" : t("realms.form.unchanged")}
                onChange={(e) => {
                  patch({ password: e.target.value });
                }}
              />
            </Field>
            {text(
              "realm-dir-email",
              t("realms.details.emailAttr"),
              draft.email,
              (v) => {
                patch({ email: v });
              },
            )}
            {text(
              "realm-dir-groupattr",
              t("realms.details.groupNameAttr"),
              draft.groupNameAttr,
              (v) => {
                patch({ groupNameAttr: v });
              },
            )}
            <Field label={t("realms.details.scope")} htmlFor="realm-dir-scope">
              <select
                id="realm-dir-scope"
                className={selectClass}
                value={draft.scope}
                onChange={(e) => {
                  const scope = SCOPES.find((s) => s === e.target.value) ?? "";
                  patch({ scope });
                }}
              >
                <option value="">{t("realms.form.none")}</option>
                <option value="users">{t("realms.details.scopeUsers")}</option>
                <option value="groups">
                  {t("realms.details.scopeGroups")}
                </option>
                <option value="both">{t("realms.details.scopeBoth")}</option>
              </select>
            </Field>
            <Field
              label={t("realms.details.enableNew")}
              htmlFor="realm-dir-enable-new"
            >
              <select
                id="realm-dir-enable-new"
                className={selectClass}
                value={draft.enableNew}
                onChange={(e) => {
                  patch({
                    enableNew:
                      e.target.value === ""
                        ? ""
                        : e.target.value === "true"
                          ? "true"
                          : "false",
                  });
                }}
              >
                <option value="">{t("realms.details.yesDefault")}</option>
                <option value="true">{t("common:yes")}</option>
                <option value="false">{t("common:no")}</option>
              </select>
            </Field>
            {text(
              "realm-dir-uclasses",
              t("realms.details.userClasses"),
              draft.userClasses,
              (v) => {
                patch({ userClasses: v });
              },
              { placeholder: "inetorgperson, posixaccount, person, user" },
            )}
            {text(
              "realm-dir-gclasses",
              t("realms.details.groupClasses"),
              draft.groupClasses,
              (v) => {
                patch({ groupClasses: v });
              },
              {
                placeholder:
                  "groupOfNames, group, univentionGroup, ipausergroup",
              },
            )}
            {text(
              "realm-dir-filter",
              t("realms.details.userFilter"),
              draft.filter,
              (v) => {
                patch({ filter: v });
              },
            )}
            {text(
              "realm-dir-gfilter",
              t("realms.details.groupFilter"),
              draft.groupFilter,
              (v) => {
                patch({ groupFilter: v });
              },
            )}
          </FieldGrid>
          <div className="space-y-2">
            <p className="text-sm font-medium">
              {t("realms.details.removeVanished")}
            </p>
            {REMOVE_VANISHED.map((option) => (
              <CheckField
                key={option}
                id={`realm-dir-vanished-${option}`}
                label={t(VANISHED_LABEL[option])}
                checked={draft.removeVanished.has(option)}
                onCheckedChange={(checked) => {
                  const next = new Set(draft.removeVanished);
                  if (checked) next.add(option);
                  else next.delete(option);
                  patch({ removeVanished: next });
                }}
              />
            ))}
          </div>
        </FormSection>
      </div>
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
