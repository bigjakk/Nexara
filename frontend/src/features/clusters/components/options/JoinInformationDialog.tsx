import { useId, useState } from "react";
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
import { joinInformationText, type JoinInformation } from "../../lib/join-info";

/**
 * Proxmox's Cluster Join Information window (dc/ClusterEdit.js): the address
 * and fingerprint of the node the answer came from, and the text a new
 * node's Join Cluster dialog takes.
 */
export function JoinInformationDialog({ info }: { info: JoinInformation }) {
  const uid = useId();
  const [copied, setCopied] = useState(false);
  const text = joinInformationText(info);
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          <Info className="mr-2 h-4 w-4" />
          Join information
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>Cluster join information</DialogTitle>
          <DialogDescription>
            Copy the Join Information here and use it on the node you want to
            add.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="space-y-1.5">
            <Label htmlFor={`${uid}-ip`}>IP address</Label>
            <Input id={`${uid}-ip`} value={info.ipAddress} readOnly />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={`${uid}-fp`}>Fingerprint</Label>
            <Input
              id={`${uid}-fp`}
              value={info.fingerprint}
              readOnly
              className="font-mono text-xs"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={`${uid}-join`}>Join information</Label>
            <Textarea
              id={`${uid}-join`}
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
              void navigator.clipboard.writeText(text);
              setCopied(true);
              setTimeout(() => {
                setCopied(false);
              }, 2000);
            }}
          >
            {copied ? (
              <Check className="mr-2 h-4 w-4" />
            ) : (
              <Copy className="mr-2 h-4 w-4" />
            )}
            Copy information
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
