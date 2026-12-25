import { Loader2 } from "lucide-react";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import type { APIKeyResponse } from "@/types/api";

interface RevokeAPIKeyDialogProps {
  target: APIKeyResponse | null;
  onClose: () => void;
  /** A failure is the app's toast's; the dialog stays open on it. */
  revoke: (id: string) => Promise<unknown>;
  pending: boolean;
  fallbackFocus: () => HTMLElement | null;
}

export function RevokeAPIKeyDialog({
  target,
  onClose,
  revoke,
  pending,
  fallbackFocus,
}: RevokeAPIKeyDialogProps) {
  const handleRevoke = async () => {
    if (target === null) return;
    try {
      await revoke(target.id);
      onClose();
    } catch {
      // Shown by the app's toast.
    }
  };

  return (
    <AlertDialog
      open={target !== null}
      onOpenChange={(open: boolean) => {
        if (!open) onClose();
      }}
    >
      <AlertDialogContent fallbackFocus={fallbackFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle>Revoke API key</AlertDialogTitle>
          <AlertDialogDescription>
            Are you sure you want to revoke the API key &ldquo;
            {target?.name}&rdquo;? Any applications using this key will lose
            access immediately. This action cannot be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction
            className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            disabled={pending}
            onClick={(e: React.MouseEvent) => {
              e.preventDefault();
              void handleRevoke();
            }}
          >
            {pending ? (
              <>
                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                Revoking…
              </>
            ) : (
              "Revoke key"
            )}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
