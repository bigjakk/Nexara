import { describe, expect, it } from "vitest";
import {
  actionsFor,
  directionsOffered,
  icmpTypesFor,
  lockOutRisk,
  moveTarget,
  newRuleForm,
  ruleCreateBody,
  ruleEditDiff,
  ruleFormFrom,
  type RuleForm,
} from "./firewall-rules";
import type { FirewallRule } from "../types/network";

const form = (patch: Partial<RuleForm>): RuleForm => ({
  ...newRuleForm("cluster"),
  ...patch,
});
const RULE: FirewallRule = {
  pos: 4,
  type: "in",
  action: "DROP",
  proto: "tcp",
  dport: "22",
  source: "192.0.2.10",
  enable: 1,
  digest: "d",
};

// A host's rules: SSH accepted, then everything else dropped.
const SSH: FirewallRule = { ...RULE, pos: 0, action: "ACCEPT", source: "" };
const DROP: FirewallRule = {
  pos: 1,
  type: "in",
  action: "DROP",
  enable: 1,
  digest: "d",
};
const HOST = [SSH, DROP];
const DROP_ALL = form({ action: "DROP", enable: true });
/** lockOutRisk's answer for a rule of the set written to. */
const own = (pos: number) => ({ pos, cluster: false });
const OLD_ICMP: FirewallRule = {
  ...RULE,
  proto: "icmp",
  dport: "echo-request",
  source: "",
};

