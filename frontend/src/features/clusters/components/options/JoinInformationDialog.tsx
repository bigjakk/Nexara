import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Check, Copy, Info } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { copyText } from "@/lib/clipboard";
import { joinInformationText, type JoinInformation } from "../../lib/join-info";

/**
 * Proxmox's Cluster Join Information window (dc/ClusterEdit.js): the address
 * and fingerprint of the node the answer came from, and the text a new
 * node's Join Cluster dialog takes.
 */
export function JoinInformationDialog({ info }: { info: JoinInformation }) {
  const { t } = useTranslation("clusters");
  const uid = useId();
  const [copied, setCopied] = useState(false);
  const joinField = useRef<HTMLTextAreaElement>(null);
  const text = joinInformationText(info);
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          <Info className="mr-2 h-4 w-4" />
          {t("joinInformationDialog.joinInformation")}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {t("joinInformationDialog.clusterJoinInformation")}
          </DialogTitle>
          <DialogDescription>
            {t("joinInformationDialog.copyTheJoinInformationHere")}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="space-y-1.5">
            <Label htmlFor={`${uid}-ip`}>
              {t("joinInformationDialog.ipAddress")}
            </Label>
            <Input id={`${uid}-ip`} value={info.ipAddress} readOnly />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={`${uid}-fp`}>
              {t("joinInformationDialog.fingerprint")}
            </Label>
            <Input
              id={`${uid}-fp`}
              value={info.fingerprint}
              readOnly
              className="font-mono text-xs"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={`${uid}-join`}>
              {t("joinInformationDialog.joinInformation")}
            </Label>
            <Textarea
              id={`${uid}-join`}
              ref={joinField}
              value={text}
              readOnly
              rows={6}
              className="font-mono text-xs break-all"
            />
          </div>
        </div>
        <DialogFooter>
          <Button
            onClick={() => {
              // From the field itself when the clipboard API is out of reach
              // (plain HTTP): the dialog traps focus, which a field outside it
              // would lose.
              void copyText(text, joinField.current ?? undefined).then((ok) => {
                if (!ok) {
                  toast.error(t("joinInformationDialog.copyFailed"));
                  return;
                }
                setCopied(true);
                setTimeout(() => {
                  setCopied(false);
                }, 2000);
              });
            }}
          >
            {copied ? (
              <Check className="mr-2 h-4 w-4" />
            ) : (
              <Copy className="mr-2 h-4 w-4" />
            )}
            {t("joinInformationDialog.copyInformation")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
