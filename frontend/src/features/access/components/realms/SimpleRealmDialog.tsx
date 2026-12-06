import { useState } from "react";
import { useTranslation } from "react-i18next";
import { FieldGrid } from "@/components/page/Field";
import { PinnedRealmRead, RealmDialog } from "@/components/realms/RealmShell";
import { realmChangeBody } from "@/components/realms/realm-forms";
import { useAccessDomain } from "../../api/access-queries";
import { useUpdateAccessRealm } from "../../api/realm-queries";
import {
  isEmptyRealmChange,
  simpleRealmChange,
  simpleRealmDraft,
  tfaIsValid,
} from "../../lib/realm-forms";
import { RealmBaseFields, RealmTFAFields } from "./RealmFields";
import { RealmSaveBar } from "./RealmSave";
import { useRealmSave } from "./useRealmSave";

/** The edit window of the pam and pve realms (dc/AuthEditBase.js): Default, TFA and Comment. */
export function SimpleRealmDialog({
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
    <RealmDialog
      title={t("realms.form.editTitle", { realm })}
      onClose={onClose}
    >
      <PinnedRealmRead
        query={query}
        onClose={onClose}
        loadFailed={t("realms.details.loadFailed")}
      >
        {(opened, reload) => (
          <SimpleRealmForm
            clusterId={clusterId}
            opened={opened}
            reload={reload}
            onClose={onClose}
          />
        )}
      </PinnedRealmRead>
    </RealmDialog>
  );
}

function SimpleRealmForm({
  clusterId,
  opened,
  reload,
  onClose,
}: {
  clusterId: string;
  opened: NonNullable<ReturnType<typeof useAccessDomain>["data"]>;
  reload: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const realm = opened.realm;
  const update = useUpdateAccessRealm(clusterId, realm);
  const save = useRealmSave(t("realms.form.saving", { realm }), realm, onClose);
  const [draft, setDraft] = useState(() => simpleRealmDraft(opened));
  const change = simpleRealmChange(opened, draft);
  return (
    <>
      <FieldGrid>
        <RealmBaseFields
          prefix="realm-simple"
          realm={realm}
          creating={false}
          onRealm={() => undefined}
          isDefault={draft.default}
          onDefault={(v) => {
            setDraft((d) => ({ ...d, default: v }));
          }}
          comment={draft.comment}
          onComment={(v) => {
            setDraft((d) => ({ ...d, comment: v }));
          }}
        />
        <RealmTFAFields
          prefix="realm-simple"
          draft={draft.tfa}
          opened={opened}
          onChange={(tfa) => {
            setDraft((d) => ({ ...d, tfa }));
          }}
        />
      </FieldGrid>
      <RealmSaveBar
        save={save}
        reload={reload}
        onClose={onClose}
        pending={update.isPending}
        disabled={isEmptyRealmChange(change) || !tfaIsValid(draft.tfa, opened)}
        label={t("realms.form.save")}
        onSave={() => {
          save.run(() =>
            update.mutateAsync(
              realmChangeBody(change, opened.save_token ?? ""),
            ),
          );
        }}
      />
    </>
  );
}
