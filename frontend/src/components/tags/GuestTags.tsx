import { useClusterOptions } from "@/features/clusters/api/cluster-options-queries";
import { parseTagStyle } from "@/features/clusters/lib/tag-options";
import { styleTags } from "@/lib/tag-style";
import { cn } from "@/lib/utils";

/**
 * A guest's tags in the datacenter's tag style (Datacenter, Options, Tag Style
 * Override): Proxmox's order and colours. `shape` is the datacenter's
 * (full, circle, dense, none), the default circle; a header passes "full".
 * Without the cluster's options (no permission, not yet read) the defaults draw.
 */
export function GuestTags({
  tags,
  clusterId,
  shape,
}: {
  tags: string;
  clusterId: string;
  shape?: "full";
}) {
  const options = useClusterOptions(clusterId);
  const style = parseTagStyle(options.data?.["tag-style"]);
  const chosen = shape ?? (style.shape === "" ? "circle" : style.shape);
  if (chosen === "none") return null;
  const styled = styleTags(tags, {
    ordering: style.ordering,
    colorMap: style.colors
      .map((c) => `${c.tag}:${c.background}${c.text ? `:${c.text}` : ""}`)
      .join(";"),
  });
  if (styled.length === 0) return null;
  return (
    <span className="inline-flex flex-wrap items-center gap-0.5">
      {styled.map((t) => (
        <span
          key={t.tag}
          title={chosen === "full" ? undefined : t.tag}
          data-tag-shape={chosen}
          style={{ backgroundColor: t.background, color: t.color }}
          className={cn(
            "inline-block overflow-hidden",
            chosen === "full" && "rounded-[3px] px-1.5 py-px text-[12px]",
            chosen === "circle" && "h-3 w-3 rounded-full text-transparent",
            chosen === "dense" && "h-3 w-1.5 text-transparent",
          )}
        >
          {t.tag}
        </span>
      ))}
    </span>
  );
}
