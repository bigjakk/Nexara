import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  CheckField,
  Field,
  FieldGrid,
  FormSection,
} from "@/components/page/Field";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import {
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  useCreatePBSDirectoryRealm,
  usePBSDirectoryRealm,
  useUpdatePBSDirectoryRealm,
  type PBSDirectoryKind,
  type PBSLDAPRealmRead,
} from "./api/pbs-realm-queries";
import {
  REMOVE_VANISHED,
  directoryRealmChange,
  directoryRealmCreateBody,
  directoryNeedsPassword,
  directoryRealmDraft,
  isEmptyChange,
  portIsValid,
  realmChangeBody,
  type DirectoryRealmDraft,
} from "./lib/realm-forms";
import { selectClass } from "@/components/realms/RealmShell";
import { PinnedRealmRead, RealmDialog } from "./RealmEditShell";

/** The code of the server's refusal of a weaker transport (confirm_gate.go). */
const INSECURE_TRANSPORT = "insecure_ldap_transport_confirm_required";

const MODES = [
  ["ldap", "LDAP"],
  ["ldap+starttls", "STARTTLS"],
  ["ldaps", "LDAPS"],
] as const;

/** PBS's Add and Edit LDAP and Active Directory Server (widget-toolkit AuthEditLDAP.js, AuthEditAD.js). */
export function PBSLDAPRealmDialog({
  pbsId,
  kind,
  realm,
  onClose,
}: {
  pbsId: string;
  kind: PBSDirectoryKind;
  /** The realm edited; null adds one. */
  realm: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  return (
    <RealmDialog
      wide
      title={
        realm === null
          ? t(kind === "ldap" ? "realms.addLdap" : "realms.addAd")
          : t("realms.editTitle", { realm })
      }
      onClose={onClose}
    >
      {realm === null ? (
        <DirectoryForm
          pbsId={pbsId}
          kind={kind}
          opened={null}
          onClose={onClose}
        />
      ) : (
        <EditDirectory
          pbsId={pbsId}
          kind={kind}
          realm={realm}
          onClose={onClose}
        />
      )}
    </RealmDialog>
  );
}

function EditDirectory({
  pbsId,
  kind,
  realm,
  onClose,
}: {
  pbsId: string;
  kind: PBSDirectoryKind;
  realm: string;
  onClose: () => void;
}) {
  const query = usePBSDirectoryRealm(pbsId, kind, realm);
  return (
    <PinnedRealmRead query={query} onClose={onClose}>
      {(opened, reload) => (
        <DirectoryForm
          pbsId={pbsId}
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
  pbsId,
  kind,
  opened,
  reload,
  onClose,
}: {
  pbsId: string;
  kind: PBSDirectoryKind;
  opened: PBSLDAPRealmRead | null;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const create = useCreatePBSDirectoryRealm(pbsId, kind);
  const update = useUpdatePBSDirectoryRealm(pbsId, kind, opened?.realm ?? "");
  const settle = useSaveOutcome();
  const [draft, setDraft] = useState(() => directoryRealmDraft(opened));
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const [transport, setTransport] = useState<ConfirmRequired | null>(null);
  const version = usePBSVersion(pbsId);
  const offersDefault = pbsOffers(version, PBS_FEATURES.SIMPLE_REALM_CONFIG);
  const sending = useRef(false);
  const patch = (next: Partial<DirectoryRealmDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const isLdap = kind === "ldap";
  const tls = draft.mode !== "ldap";

  const change =
    opened === null ? null : directoryRealmChange(kind, opened, draft);
  const unchanged =
    change === null || isEmptyChange(change, opened?.default, draft.default);
  // PBS binds with the stored password to the new place: it is entered again.
  const moves = opened !== null && directoryNeedsPassword(opened, draft);
  const passwordRequired = moves && !draft.anonymous;
  const passwordRemoved = moves && draft.anonymous;
  const complete =
    (!passwordRequired || draft.password !== "") &&
    draft.server1.trim() !== "" &&
    portIsValid(draft.port) &&
    (opened !== null || draft.realm.trim().length >= 2) &&
    (!isLdap || (draft.baseDn.trim() !== "" && draft.userAttr.trim() !== "")) &&
    (draft.anonymous ||
      (draft.bindDn.trim() !== "" &&
        (opened !== null || draft.password !== "")));
  const pending = create.isPending || update.isPending;

  const onSave = (acknowledged = false) => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    setTransport(null);
    const release = () => {
      sending.current = false;
    };
    const fail = (err: unknown) => {
      const weaker = confirmRequiredFromError(
        err,
        [INSECURE_TRANSPORT],
        opened?.realm ?? null,
      );
      if (weaker !== null) setTransport(weaker);
      else if (err instanceof ApiClientError && err.status === 409)
        setStale(true);
      else setError(describeError(err) || t("realms.saveFailed"));
    };
    if (opened === null) {
      const sent = create.mutateAsync(directoryRealmCreateBody(kind, draft));
      sent.then(release, release);
      settle(sent, {
        action: t("realms.adding", { realm: draft.realm.trim() }),
        onSuccess: onClose,
        onError: fail,
      });
      return;
    }
    if (change === null) return;
    const sent = update.mutateAsync({
      ...realmChangeBody(change, opened.save_token),
      ...(acknowledged ? { acknowledge_insecure_tls: true } : {}),
    });
    sent.then(release, release);
    settle(sent, {
      action: t("realms.saving", { realm: opened.realm }),
      onSuccess: onClose,
      onError: fail,
    });
  };

  const text = (
    id: string,
    label: string,
    value: string,
    set: (v: string) => void,
    extra?: {
      placeholder?: string;
      hint?: string;
      disabled?: boolean;
      type?: string;
    },
  ) => (
    <Field label={label} htmlFor={id} hint={extra?.hint}>
      <Input
        id={id}
        type={extra?.type ?? "text"}
        value={value}
        placeholder={extra?.placeholder}
        disabled={extra?.disabled === true}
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
        <FormSection title={t("realms.general")}>
          <FieldGrid>
            <Field label={t("realms.realm")} htmlFor="pbs-dir-realm">
              {opened === null ? (
                <Input
                  id="pbs-dir-realm"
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
            {text("pbs-dir-server1", t("realms.server"), draft.server1, (v) => {
              patch({ server1: v });
            })}
            {isLdap &&
              text(
                "pbs-dir-base",
                t("realms.baseDn"),
                draft.baseDn,
                (v) => {
                  patch({ baseDn: v });
                },
                { placeholder: "cn=Users,dc=company,dc=net" },
              )}
            {text(
              "pbs-dir-server2",
              t("realms.server2"),
              draft.server2,
              (v) => {
                patch({ server2: v });
              },
            )}
            {isLdap &&
              text(
                "pbs-dir-attr",
                t("realms.userAttr"),
                draft.userAttr,
                (v) => {
                  patch({ userAttr: v });
                },
                { placeholder: "uid / sAMAccountName" },
              )}
            <Field
              label={t("realms.port")}
              htmlFor="pbs-dir-port"
              error={
                portIsValid(draft.port) ? undefined : t("realms.portInvalid")
              }
            >
              <Input
                id="pbs-dir-port"
                value={draft.port}
                placeholder={t("realms.portDefault")}
                inputMode="numeric"
                onChange={(e) => {
                  patch({ port: e.target.value });
                }}
              />
            </Field>
            <Field label={t("realms.mode")} htmlFor="pbs-dir-mode">
              <select
                id="pbs-dir-mode"
                className={selectClass}
                value={draft.mode}
                onChange={(e) => {
                  patch({ mode: e.target.value });
                }}
              >
                {MODES.map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <CheckField
              id="pbs-dir-verify"
              label={t("realms.verify")}
              hint={t("realms.verifyHint")}
              checked={draft.verify && tls}
              disabled={!tls}
              onCheckedChange={(checked) => {
                patch({ verify: checked });
              }}
            />
            {offersDefault && (
              <CheckField
                id="pbs-dir-default"
                label={t("realms.default")}
                hint={t("realms.defaultHint")}
                checked={draft.default}
                onCheckedChange={(checked) => {
                  patch({ default: checked });
                }}
              />
            )}
          </FieldGrid>
          <CheckField
            id="pbs-dir-anonymous"
            label={t("realms.anonymous")}
            hint={
              passwordRemoved
                ? t("realms.passwordRemoved")
                : t("realms.anonymousHint")
            }
            checked={draft.anonymous}
            onCheckedChange={(checked) => {
              patch({ anonymous: checked });
            }}
          />
          {!draft.anonymous && (
            <FieldGrid>
              {text(
                "pbs-dir-binddn",
                t("realms.bindDn"),
                draft.bindDn,
                (v) => {
                  patch({ bindDn: v });
                },
                {
                  placeholder: isLdap
                    ? "cn=user,dc=company,dc=net"
                    : "user@company.net",
                },
              )}
              <Field
                label={t("realms.bindPassword")}
                htmlFor="pbs-dir-password"
                hint={
                  passwordRequired
                    ? t("realms.passwordRequired")
                    : t("realms.bindPasswordHint")
                }
              >
                <Input
                  id="pbs-dir-password"
                  type="password"
                  autoComplete="new-password"
                  value={draft.password}
                  placeholder={opened === null ? "" : t("realms.unchanged")}
                  onChange={(e) => {
                    patch({ password: e.target.value });
                  }}
                />
              </Field>
            </FieldGrid>
          )}
          {text("pbs-dir-comment", t("common.comment"), draft.comment, (v) => {
            patch({ comment: v });
          })}
        </FormSection>
        <FormSection title={t("realms.syncOptions")}>
          <FieldGrid>
            {text(
              "pbs-dir-firstname",
              t("realms.firstnameAttr"),
              draft.firstname,
              (v) => {
                patch({ firstname: v });
              },
              { hint: t("realms.oftenGivenName") },
            )}
            {text(
              "pbs-dir-classes",
              t("realms.userClasses"),
              draft.userClasses,
              (v) => {
                patch({ userClasses: v });
              },
              { placeholder: "inetorgperson, posixaccount, person, user" },
            )}
            {text(
              "pbs-dir-lastname",
              t("realms.lastnameAttr"),
              draft.lastname,
              (v) => {
                patch({ lastname: v });
              },
              { hint: t("realms.oftenSn") },
            )}
            {text(
              "pbs-dir-filter",
              t("realms.userFilter"),
              draft.filter,
              (v) => {
                patch({ filter: v });
              },
            )}
            {text(
              "pbs-dir-email",
              t("realms.emailAttr"),
              draft.email,
              (v) => {
                patch({ email: v });
              },
              { hint: isLdap ? t("realms.oftenMail") : t("realms.oftenUpn") },
            )}
            <Field label={t("realms.enableNew")} htmlFor="pbs-dir-enable-new">
              <select
                id="pbs-dir-enable-new"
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
                <option value="">{t("realms.yesDefault")}</option>
                <option value="true">{t("common:yes")}</option>
                <option value="false">{t("common:no")}</option>
              </select>
            </Field>
          </FieldGrid>
          <div className="space-y-2">
            <p className="text-sm font-medium">{t("realms.removeVanished")}</p>
            {REMOVE_VANISHED.map((option) => (
              <CheckField
                key={option}
                id={`pbs-dir-vanished-${option}`}
                label={t(`realms.vanished.${option}`)}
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
      {transport !== null && (
        <div className="space-y-2 rounded-md border border-amber-500/40 p-3 text-sm">
          <p>{transport.message}</p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              onSave(true);
            }}
          >
            {t("realms.saveAnyway")}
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
          onClick={() => {
            onSave();
          }}
        >
          {pending
            ? t("realms.checking")
            : opened === null
              ? t("realms.add")
              : t("realms.save")}
        </Button>
      </DialogFooter>
    </>
  );
}
