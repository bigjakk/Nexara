import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Plus } from "lucide-react";
import { usePermissions } from "@/hooks/usePermissions";
import { InterfaceFormDialog } from "./InterfaceFormDialog";

interface CreateInterfaceDialogProps {
  clusterId: string;
  nodeName: string;
  /** The node's pve-manager version, which decides whether VRF and IPv4
   *  forwarding are offered. */
  nodeVersion: string;
}

/** The Create Interface button and the form it opens. */
export function CreateInterfaceDialog({
  clusterId,
  nodeName,
  nodeVersion,
}: CreateInterfaceDialogProps) {
  const [open, setOpen] = useState(false);
  // The create route takes manage:network on the cluster.
  const canManage = usePermissions().canManage("network");

  if (!canManage) return null;

  return (
    <>
      <Button
        size="sm"
        onClick={() => {
          setOpen(true);
        }}
      >
        <Plus className="h-4 w-4" />
        Create interface
      </Button>
      <InterfaceFormDialog
        clusterId={clusterId}
        nodeName={nodeName}
        nodeVersion={nodeVersion}
        open={open}
        onOpenChange={setOpen}
      />
    </>
  );
}
