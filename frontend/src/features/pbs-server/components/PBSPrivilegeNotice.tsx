import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { ShieldAlert } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { helpTopicPath } from "@/lib/help-topics";
import { isPBSRefusal } from "../lib/refusal";

/**
 * What a tab shows when PBS refused a read: PBS's sentence, the privilege and
 * path Nexara's token needs for the screen, and where the guide explains it.
 * Renders nothing for any other error, which the tab words itself.
 */
export function PBSPrivilegeNotice({ error }: { error: unknown }) {
  const { t } = useTranslation("pbs-server");
  if (!isPBSRefusal(error)) return null;
  return (
    <Panel>
      <div className="flex items-start gap-2.5 text-sm">
        <ShieldAlert
          className="mt-0.5 h-4 w-4 shrink-0 text-amber-500"
          aria-hidden="true"
        />
        <div className="space-y-1">
          <p>{error.message}</p>
          <p className="text-muted-foreground">
            {t("frame.grantInPBS")}{" "}
            <Link
              to={helpTopicPath("pbsTokenPrivileges")}
              className="underline"
            >
              {t("frame.whatTheTokenNeeds")}
            </Link>
          </p>
        </div>
      </div>
    </Panel>
  );
}
