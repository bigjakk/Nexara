import { useRef, useState } from "react";
import { AlertTriangle, Check, Copy, Loader2 } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { copyText } from "@/lib/clipboard";
import type { CreateAPIKeyRequest, CreateAPIKeyResponse } from "@/types/api";
import {
  EXPIRY_LABELS,
  getExpirySeconds,
  type ExpiryOption,
} from "../lib/api-keys";

interface CreateAPIKeyDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  create: (data: CreateAPIKeyRequest) => Promise<CreateAPIKeyResponse>;
  pending: boolean;
  /** Where focus goes when what opened the form has gone. */
  fallbackFocus: () => HTMLElement | null;
}

/**
 * The form that creates an API key, then the key itself in a dialog of its own:
 * it is shown this once. `create`'s hook opts out of the app's error toast, as
 * the form shows a failure itself.
 */
export function CreateAPIKeyDialog({
  open,
  onOpenChange,
  create,
  pending,
  fallbackFocus,
}: CreateAPIKeyDialogProps) {
  const settle = useSaveOutcome();
  const [keyName, setKeyName] = useState("");
  const [expiry, setExpiry] = useState<ExpiryOption>("never");
  const [createError, setCreateError] = useState("");

  const [createdKey, setCreatedKey] = useState("");
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const keyField = useRef<HTMLTextAreaElement>(null);
  const copyButton = useRef<HTMLButtonElement>(null);

  // Held open while a create is out, so that its answer has somewhere to go.
  const changeOpen = (next: boolean) => {
    if (pending) return;
    if (!next) reset();
    onOpenChange(next);
  };

  const reset = () => {
    setKeyName("");
    setExpiry("never");
    setCreateError("");
  };

  const putAway = () => {
    setCreatedKey("");
    setCopied(false);
    setCopyError("");
  };

  const handleCreate = () => {
    setCreateError("");
    const name = keyName.trim();
    settle(create({ name, expires_in: getExpirySeconds(expiry) }), {
      action: `Creating API key ${name}`,
      onSuccess: (res) => {
        setCreatedKey(res.key);
        reset();
        onOpenChange(false);
      },
      // The page was left (Back): the key cannot be shown any more.
      onLateSuccess: () => {
        toast.warning(
          `API key ${name} was created, but the page was closed before it could be shown. Revoke it and create another.`,
        );
      },
      onError: (err) => {
        setCreateError(
          err instanceof ApiClientError
            ? err.message
            : "Failed to create API key",
        );
      },
    });
  };

  const handleCopy = () => {
    setCopyError("");
    // From the key field itself when the clipboard API is out of reach (plain
    // HTTP): this dialog traps focus, which a field outside it would lose.
    void copyText(createdKey, keyField.current ?? undefined).then((ok) => {
      if (!ok) {
        setCopyError(
          "Copy failed. Please select the key above and copy manually (Ctrl+C).",
        );
        return;
      }
      setCopied(true);
      setTimeout(() => {
        setCopied(false);
      }, 2000);
    });
  };

  return (
    <>
      <Dialog open={open} onOpenChange={changeOpen}>
        <DialogContent fallbackFocus={fallbackFocus}>
          <DialogHeader>
            <DialogTitle>Create API key</DialogTitle>
            <DialogDescription>
              Create a new API key for programmatic access. Give it a
              descriptive name so you can identify it later.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-2">
            <div className="space-y-2">
              <Label htmlFor="key-name">Name</Label>
              <Input
                id="key-name"
                placeholder="e.g., CI/CD Pipeline, Monitoring Script"
                value={keyName}
                onChange={(e) => {
                  setKeyName(e.target.value);
                }}
                maxLength={100}
                autoFocus
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="key-expiry">Expiration</Label>
              <Select
                value={expiry}
                onValueChange={(val) => {
                  setExpiry(val as ExpiryOption);
                }}
              >
                <SelectTrigger id="key-expiry">
                  <SelectValue placeholder="Select expiration" />
                </SelectTrigger>
                <SelectContent>
                  {(
                    Object.entries(EXPIRY_LABELS) as [ExpiryOption, string][]
                  ).map(([value, label]) => (
                    <SelectItem key={value} value={value}>
                      {label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {createError && (
              <p className="text-sm text-destructive">{createError}</p>
            )}
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              disabled={pending}
              onClick={() => {
                changeOpen(false);
              }}
            >
              Cancel
            </Button>
            <Button
              onClick={handleCreate}
              disabled={!keyName.trim() || pending}
            >
              {pending ? (
                <>
                  <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                  Creating…
                </>
              ) : (
                "Create key"
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={createdKey !== ""}
        onOpenChange={(shown) => {
          if (!shown) putAway();
        }}
      >
        <DialogContent
          fallbackFocus={fallbackFocus}
          onOpenAutoFocus={(e) => {
            // Copy, not the key: a screen reader would read it aloud.
            e.preventDefault();
            copyButton.current?.focus();
          }}
        >
          <DialogHeader>
            <DialogTitle>API key created</DialogTitle>
            <DialogDescription>
              Your new API key has been created successfully.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-2">
            <div className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 p-3">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
              <p className="text-sm text-amber-800 dark:text-amber-200">
                Copy your API key now. It is not shown again.
              </p>
            </div>
            <div className="flex items-center gap-2">
              <textarea
                ref={keyField}
                readOnly
                rows={2}
                value={createdKey}
                aria-label="API key"
                spellCheck={false}
                className="min-w-0 flex-1 resize-none break-all rounded-md bg-foreground/[0.06] px-3 py-2 font-mono text-sm"
                onFocus={(e) => {
                  e.currentTarget.select();
                }}
              />
              <Button
                ref={copyButton}
                aria-label="Copy API key"
                variant="outline"
                size="icon"
                className="shrink-0"
                onClick={handleCopy}
              >
                {copied ? (
                  <Check className="h-4 w-4 text-emerald-600" />
                ) : (
                  <Copy className="h-4 w-4" />
                )}
              </Button>
            </div>
            {copyError && (
              <p className="text-sm text-destructive">{copyError}</p>
            )}
          </div>
          <DialogFooter>
            <Button onClick={putAway}>Done</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
