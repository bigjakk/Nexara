import { useState } from "react";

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
import { Label } from "@/components/ui/label";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";

/** The words of the dialog, passed in by the product it serves. */
export interface UploadKeyTexts {
  title: string;
  description: string;
  fieldLabel: string;
  submit: string;
  cancel: string;
  /** What a save nobody is looking at is reported as ("Uploading …"). */
  action: string;
}

/**
 * A subscription key's upload, as Proxmox's "Upload Subscription Key" window
 * (PVE and PBS). The key's field is a password one and is gone with the
 * dialog: the key is write-only, so the caller's mutation must have
 * `gcTime: 0` and the dialog itself must be what mounts that mutation, or the
 * key outlives it in the mutation cache.
 */
export function UploadKeyDialog({
  id,
  texts,
  save,
  pending,
  onClose,
}: {
  id: string;
  texts: UploadKeyTexts;
  /** Sends the trimmed key. */
  save: (key: string) => Promise<unknown>;
  pending: boolean;
  onClose: () => void;
}) {
  const settle = useSaveOutcome(true);
  const [key, setKey] = useState("");
  const [error, setError] = useState<string | null>(null);

  const submit = () => {
    setError(null);
    settle(save(key.trim()), {
      action: texts.action,
      onSuccess: onClose,
      onError: (err) => {
        setError(describeError(err));
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{texts.title}</DialogTitle>
          <DialogDescription>{texts.description}</DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Label htmlFor={id}>{texts.fieldLabel}</Label>
          <Input
            id={id}
            type="password"
            autoComplete="one-time-code"
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
            }}
          />
          {error !== null && (
            <p className="text-sm text-destructive">{error}</p>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {texts.cancel}
          </Button>
          <Button disabled={key.trim() === "" || pending} onClick={submit}>
            {texts.submit}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
