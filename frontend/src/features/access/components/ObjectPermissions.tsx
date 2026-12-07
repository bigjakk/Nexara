import { useState } from "react";
import { ShieldCheck } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useAuth } from "@/hooks/useAuth";

import { useAccessCapabilities } from "../api/access-queries";
import { AccessACLSection } from "./AccessACLSection";

/**
 * The ACL entries on one object's path, as Proxmox's Permissions tab on a
 * guest, a storage, a pool or an SDN zone shows them: the cluster's own list,
 * fixed to that path.
 */
export function ObjectPermissions({
  clusterId,
  path,
}: {
  clusterId: string;
  path: string;
}) {
  const capabilities = useAccessCapabilities(clusterId);
  return (
    <AccessACLSection
      clusterId={clusterId}
      capabilities={capabilities}
      fixedPath={path}
    />
  );
}

/** A row action that opens an object's Permissions, for a view with no page of its own. */
export function ObjectPermissionsButton({
  clusterId,
  path,
}: {
  clusterId: string;
  path: string;
}) {
  const { t } = useTranslation("access");
  const { canView } = useAuth();
  const [open, setOpen] = useState(false);
  if (!canView("access")) return null;
  const title = t("objectPermissions", { path });
  return (
    <>
      <Button
        variant="ghost"
        size="icon"
        className="h-8 w-8 text-muted-foreground"
        aria-label={title}
        title={title}
        onClick={(e) => {
          e.stopPropagation();
          setOpen(true);
        }}
      >
        <ShieldCheck className="h-4 w-4" />
      </Button>
      {/* The dialog is portalled, but its clicks (the overlay's too) still
          bubble through the React tree to a row's onClick; stop them here. */}
      <span
        onClick={(e) => {
          e.stopPropagation();
        }}
      >
        <Dialog open={open} onOpenChange={setOpen}>
          <DialogContent className="max-w-3xl">
            <DialogHeader>
              <DialogTitle>{title}</DialogTitle>
              <DialogDescription className="sr-only">{title}</DialogDescription>
            </DialogHeader>
            {open && <ObjectPermissions clusterId={clusterId} path={path} />}
          </DialogContent>
        </Dialog>
      </span>
    </>
  );
}
