import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Field } from "@/components/page/Field";
import {
  routeProblems,
  type RouteProblem,
  type StaticRoute,
} from "../lib/sdn-routes";

interface SDNStaticRouteDialogProps {
  /** The route being edited; null adds one. */
  route: StaticRoute | null;
  onSave: (route: StaticRoute) => void;
  onClose: () => void;
}

const EMPTY: StaticRoute = { prefix: "", via: "", iface: "", distance: "" };

/** Proxmox's Static Route editor (www/manager6/sdn/StaticRoutes.js). */
export function SDNStaticRouteDialog({
  route,
  onSave,
  onClose,
}: SDNStaticRouteDialogProps) {
  const { t } = useTranslation("networks");
  const [draft, setDraft] = useState<StaticRoute>(route ?? EMPTY);
  const [touched, setTouched] = useState(false);
  const problems = routeProblems(draft);
  const said = (p: RouteProblem): string | undefined =>
    touched && problems.includes(p) ? t(`sdnRoutes.problems.${p}`) : undefined;
  const text = (id: keyof StaticRoute, label: string, placeholder?: string) => {
    const problem =
      said(id) ??
      (id === "via" ? said("needHop") : undefined) ??
      (id === "iface" ? said("needIface") : undefined);
    return (
      <Field label={label} htmlFor={`route-${id}`} error={problem}>
        <Input
          id={`route-${id}`}
          value={draft[id]}
          placeholder={placeholder}
          onChange={(e) => {
            setDraft((d) => ({ ...d, [id]: e.target.value }));
          }}
        />
      </Field>
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {route ? t("sdnRoutes.editTitle") : t("sdnRoutes.addTitle")}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          {text("prefix", t("sdnRoutes.prefix"), "192.0.2.0/24")}
          {text("via", t("sdnRoutes.via"), "192.0.2.1")}
          {text("iface", t("sdnRoutes.iface"))}
          {text("distance", t("sdnRoutes.distance"))}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={() => {
              setTouched(true);
              if (problems.length === 0) onSave(draft);
            }}
          >
            {t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
