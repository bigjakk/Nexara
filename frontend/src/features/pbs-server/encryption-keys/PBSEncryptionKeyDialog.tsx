import { useId, useRef, useState } from "react";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";
import { Field, FieldGrid } from "@/components/page/Field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { keyFileProblem } from "./key-file";
import { useCreatePBSEncryptionKey } from "./pbs-key-queries";
import type { ShownKey } from "./ShowEncryptionKeyDialog";

// A key's id, CRYPT_KEY_ID_SCHEMA: a PBS safe id of 3 to 32 characters.
const ID = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

/**
 * PBS's Add Encryption Key (www/window/EncryptionKeysEdit.js): an id, and a
 * key PBS makes or a key file to take. The key is the answer, handed to
 * `onKey` and kept nowhere else; what was typed or uploaded is dropped with
 * the dialog and the mutation (gcTime 0).
 */
export function PBSEncryptionKeyDialog({
  pbsId,
  onClose,
  onKey,
}: {
  pbsId: string;
  onClose: () => void;
  onKey: (shown: ShownKey) => void;
}) {
  const { t } = useTranslation("pbs-encryption-keys");
  const create = useCreatePBSEncryptionKey(pbsId);
  const settle = useSaveOutcome();
  const base = useId();
  const sending = useRef(false);
  const [id, setId] = useState("");
  const [upload, setUpload] = useState(false);
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const idInvalid =
    id !== "" && !(ID.test(id) && id.length >= 3 && id.length <= 32);
  const problem = upload && text !== "" ? keyFileProblem(text) : null;
  const ready =
    id !== "" && !idInvalid && (!upload || (text !== "" && problem === null));

  const submit = () => {
    if (!ready || sending.current) return;
    sending.current = true;
    setError("");
    const sent = create.mutateAsync({
      key_id: id,
      ...(upload ? { key: text } : {}),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("creating", { id }),
      onSuccess: (answer) => {
        onKey({ id: answer.id, key: JSON.stringify(answer.key) });
        onClose();
      },
      // A key that arrives after the dialog was dismissed has nowhere to be
      // shown, and PBS will not say it again.
      onLateSuccess: () => {
        toast.warning(t("keyLost", { id }));
      },
      onError: (err) => {
        setError(describeError(err) || t("saveFailed"));
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !create.isPending) onClose();
      }}
    >
      {/* While the add is out, the key's answer needs this dialog to land in. */}
      <DialogContent className="sm:max-w-xl" hideClose={create.isPending}>
        <DialogHeader>
          <DialogTitle>{t("addTitle")}</DialogTitle>
          <DialogDescription className="sr-only">
            {t("addTitle")}
          </DialogDescription>
        </DialogHeader>
        <FieldGrid>
          <Field
            label={t("keyId")}
            htmlFor={`${base}-id`}
            error={idInvalid ? t("idInvalid") : undefined}
            className="sm:col-span-2"
          >
            <Input
              id={`${base}-id`}
              value={id}
              maxLength={32}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                setId(e.target.value);
              }}
            />
          </Field>
          <Field label={t("source")} className="sm:col-span-2">
            <div role="radiogroup" className="space-y-1.5 text-sm">
              {[false, true].map((uploading) => (
                <label key={String(uploading)} className="flex gap-2">
                  <input
                    type="radio"
                    name={`${base}-source`}
                    checked={upload === uploading}
                    onChange={() => {
                      setUpload(uploading);
                    }}
                  />
                  {uploading ? t("sourceUpload") : t("sourceNew")}
                </label>
              ))}
            </div>
          </Field>
          {upload && (
            <Field
              label={t("keyFile")}
              htmlFor={`${base}-file`}
              className="sm:col-span-2"
              error={
                problem === null
                  ? undefined
                  : t(problem === "json" ? "notJson" : "notAKey")
              }
            >
              <div className="space-y-2">
                <input
                  type="file"
                  aria-label={t("chooseFile")}
                  className="text-sm"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    if (file === undefined) return;
                    void file.text().then(setText);
                  }}
                />
                <textarea
                  id={`${base}-file`}
                  value={text}
                  rows={5}
                  autoComplete="off"
                  spellCheck={false}
                  className="flex w-full rounded-md border border-input bg-transparent px-3 py-2 font-mono text-[12.5px] focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring"
                  onChange={(e) => {
                    setText(e.target.value);
                  }}
                />
              </div>
            </Field>
          )}
        </FieldGrid>
        {error !== "" && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button
            variant="outline"
            disabled={create.isPending}
            onClick={onClose}
          >
            {t("common:cancel")}
          </Button>
          <Button onClick={submit} disabled={!ready || create.isPending}>
            {create.isPending ? t("saving") : t("common:add")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
