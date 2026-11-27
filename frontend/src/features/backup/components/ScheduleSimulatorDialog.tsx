import { useState } from "react";
import { useTranslation } from "react-i18next";
import { CalendarClock } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, FieldGrid } from "@/components/page/Field";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { usePermissions } from "@/hooks/usePermissions";
import { describeError } from "@/lib/api-error";
import { formatExactDate, formatTime } from "@/lib/format";
import { useScheduleAnalysis, type ScheduleAsked } from "../api/backup-queries";

interface ScheduleSimulatorDialogProps {
  clusterId: string;
  /** The schedule it opens with: a job row's, or none from the panel. */
  schedule?: string;
  /** A job row's icon, or the panel's labelled button. */
  variant: "icon" | "button";
}

/** Proxmox's default count, of 1 to 100 (PVE/API2/Cluster/Jobs.pm). */
const ITERATIONS = "10";

/**
 * Proxmox's Schedule Simulator (window/ScheduleSimulator.js): when a schedule
 * fires next, as Proxmox works it out, each time in this browser's time zone,
 * as Proxmox's own window shows it. The route takes view:cluster.
 */
export function ScheduleSimulatorDialog({
  clusterId,
  schedule = "",
  variant,
}: ScheduleSimulatorDialogProps) {
  const { t } = useTranslation("backup");
  const { hasPermission } = usePermissions();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState(schedule);
  const [iterations, setIterations] = useState(ITERATIONS);
  const [asked, setAsked] = useState<ScheduleAsked | null>(null);
  const analysis = useScheduleAnalysis(clusterId, asked);

  if (!hasPermission("view", "cluster")) return null;

  const count = Number(iterations);
  const countValid = Number.isInteger(count) && count >= 1 && count <= 100;
  const canSimulate = text.trim() !== "" && countValid && !analysis.isFetching;

  const simulate = () => {
    const next = { schedule: text.trim(), iterations: count };
    if (
      asked?.schedule === next.schedule &&
      asked.iterations === next.iterations
    ) {
      void analysis.refetch();
    } else {
      setAsked(next);
    }
  };

  const onOpenChange = (next: boolean) => {
    setOpen(next);
    if (next) {
      setText(schedule);
      setIterations(ITERATIONS);
      setAsked(null);
    }
  };

  const message = (body: string) => (
    <TableRow>
      <TableCell colSpan={2} className="text-center text-muted-foreground">
        {body}
      </TableCell>
    </TableRow>
  );
  const rows = () => {
    if (asked === null) return message(t("scheduleSimulator.notSimulated"));
    if (analysis.isError) {
      return message(
        t("scheduleSimulator.failed", { error: describeError(analysis.error) }),
      );
    }
    if (analysis.data === undefined) {
      return message(t("scheduleSimulator.simulating"));
    }
    if (analysis.data.length === 0) return message(t("common:none"));
    return analysis.data.map((event) => (
      <TableRow key={event.timestamp}>
        <TableCell>{formatExactDate(event.timestamp * 1000)}</TableCell>
        <TableCell className="text-right">
          {formatTime(event.timestamp * 1000)}
        </TableCell>
      </TableRow>
    ));
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogTrigger asChild>
        {variant === "icon" ? (
          <Button
            variant="ghost"
            size="sm"
            title={t("scheduleSimulator.openForJob")}
          >
            <CalendarClock className="h-4 w-4" />
          </Button>
        ) : (
          <Button variant="outline" size="sm" className="gap-1.5">
            <CalendarClock className="h-3.5 w-3.5" />
            {t("scheduleSimulator.open")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("scheduleSimulator.title")}</DialogTitle>
          <DialogDescription>
            {t("scheduleSimulator.description")}
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSimulate) simulate();
          }}
        >
          <FieldGrid>
            <Field
              label={t("scheduleSimulator.schedule")}
              htmlFor="schedule-simulator-schedule"
            >
              <Input
                id="schedule-simulator-schedule"
                value={text}
                maxLength={128}
                placeholder="mon..fri 02:30"
                onChange={(e) => {
                  setText(e.target.value);
                }}
              />
            </Field>
            <Field
              label={t("scheduleSimulator.iterations")}
              htmlFor="schedule-simulator-iterations"
              error={countValid ? undefined : t("scheduleSimulator.bounds")}
            >
              <Input
                id="schedule-simulator-iterations"
                inputMode="numeric"
                value={iterations}
                onChange={(e) => {
                  setIterations(e.target.value);
                }}
              />
            </Field>
          </FieldGrid>
          <div className="flex justify-end">
            <Button type="submit" size="sm" disabled={!canSimulate}>
              {t("scheduleSimulator.simulate")}
            </Button>
          </div>
        </form>
        <div className="max-h-72 overflow-y-auto rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("scheduleSimulator.date")}</TableHead>
                <TableHead className="text-right">
                  {t("scheduleSimulator.time")}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>{rows()}</TableBody>
          </Table>
        </div>
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              setOpen(false);
            }}
          >
            {t("scheduleSimulator.done")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
