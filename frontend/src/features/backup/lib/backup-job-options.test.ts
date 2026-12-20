import { describe, expect, it } from "vitest";
import type { BackupJob } from "../types/backup";
import {
  backupJobOptionSupport,
  backupJobOtherOptions,
  changedBackupJobOptions,
  checkBackupJobOptions,
  draftFromJob,
  escapeNotesTemplate,
  notesTemplateVariables,
  notesUidFailsSomewhere,
  notificationSummary,
  retentionSummary,
  unescapeNotesTemplate,
  type BackupJobOptionSupport,
  type BackupJobOptionsDraft,
} from "./backup-job-options";

const ALL: BackupJobOptionSupport = {
  notificationMode: true,
  notifyNone: true,
  performance: true,
  fleecing: true,
  changeDetection: true,
  notesUid: true,
  notesUidOlderNode: false,
};

function job(over: Partial<BackupJob> = {}): BackupJob {
  return { id: "backup-1", type: "vzdump", ...over };
}

// The draft a job opens as: Proxmox's "auto" read as the mode it acts as, the
// three property strings taken apart, the notes on their own lines.
describe("draftFromJob", () => {
  it("opens a new job with Proxmox's notes default and nothing else set", () => {
    const draft = draftFromJob(undefined);
    expect(draft.notes).toBe("{{guestname}}");
    expect(draft.notify).toBe("notification-system");
    expect(draft.keep["keep-last"]).toBe("");
  });

  it("reads a stored job back", () => {
    const draft = draftFromJob(
      job({
        mailto: "alice@example.com",
        "prune-backups": { "keep-daily": "7", "keep-last": "0" },
        "notes-template": "{{guestname}}\\nby\\\\hand",
        performance: { "max-workers": "8", "pbs-entries-max": "2000000" },
        fleecing: { enabled: "1", storage: "local-lvm" },
        "repeat-missed": true,
      }),
    );
    expect(draft).toMatchObject({
      notify: "legacy-sendmail", // auto with recipients is sendmail
      keep: { "keep-daily": "7", "keep-last": "" }, // a 0 keeps nothing
      notes: "{{guestname}}\nby\\hand",
      maxWorkers: "8",
      performanceOther: { "pbs-entries-max": "2000000" },
      fleecing: true,
      fleecingStorage: "local-lvm",
      repeatMissed: true,
    });
  });
});

function edited(
  opened: BackupJob | undefined,
  patch: Partial<BackupJobOptionsDraft>,
  support = ALL,
) {
  return changedBackupJobOptions(
    opened,
    { ...draftFromJob(opened), ...patch },
    support,
  );
}

// A save sends what changed and clears what was emptied, nothing else: an
// untouched job, or a cluster too old for an option, never sees its key.
describe("changedBackupJobOptions", () => {
  const stored = job({
    "notification-mode": "legacy-sendmail",
    mailto: "alice@example.com",
    "prune-backups": { "keep-daily": "7" },
    "notes-template": "{{vmid}}",
    performance: { "max-workers": "8", "pbs-entries-max": "2000000" },
    "repeat-missed": true,
  });

  it.each<
    [string, BackupJob | undefined, Partial<BackupJobOptionsDraft>, object]
  >([
    [
      "a new job with defaults",
      undefined,
      {},
      { "notes-template": "{{guestname}}" },
    ],
    [
      "a new job with options",
      undefined,
      {
        notify: "legacy-sendmail",
        mailto: " alice@example.com ",
        mailWhen: "failure",
        keepAll: true,
        bwlimit: "0",
        jobId: "nightly-db",
        notes: "",
      },
      {
        "notification-mode": "legacy-sendmail",
        mailto: "alice@example.com",
        mailnotification: "failure",
        "prune-backups": "keep-all=1",
        bwlimit: 0,
        job_id: "nightly-db",
      },
    ],
    ["an untouched job", stored, {}, {}],
    [
      "options emptied",
      stored,
      {
        keep: { ...draftFromJob(stored).keep, "keep-daily": "" },
        notes: "",
        repeatMissed: false,
      },
      { delete: ["prune-backups", "notes-template", "repeat-missed"] },
    ],
    [
      "IO workers changed, the hidden entries limit kept",
      stored,
      { maxWorkers: "16" },
      { performance: "max-workers=16,pbs-entries-max=2000000" },
    ],
    [
      // auto with no recipients is the notification system, which the dialog
      // did not show: the sendmail mode goes along with the clear.
      "recipients cleared from a job that names no mode",
      job({ mailto: "alice@example.com" }),
      { mailto: "" },
      { "notification-mode": "legacy-sendmail", delete: ["mailto"] },
    ],
    [
      "back to the notification system, recipients left as they are",
      stored,
      { notify: "notification-system" },
      { "notification-mode": "notification-system" },
    ],
  ])("%s", (_name, opened, patch, want) => {
    expect(edited(opened, patch)).toEqual(want);
  });

  it("sends recipients without a mode to a cluster that has no modes", () => {
    const old = job({ mailto: "alice@example.com" });
    expect(
      edited(
        old,
        { mailto: "bob@example.com" },
        { ...ALL, notificationMode: false },
      ),
    ).toEqual({ mailto: "bob@example.com" });
  });
});

