import { useState } from "react";

import { UploadKeyDialog } from "@/components/subscription/UploadKeyDialog";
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
import { Button } from "@/components/ui/button";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useNodeSubscriptionChange } from "../../api/node-system-queries";

/**
 * Proxmox's Upload Subscription Key, Check and Remove Subscription for a
 * node's subscription row. Remove asks first, in Proxmox's words; the key is
 * typed into a password field that is gone with its dialog.
 */
export function NodeSubscriptionActions({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const [keyOpen, setKeyOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const change = useNodeSubscriptionChange(clusterId, nodeName);
  const settle = useSaveOutcome(`${clusterId}/${nodeName}`);

  const run = (action: "check" | "remove", words: string) => {
    setFailure(null);
    settle(change.mutateAsync({ action }), {
      action: `${words} on ${nodeName}`,
      onError: (err) => {
        setFailure(describeError(err));
      },
    });
  };

  return (
    <div className="mt-1.5 space-y-1.5">
      <div className="flex flex-wrap gap-2">
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            setKeyOpen(true);
          }}
        >
          Upload key
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={change.isPending}
          onClick={() => {
            run("check", "Checking the subscription");
          }}
        >
          Check
        </Button>
        <Button
          variant="outline"
          size="sm"
          className="text-destructive"
          onClick={() => {
            setRemoveOpen(true);
          }}
        >
          Remove
        </Button>
      </div>
      {failure !== null && (
        <p className="text-sm text-destructive">{failure}</p>
      )}
      {keyOpen && (
        <NodeUploadKeyDialog
          clusterId={clusterId}
          nodeName={nodeName}
          onClose={() => {
            setKeyOpen(false);
          }}
        />
      )}
      <AlertDialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Remove Subscription</AlertDialogTitle>
            <AlertDialogDescription>
              Are you sure you want to remove the subscription key?
            </AlertDialogDescription>
            <p className="text-sm text-muted-foreground">
              This deletes the node&apos;s key file only. The key can stay in
              the enterprise repository&apos;s login on the node.
            </p>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              onClick={() => {
                run("remove", "Removing the subscription key");
              }}
            >
              Remove
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

/** The node's key upload: the shared dialog with its own mutation, so the key goes with it. */
function NodeUploadKeyDialog({
  clusterId,
  nodeName,
  onClose,
}: {
  clusterId: string;
  nodeName: string;
  onClose: () => void;
}) {
  const change = useNodeSubscriptionChange(clusterId, nodeName);
  return (
    <UploadKeyDialog
      id="node-subscription-key"
      texts={{
        title: "Upload Subscription Key",
        description:
          "Proxmox checks the key with the shop. The key is not shown again.",
        fieldLabel: "Subscription Key",
        submit: "Upload key",
        cancel: "Cancel",
        action: `Uploading the subscription key to ${nodeName}`,
      }}
      save={(key) => change.mutateAsync({ action: "set", key })}
      pending={change.isPending}
      onClose={onClose}
    />
  );
}