// Proxmox's rule editor (FirewallRules.js): a macro clears protocol and
// ports, ICMP takes a type in place of the port, forward is 8.3's and never a
// guest's, a group has no interface, and an edit sends only what changed.
describe("firewall rule editor rules", () => {
  it.each([
    {
      name: "a new rule starts unticked, nolog unsent",
      got: () => ruleCreateBody(newRuleForm("cluster"), "cluster"),
      want: { type: "in", action: "ACCEPT", enable: 0 },
    },
    {
      name: "a macro clears protocol and ports",
      got: () =>
        ruleCreateBody(
          form({ macro: "SSH", proto: "tcp", sport: "1", dport: "22" }),
          "cluster",
        ),
      want: { type: "in", action: "ACCEPT", enable: 0, macro: "SSH" },
    },
    {
      name: "icmp sends its type and no port",
      got: () =>
        ruleCreateBody(
          form({ proto: "icmp", icmpType: "echo-request", dport: "22" }),
          "cluster",
        ),
      want: {
        type: "in",
        action: "ACCEPT",
        enable: 0,
        proto: "icmp",
        "icmp-type": "echo-request",
      },
    },
    {
      name: "another protocol sends its port and no ICMP type",
      got: () =>
        ruleCreateBody(
          form({ proto: "tcp", icmpType: "echo-request", dport: "22" }),
          "cluster",
        ),
      want: {
        type: "in",
        action: "ACCEPT",
        enable: 0,
        proto: "tcp",
        dport: "22",
      },
    },
    {
      name: "icmpv6 lists the v6 types",
      got: () => icmpTypesFor("ipv6-icmp").some((i) => i.type === "128"),
      want: true,
    },
    {
      name: "a security group's rules name no interface",
      got: () => ruleCreateBody(form({ iface: "vmbr0" }), "group").iface,
      want: undefined,
    },
    {
      name: "forward is offered from 8.3",
      got: () => directionsOffered("cluster", "8.3"),
      want: ["in", "out", "forward"],
    },
    {
      name: "forward is not offered on 8.2",
      got: () => directionsOffered("node", "8.2"),
      want: ["in", "out"],
    },
    {
      name: "forward is offered while the release is unknown",
      got: () => directionsOffered("group", ""),
      want: ["in", "out", "forward"],
    },
    {
      name: "a forward rule being edited keeps forward on 8.2",
      got: () => directionsOffered("cluster", "8.2", "forward"),
      want: ["in", "out", "forward"],
    },
    {
      name: "a guest has no forward",
      got: () => directionsOffered("vm", "9.3"),
      want: ["in", "out"],
    },
    {
      name: "a forward rule cannot REJECT",
      got: () => actionsFor("forward"),
      want: ["ACCEPT", "DROP"],
    },
    {
      name: "an edit sends only what changed, a cleared field as empty",
      got: () =>
        ruleEditDiff(
          RULE,
          form({
            type: "in",
            action: "DROP",
            proto: "tcp",
            dport: "22",
            source: "",
            comment: "web",
            enable: true,
          }),
          "cluster",
        ),
      want: { source: "", comment: "web" },
    },
    {
      name: "an ICMP type set on an old rule clears the type it kept in dport",
      got: () =>
        ruleEditDiff(
          { ...RULE, proto: "icmp", dport: "echo-request", source: "" },
          form({
            action: "DROP",
            proto: "icmp",
            dport: "echo-request",
            icmpType: "echo-request",
            enable: true,
          }),
          "cluster",
        ),
      want: { dport: "", "icmp-type": "echo-request" },
    },
    {
      name: "an edit that unticks sends enable 0",
      got: () =>
        ruleEditDiff(
          RULE,
          form({
            type: "in",
            action: "DROP",
            proto: "tcp",
            dport: "22",
            source: "192.0.2.10",
          }),
          "cluster",
        ),
      want: { enable: 0 },
    },
    {
      name: "a new match-all inbound DROP on a node asks first",
      got: () => lockOutRisk("node", [], { kind: "create", rule: DROP_ALL }),
      want: own(0),
    },
    {
      name: "on the cluster too: its rules reach every node",
      got: () =>
        lockOutRisk("cluster", HOST, { kind: "create", rule: DROP_ALL }),
      want: own(0),
    },
    {
      name: "a guest's never does",
      got: () => lockOutRisk("vm", [], { kind: "create", rule: DROP_ALL }),
      want: null,
    },
    {
      name: "one that names a source does not",
      got: () =>
        lockOutRisk("node", [], {
          kind: "create",
          rule: { ...DROP_ALL, source: "192.0.2.10" },
        }),
      want: null,
    },
    {
      name: "moving the DROP above the ACCEPT asks",
      got: () => lockOutRisk("node", HOST, { kind: "move", pos: 1, moveto: 0 }),
      want: own(0),
    },
    {
      name: "unticking the ACCEPT ahead of it asks",
      got: () =>
        lockOutRisk("node", HOST, { kind: "enable", pos: 0, on: false }),
      want: own(1),
    },
    {
      name: "deleting the ACCEPT ahead of it asks",
      got: () => lockOutRisk("cluster", HOST, { kind: "delete", pos: 0 }),
      want: own(0),
    },
    {
      name: "a drop-all on one interface counts: moving it above the ACCEPT asks",
      got: () =>
        lockOutRisk("node", [SSH, { ...DROP, iface: "vmbr0" }], {
          kind: "move",
          pos: 1,
          moveto: 0,
        }),
      want: own(0),
    },
    {
      name: "a security group rule ahead of it shields it: unticking that asks",
      got: () =>
        lockOutRisk(
          "node",
          [
            { pos: 0, type: "group", action: "mgmt", enable: 1, digest: "d" },
            DROP,
          ],
          { kind: "enable", pos: 0, on: false },
        ),
      want: own(1),
    },
    {
      name: "a node's ACCEPT shields the cluster's drop-all behind it: unticking it asks",
      got: () =>
        lockOutRisk("node", [SSH], { kind: "enable", pos: 0, on: false }, [
          { ...DROP, pos: 0 },
        ]),
      want: { pos: 0, cluster: true },
    },
    {
      name: "unticking a DROP ahead of it lets nothing more through, and asks nothing",
      got: () =>
        lockOutRisk("node", [{ ...DROP, pos: 0, source: "192.0.2.66" }, DROP], {
          kind: "enable",
          pos: 0,
          on: false,
        }),
      want: null,
    },
    {
      name: "a comment edit of an old rule keeps the ICMP type it kept in dport",
      got: () =>
        ruleEditDiff(
          OLD_ICMP,
          { ...ruleFormFrom(OLD_ICMP), comment: "web" },
          "cluster",
        ),
      want: { dport: "", "icmp-type": "echo-request", comment: "web" },
    },
    {
      name: "moving down goes in front of the rule after the next",
      got: () => [moveTarget(1, "up"), moveTarget(1, "down")],
      want: [0, 3],
    },
  ])("$name", ({ got, want }) => {
    expect(got()).toEqual(want);
  });
});
