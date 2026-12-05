import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  usePBSRemote,
  useSavePBSRemote,
  type PBSRemoteRead,
} from "./pbs-remote-queries";
import {
  buildRemoteSave,
  remoteFormValues,
  remoteNeedsPassword,
  type RemoteFormValues,
} from "./remote-form";

// A remote's id, REMOTE_ID_SCHEMA: a PBS safe id of 3 to 32 characters.
const ID = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

/**
 * PBS's remote editor (www/window/RemoteEdit.js). The id is fixed once made;
 * the password is write-only (empty on an edit means unchanged) and is asked
 * for again when the remote is to be reached somewhere else. `name` null adds.
 */
export function PBSRemoteDialog({
  pbsId,
  name,
  onClose,
}: {
  pbsId: string;
  name: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-remotes");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {name === null ? t("addTitle") : t("editTitle", { name })}
          </DialogTitle>
        </DialogHeader>
        {name === null ? (
          <RemoteForm pbsId={pbsId} opened={null} onClose={onClose} />
        ) : (
          <EditRemote pbsId={pbsId} name={name} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditRemote({
  pbsId,
  name,
  onClose,
}: {
  pbsId: string;
  name: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-remotes");
  const query = usePBSRemote(pbsId, name);
  const { opened, generation } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <p role="alert" className="text-sm text-destructive">
        {describeError(query.error) || t("readFailed")}
      </p>
    ) : (
      <Skeleton className="h-40 w-full" />
    );
  }
  return (
    <RemoteForm
      key={generation}
      pbsId={pbsId}
      opened={opened}
      onClose={onClose}
    />
  );
}

function RemoteForm({
  pbsId,
  opened,
  onClose,
}: {
  pbsId: string;
  /** The remote as read when the editor opened, with its save token; null adds one. */
  opened: PBSRemoteRead | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-remotes");
  const version = usePBSVersion(pbsId);
  const save = useSavePBSRemote(pbsId);
  const settle = useSaveOutcome();
  const base = useId();
  const creating = opened === null;
  const [id, setId] = useState(opened?.name ?? "");
  const [values, setValues] = useState<RemoteFormValues>(() =>
    remoteFormValues(opened),
  );
  const set = <K extends keyof RemoteFormValues>(
    key: K,
    value: RemoteFormValues[K],
  ) => {
    setValues((prev) => ({ ...prev, [key]: value }));
  };
  const nodeProxy = pbsOffers(version, PBS_FEATURES.REMOTE_NODE_PROXY);
  const body = buildRemoteSave(values, id, opened, nodeProxy);
  // Pointing the stored password somewhere new asks for it again.
  const passwordAgain = !creating && remoteNeedsPassword(body);
  const idInvalid =
    creating &&
    id !== "" &&
    !(ID.test(id) && id.length >= 3 && id.length <= 32);
  // Save stays off until something differs from what the editor opened with.
  const changed =
    creating ||
    Object.keys(body).some((k) => k !== "name" && k !== "save_token");
  const ready =
    changed &&
    id !== "" &&
    !idInvalid &&
    values.host.trim() !== "" &&
    values.authId.trim() !== "" &&
    !passwordAgain &&
    (!creating || values.password !== "");

  const submit = () => {
    if (!ready) return;
    settle(save.mutateAsync({ create: creating, ...body }), {
      action: t("saveAction", { name: id }),
      onSuccess: onClose,
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <>
      <FieldGrid>
        <Field
          label={t("name")}
          htmlFor={`${base}-name`}
          error={idInvalid ? t("idInvalid") : undefined}
        >
          <Input
            id={`${base}-name`}
            value={id}
            disabled={!creating}
            maxLength={32}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => {
              setId(e.target.value);
            }}
          />
        </Field>
        <Field label={t("host")} htmlFor={`${base}-host`} hint={t("hostHint")}>
          <Input
            id={`${base}-host`}
            value={values.host}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => {
              set("host", e.target.value);
            }}
          />
        </Field>
        <Field label={t("authId")} htmlFor={`${base}-auth`}>
          <Input
            id={`${base}-auth`}
            value={values.authId}
            placeholder="alice@pbs"
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => {
              set("authId", e.target.value);
            }}
          />
        </Field>
        <Field
          label={t("password")}
          htmlFor={`${base}-password`}
          {...(passwordAgain ? { error: t("passwordAgain") } : {})}
        >
          <Input
            id={`${base}-password`}
            type="password"
            value={values.password}
            placeholder={creating ? undefined : t("unchanged")}
            autoComplete="new-password"
            onChange={(e) => {
              set("password", e.target.value);
            }}
          />
        </Field>
        <Field
          label={t("fingerprint")}
          htmlFor={`${base}-fingerprint`}
          hint={t("fingerprintHint")}
          className="sm:col-span-2"
        >
          <Input
            id={`${base}-fingerprint`}
            value={values.fingerprint}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => {
              set("fingerprint", e.target.value);
            }}
          />
        </Field>
        <Field
          label={t("comment")}
          htmlFor={`${base}-comment`}
          className="sm:col-span-2"
        >
          <Input
            id={`${base}-comment`}
            value={values.comment}
            maxLength={128}
            autoComplete="off"
            onChange={(e) => {
              set("comment", e.target.value);
            }}
          />
        </Field>
        {nodeProxy && (
          <CheckField
            id={`${base}-proxy`}
            label={t("useNodeProxy")}
            hint={t("useNodeProxyHint")}
            checked={values.useNodeProxy}
            onCheckedChange={(on) => {
              set("useNodeProxy", on);
            }}
            className="sm:col-span-2"
          />
        )}
      </FieldGrid>
      {save.error !== null && (
        <p role="alert" className="text-sm text-destructive">
          {save.error.message}
        </p>
      )}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button onClick={submit} disabled={!ready || save.isPending}>
          {save.isPending ? t("saving") : t("common:save")}
        </Button>
      </DialogFooter>
    </>
  );
}
