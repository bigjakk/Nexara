import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { selectClass } from "@/components/realms/RealmShell";
import type { AccessDomainDetail } from "../../api/access-queries";
import { tfaKeyRequired, type TfaDraft } from "../../lib/realm-forms";

/** Realm, Default and Comment, which every realm dialog opens with (dc/AuthEditBase.js). */
export function RealmBaseFields({
  realm,
  creating,
  onRealm,
  isDefault,
  onDefault,
  comment,
  onComment,
  prefix,
}: {
  realm: string;
  creating: boolean;
  onRealm: (v: string) => void;
  isDefault: boolean;
  onDefault: (v: boolean) => void;
  comment: string;
  onComment: (v: string) => void;
  prefix: string;
}) {
  const { t } = useTranslation("access");
  return (
    <>
      <Field label={t("realms.realm")} htmlFor={`${prefix}-realm`}>
        {creating ? (
          <Input
            id={`${prefix}-realm`}
            value={realm}
            autoComplete="off"
            onChange={(e) => {
              onRealm(e.target.value);
            }}
          />
        ) : (
          <p className="font-mono text-sm">{realm}</p>
        )}
      </Field>
      <CheckField
        id={`${prefix}-default`}
        label={t("realms.default")}
        hint={t("realms.form.defaultHint")}
        checked={isDefault}
        onCheckedChange={onDefault}
      />
      <Field
        label={t("realms.comment")}
        htmlFor={`${prefix}-comment`}
        className="sm:col-span-2"
      >
        <Input
          id={`${prefix}-comment`}
          value={comment}
          onChange={(e) => {
            onComment(e.target.value);
          }}
        />
      </Field>
    </>
  );
}

/** Proxmox's TFA selector (form/TFASelector.js): none, OATH/TOTP or Yubico. */
export function RealmTFAFields({
  draft,
  onChange,
  opened,
  prefix,
}: {
  draft: TfaDraft;
  onChange: (next: TfaDraft) => void;
  opened: AccessDomainDetail | null;
  prefix: string;
}) {
  const { t } = useTranslation("access");
  const patch = (next: Partial<TfaDraft>) => {
    onChange({ ...draft, ...next });
  };
  const keyHeld = opened?.tfa === "yubico" && opened.tfa_key_set === true;
  const keyRequired = tfaKeyRequired(draft, opened);
  return (
    <FieldGrid className="sm:col-span-2">
      <Field label={t("realms.details.requireTfa")} htmlFor={`${prefix}-tfa`}>
        <select
          id={`${prefix}-tfa`}
          className={selectClass}
          value={draft.type}
          onChange={(e) => {
            const v = e.target.value;
            patch({ type: v === "oath" || v === "yubico" ? v : "" });
          }}
        >
          <option value="">{t("realms.form.none")}</option>
          <option value="oath">OATH/TOTP</option>
          <option value="yubico">Yubico</option>
        </select>
      </Field>
      {draft.type === "oath" && (
        <>
          <Field
            label={t("realms.details.timeStep")}
            htmlFor={`${prefix}-step`}
          >
            <Input
              id={`${prefix}-step`}
              inputMode="numeric"
              value={draft.step}
              placeholder={t("realms.details.defaultStep")}
              onChange={(e) => {
                patch({ step: e.target.value });
              }}
            />
          </Field>
          <Field
            label={t("realms.details.secretLength")}
            htmlFor={`${prefix}-digits`}
          >
            <Input
              id={`${prefix}-digits`}
              inputMode="numeric"
              value={draft.digits}
              placeholder={t("realms.details.defaultDigits")}
              onChange={(e) => {
                patch({ digits: e.target.value });
              }}
            />
          </Field>
        </>
      )}
      {draft.type === "yubico" && (
        <>
          <Field label={t("realms.form.yubicoId")} htmlFor={`${prefix}-yid`}>
            <Input
              id={`${prefix}-yid`}
              value={draft.id}
              autoComplete="off"
              onChange={(e) => {
                patch({ id: e.target.value });
              }}
            />
          </Field>
          <Field
            label={t("realms.form.yubicoKey")}
            htmlFor={`${prefix}-ykey`}
            hint={
              keyRequired && keyHeld
                ? t("realms.form.yubicoKeyMoved")
                : undefined
            }
          >
            <Input
              id={`${prefix}-ykey`}
              type="password"
              autoComplete="new-password"
              value={draft.key}
              placeholder={keyHeld ? t("realms.form.unchanged") : ""}
              onChange={(e) => {
                patch({ key: e.target.value });
              }}
            />
          </Field>
          <Field label={t("realms.form.yubicoUrl")} htmlFor={`${prefix}-yurl`}>
            <Input
              id={`${prefix}-yurl`}
              value={draft.url}
              autoComplete="off"
              onChange={(e) => {
                patch({ url: e.target.value });
              }}
            />
          </Field>
        </>
      )}
    </FieldGrid>
  );
}
