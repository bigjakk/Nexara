import { useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Plus, Loader2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { PageHeader } from "@/components/page/PageHeader";
import { Panel } from "@/components/page/Panel";
import type { APIKeyResponse } from "@/types/api";
import {
  useAPIKeys,
  useCreateAPIKey,
  useRevokeAPIKey,
} from "../api/api-key-queries";
import { APIKeyTable } from "../components/APIKeyTable";
import { CreateAPIKeyDialog } from "../components/CreateAPIKeyDialog";
import { RevokeAPIKeyDialog } from "../components/RevokeAPIKeyDialog";
import { getKeyStatus } from "../lib/api-keys";

export function APIKeysPage() {
  const navigate = useNavigate();
  const { data: keys, isLoading } = useAPIKeys();
  const createMutation = useCreateAPIKey();
  const revokeMutation = useRevokeAPIKey();

  // Where focus goes when a dialog's opener has gone by the time it closes:
  // a revoked key's Revoke button, or "Create your first API key", which
  // the first key takes away with the empty list.
  const keysCard = useRef<HTMLElement>(null);
  const focusKeys = () => keysCard.current;

  const [createDialogOpen, setCreateDialogOpen] = useState(false);
  const [showRevoked, setShowRevoked] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<APIKeyResponse | null>(null);

  const total = keys?.length ?? 0;
  const active = (keys ?? []).filter(
    (k) => getKeyStatus(k).label === "Active",
  ).length;
  // A revoked key cannot be used or removed: it stays as a record, folded
  // away until asked for, so the list does not fill with dead keys.
  const revokedCount = (keys ?? []).filter((k) => k.is_revoked).length;
  const shownKeys = (keys ?? []).filter((k) => showRevoked || !k.is_revoked);

  return (
    <div className="max-w-5xl space-y-5">
      <PageHeader
        help="apiKeys"
        title="API keys"
        summary={
          isLoading
            ? undefined
            : total === 0
              ? "No keys yet. A key lets a script call the Nexara API with your permissions."
              : `${String(total)} key${total !== 1 ? "s" : ""}, ${String(active)} active. Each one calls the Nexara API with your permissions.`
        }
        actions={
          <>
            <Button
              variant="outline"
              onClick={() => {
                void navigate("/settings/api-docs");
              }}
            >
              API reference
            </Button>
            <Button
              onClick={() => {
                setCreateDialogOpen(true);
              }}
            >
              <Plus className="h-4 w-4" />
              Create API key
            </Button>
          </>
        }
      />

      <Panel
        ref={keysCard}
        tabIndex={-1}
        flush
        title="Your API keys"
        className="outline-none"
        actions={
          revokedCount > 0 ? (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setShowRevoked((v) => !v);
              }}
            >
              {showRevoked
                ? "Hide revoked"
                : `Show revoked (${String(revokedCount)})`}
            </Button>
          ) : undefined
        }
      >
        {/* In the panel, not in place of the page: a list read again after it
            failed would take the dialog with a new key's one showing away. */}
        {isLoading ? (
          <div className="flex h-40 items-center justify-center">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
          </div>
        ) : !keys || keys.length === 0 ? (
          <div className="flex flex-col items-center px-[18px] py-10 text-center">
            <p className="text-sm font-medium">No API keys yet</p>
            <p className="mt-1 max-w-sm text-sm text-muted-foreground">
              Create an API key to get started with programmatic access.
            </p>
            <Button
              variant="outline"
              className="mt-4"
              size="sm"
              onClick={() => {
                setCreateDialogOpen(true);
              }}
            >
              Create your first API key
            </Button>
          </div>
        ) : (
          <APIKeyTable keys={shownKeys} onRevoke={setRevokeTarget} />
        )}
      </Panel>

      <CreateAPIKeyDialog
        open={createDialogOpen}
        onOpenChange={setCreateDialogOpen}
        create={createMutation.mutateAsync}
        pending={createMutation.isPending}
        fallbackFocus={focusKeys}
      />

      <RevokeAPIKeyDialog
        target={revokeTarget}
        onClose={() => {
          setRevokeTarget(null);
        }}
        revoke={revokeMutation.mutateAsync}
        pending={revokeMutation.isPending}
        fallbackFocus={focusKeys}
      />
    </div>
  );
}
