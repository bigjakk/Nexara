import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { DateTime } from "@/components/DateTime";
import type { APIKeyResponse } from "@/types/api";
import { getKeyStatus } from "../lib/api-keys";

function formatDate(dateStr: string | null) {
  return <DateTime value={dateStr} kind="date" fallback="Never" />;
}

interface APIKeyTableProps {
  /** The keys to show: the caller folds revoked ones away until asked. */
  keys: APIKeyResponse[];
  onRevoke: (key: APIKeyResponse) => void;
}

/** An account's API keys: the caller's own, or a service user's. */
export function APIKeyTable({ keys, onRevoke }: APIKeyTableProps) {
  // Revoke is the only action, so revoked keys alone show no actions column.
  const anyRowAction = keys.some((k) => !k.is_revoked);
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead className="whitespace-nowrap">Key prefix</TableHead>
          <TableHead>Created</TableHead>
          <TableHead className="whitespace-nowrap">Last used</TableHead>
          <TableHead>Expires</TableHead>
          <TableHead>Status</TableHead>
          {anyRowAction && (
            <TableHead className="w-24">
              <span className="sr-only">Actions</span>
            </TableHead>
          )}
        </TableRow>
      </TableHeader>
      <TableBody>
        {keys.length === 0 && (
          <TableRow>
            <TableCell
              colSpan={6}
              className="py-6 text-center text-sm text-muted-foreground"
            >
              No active keys.
            </TableCell>
          </TableRow>
        )}
        {keys.map((apiKey) => {
          const status = getKeyStatus(apiKey);
          return (
            <TableRow key={apiKey.id}>
              <TableCell className="min-w-[8rem] font-medium">
                {apiKey.name}
              </TableCell>
              <TableCell>
                <code className="whitespace-nowrap rounded-[5px] bg-foreground/[0.07] px-1.5 py-0.5 font-mono text-xs">
                  {apiKey.key_prefix}…
                </code>
              </TableCell>
              <TableCell className="whitespace-nowrap text-muted-foreground">
                {formatDate(apiKey.created_at)}
              </TableCell>
              <TableCell className="whitespace-nowrap text-muted-foreground">
                {formatDate(apiKey.last_used_at)}
              </TableCell>
              <TableCell className="whitespace-nowrap text-muted-foreground">
                {formatDate(apiKey.expires_at)}
              </TableCell>
              <TableCell>
                <Badge variant={status.variant}>{status.label}</Badge>
              </TableCell>
              {anyRowAction && (
                <TableCell className="text-right">
                  {!apiKey.is_revoked && (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="text-destructive hover:text-destructive"
                      onClick={() => {
                        onRevoke(apiKey);
                      }}
                    >
                      Revoke
                    </Button>
                  )}
                </TableCell>
              )}
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}
