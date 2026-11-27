import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import type { NodeResponse } from "@/types/api";

interface NodePriorityGridProps {
  nodes: NodeResponse[];
  /** The checked nodes and their priorities. */
  value: Map<string, number>;
  onChange: (next: Map<string, number>) => void;
  /** Shows the Priority column (Proxmox's useNodePriority). */
  withPriorities?: boolean;
}

/**
 * Proxmox's node picker for an HA rule or group (ha/NodePrioritySelector.js):
 * a node is checked to be in the list, with its priority beside it, higher
 * winning.
 */
export function NodePriorityGrid({
  nodes,
  value,
  onChange,
  withPriorities = true,
}: NodePriorityGridProps) {
  const toggle = (name: string, checked: boolean) => {
    const next = new Map(value);
    if (checked) {
      if (!next.has(name)) next.set(name, 0);
    } else {
      next.delete(name);
    }
    onChange(next);
  };
  const setPriority = (name: string, priority: number) => {
    const next = new Map(value);
    next.set(name, priority);
    onChange(next);
  };
  return (
    <div className="max-h-48 overflow-y-auto rounded-md border">
      <table className="w-full text-sm">
        <thead className="bg-muted/40">
          <tr>
            <th className="px-2 py-1 text-left font-medium w-10"></th>
            <th className="px-2 py-1 text-left font-medium">Node</th>
            {withPriorities && (
              <th className="px-2 py-1 text-left font-medium w-24">Priority</th>
            )}
          </tr>
        </thead>
        <tbody>
          {nodes.map((node) => {
            const checked = value.has(node.name);
            const priority = value.get(node.name) ?? 0;
            return (
              <tr key={node.id} className="border-t">
                <td className="px-2 py-1">
                  <Checkbox
                    checked={checked}
                    onCheckedChange={(c) => {
                      toggle(node.name, c === true);
                    }}
                  />
                </td>
                <td className="px-2 py-1">{node.name}</td>
                {withPriorities && (
                  <td className="px-2 py-1">
                    <Input
                      type="number"
                      min="0"
                      value={String(priority)}
                      disabled={!checked}
                      className="h-7"
                      onChange={(e) => {
                        setPriority(
                          node.name,
                          Number.parseInt(e.target.value, 10) || 0,
                        );
                      }}
                    />
                  </td>
                )}
              </tr>
            );
          })}
          {nodes.length === 0 && (
            <tr>
              <td
                colSpan={withPriorities ? 3 : 2}
                className="px-2 py-2 text-muted-foreground"
              >
                No nodes found.
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}