// The bounds Proxmox's own job editor holds its fields to.
describe("checkBackupJobOptions", () => {
  const keepLastZero = { ...draftFromJob(undefined).keep, "keep-last": "0" };
  it.each<[Partial<BackupJobOptionsDraft>, boolean, string[]]>([
    [{}, true, []],
    [{ keep: keepLastZero }, true, ["keep"]],
    [{ keepAll: true, keep: keepLastZero }, true, []],
    [{ maxWorkers: "257" }, true, ["maxWorkers"]],
    [{ jobId: "1nightly" }, true, ["jobId"]],
    [{ jobId: "1nightly" }, false, []],
    [{ fleecing: true }, true, ["fleecingStorage"]],
    [{ notes: "x".repeat(513) }, true, ["notes"]],
  ])("%j (create: %s) is refused on %j", (patch, isCreate, want) => {
    const errors = checkBackupJobOptions(
      { ...draftFromJob(undefined), ...patch },
      isCreate,
    );
    expect(Object.keys(errors)).toEqual(want);
  });

  // Its messages come from backup.json: a key that does not resolve shows as the key.
  it("words its messages from the locale", () => {
    const draft = {
      ...draftFromJob(undefined),
      notes: "x".repeat(513),
      jobId: "1nightly",
      fleecing: true,
    };
    expect(checkBackupJobOptions(draft, true)).toEqual({
      notes: "Up to 512 characters.",
      jobId:
        "Start with a letter, then letters, digits, - or _: 2 to 50 characters.",
      fleecingStorage: "Choose the storage fleecing writes to.",
    });
  });
});

it("escapes the notes for the API and back, as Proxmox's GUI does", () => {
  const text = "{{guestname}}\nC:\\backups\\n";
  expect(escapeNotesTemplate(text)).toBe("{{guestname}}\\nC:\\\\backups\\\\n");
  expect(unescapeNotesTemplate(escapeNotesTemplate(text))).toBe(text);
});

// An option the cluster's release lacks is hidden, unless the job holds it.
describe("backupJobOptionSupport", () => {
  const NONE_ABSENT = { notifyNone: false };
  it.each<
    [string, BackupJob | undefined, string[], Partial<BackupJobOptionSupport>]
  >([
    [
      "9.2",
      undefined,
      ["pve-manager/9.2.30/a", "pve-manager/9.2.27/b"],
      { ...ALL, notesUid: false, notesUidOlderNode: true },
    ],
    [
      "9.2",
      undefined,
      ["pve-manager/9.2.30/a", "pve-manager/9.2.26/b"],
      NONE_ABSENT,
    ],
    ["", undefined, [], { ...ALL, ...NONE_ABSENT, notesUid: false }],
    [
      "8.0",
      undefined,
      [],
      {
        notificationMode: false,
        performance: false,
        fleecing: false,
        changeDetection: false,
      },
    ],
    [
      "8.0",
      job({ "notification-mode": "auto" }),
      [],
      { notificationMode: true, fleecing: false },
    ],
    [
      "8.4",
      job({ "notification-mode": "none" }),
      ["pve-manager/8.4.1/a"],
      { notifyNone: true },
    ],
    [
      "8.2",
      undefined,
      [],
      { performance: true, fleecing: true, changeDetection: false },
    ],
  ])("on %j (job %j, nodes %j) offers %j", (version, opened, nodes, want) => {
    expect(backupJobOptionSupport(version, opened, nodes)).toMatchObject(want);
  });

  // {{uid}} is offered where every node fills it in (pve-manager 9.2.33), and
  // notes using it warn when some node is known to be older.
  it.each<[string[], string, boolean, boolean]>([
    [["pve-manager/9.2.33/a"], "{{uid}}", true, false],
    [["pve-manager/9.2.32/a"], "{{uid}}", false, true],
    [["pve-manager/9.3.1/a", "pve-manager/9.2.32/b"], "{{uid}}", false, true],
    [["pve-manager/9.3.1/a", "pve-manager/9.2.32/b"], "{{vmid}}", false, false],
    [["pve-manager/9.3.1/a", ""], "{{uid}}", false, true],
  ])(
    "on nodes %j with notes %j offers uid: %s, warns: %s",
    (nodes, notes, offered, warns) => {
      const support = backupJobOptionSupport("9.2", undefined, nodes);
      expect(notesTemplateVariables(support).includes("uid")).toBe(offered);
      expect(notesUidFailsSomewhere(notes, support)).toBe(warns);
    },
  );
});

describe("summaries", () => {
  it.each<[Partial<BackupJob>, string]>([
    [{}, "Storage default"],
    [{ "prune-backups": { "keep-all": "1" } }, "Keep all"],
    [
      { "prune-backups": { "keep-last": "3", "keep-daily": "7" } },
      "Keep last 3, daily 7",
    ],
  ])("retention of %j reads %j", (over, want) => {
    expect(retentionSummary(job(over))).toBe(want);
  });

  it.each<[Partial<BackupJob>, string]>([
    [{}, "Notification system"],
    [
      { mailto: "alice@example.com", mailnotification: "failure" },
      "Email to alice@example.com, on failure",
    ],
    [{ "notification-mode": "none", mailto: "alice@example.com" }, "None"],
  ])("notifications of %j read %j", (over, want) => {
    expect(notificationSummary(job(over))).toBe(want);
  });

  // Under Proxmox's names, a flag as it writes one; an empty list is none.
  it.each<[Partial<BackupJob>, string[]]>([
    [{}, []],
    [{ "exclude-path": [] }, []],
    [
      {
        "exclude-path": ["/tmp/hz", "/var/log/hz"],
        ionice: 5,
        remove: false,
        stdexcludes: true,
        script: "/usr/local/bin/hook.pl",
      },
      [
        "exclude-path /tmp/hz, /var/log/hz",
        "ionice 5",
        "stdexcludes 1",
        "remove 0",
        "script /usr/local/bin/hook.pl",
      ],
    ],
  ])("other options of %j read %j", (over, want) => {
    expect(backupJobOtherOptions(job(over))).toEqual(want);
  });
});
