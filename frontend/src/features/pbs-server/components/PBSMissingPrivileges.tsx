import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { helpTopicPath } from "@/lib/help-topics";
import type { PBSTokenNeed } from "../api/pbs-server-queries";

/** The header's "N privileges missing", with the list a click opens. */
export function PBSMissingPrivileges({ missing }: { missing: PBSTokenNeed[] }) {
  const { t } = useTranslation("pbs-server");
  if (missing.length === 0) return null;
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className="rounded-full">
          <Badge variant="secondary">
            {t("frame.privilegesMissing", { count: missing.length })}
          </Badge>
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-96 space-y-2 text-sm">
        <p>{t("frame.missingIntro")}</p>
        <ul className="space-y-1.5">
          {missing.map((need) => (
            <li key={need.id}>
              <span className="font-mono text-[12.5px]">{need.privilege}</span>{" "}
              {t("frame.onPath")}{" "}
              <span className="font-mono text-[12.5px]">{need.path}</span>
              <span className="block text-muted-foreground">{need.for}</span>
            </li>
          ))}
        </ul>
        <Link
          to={helpTopicPath("pbsTokenPrivileges")}
          className="block text-sm underline"
        >
          {t("frame.whatTheTokenNeeds")}
        </Link>
      </PopoverContent>
    </Popover>
  );
}
