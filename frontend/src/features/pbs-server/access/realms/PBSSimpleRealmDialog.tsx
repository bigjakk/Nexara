import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { CheckField, Field } from "@/components/page/Field";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  usePBSSimpleRealm,
  useUpdatePBSSimpleRealm,
  type PBSSimpleRealmRead,
} from "./api/pbs-realm-queries";
import {
  isEmptyChange,
  realmChangeBody,
  simpleRealmChange,
  simpleRealmDraft,
} from "./lib/realm-forms";
import { PinnedRealmRead, RealmDialog } from "./RealmEditShell";

/** PBS's edit window of the pam and pbs realms (widget-toolkit AuthEditSimple.js): Default Realm and Comment. */
export function PBSSimpleRealmDialog({
  pbsId,
  kind,
  onClose,
}: {
  pbsId: string;
  kind: "pam" | "pbs";
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const query = usePBSSimpleRealm(pbsId, kind);
  return (
    <RealmDialog
      title={t("realms.editTitle", { realm: kind })}
      onClose={onClose}
    >
      <PinnedRealmRead query={query} onClose={onClose}>
        {(opened, reload) => (
          <SimpleRealmForm
            pbsId={pbsId}
            kind={kind}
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
  pbsId,
  kind,
  opened,
  reload,
  onClose,
}: {
  pbsId: string;
  kind: "pam" | "pbs";
  opened: PBSSimpleRealmRead;
  reload: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const update = useUpdatePBSSimpleRealm(pbsId, kind);
  const settle = useSaveOutcome();
  const [draft, setDraft] = useState(() => simpleRealmDraft(opened));
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const sending = useRef(false);
  const change = simpleRealmChange(opened, draft);
  const unchanged = isEmptyChange(change, opened.default, draft.default);

  const onSave = () => {
    if (sending.current) return;
    sending.current = true;
    setError("");
    const sent = update.mutateAsync(realmChangeBody(change, opened.save_token));
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("realms.saving", { realm: kind }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409) setStale(true);
        else setError(describeError(err) || t("realms.saveFailed"));
      },
    });
  };

  return (
    <>
      <div className="space-y-4">
        <Field label={t("realms.realm")}>
          <p className="font-mono text-sm">{kind}</p>
        </Field>
        <CheckField
          id="pbs-realm-default"
          label={t("realms.default")}
          hint={t("realms.defaultHint")}
          checked={draft.default}
          onCheckedChange={(checked) => {
            setDraft((d) => ({ ...d, default: checked }));
          }}
        />
        <Field label={t("common.comment")} htmlFor="pbs-realm-comment">
          <Input
            id="pbs-realm-comment"
            value={draft.comment}
            onChange={(e) => {
              setDraft((d) => ({ ...d, comment: e.target.value }));
            }}
          />
        </Field>
      </div>
      {stale && (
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
        <Button disabled={unchanged || update.isPending} onClick={onSave}>
          {update.isPending ? t("common.working") : t("realms.save")}
        </Button>
      </DialogFooter>
    </>
  );
}
