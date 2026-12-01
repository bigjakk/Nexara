import { CircleHelp } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { helpTopicPath, type HelpTopic } from "@/lib/help-topics";
import { cn } from "@/lib/utils";

/** A page's "?": opens the Documentation page at the section about the page. */
export function HelpLink({
  topic,
  className,
}: {
  topic: HelpTopic;
  className?: string;
}) {
  const { t } = useTranslation("docs");
  return (
    <Link
      to={helpTopicPath(topic)}
      aria-label={t("helpLink")}
      title={t("helpLink")}
      className={cn(
        "inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring",
        className,
      )}
    >
      <CircleHelp className="h-4 w-4" aria-hidden="true" />
    </Link>
  );
}
