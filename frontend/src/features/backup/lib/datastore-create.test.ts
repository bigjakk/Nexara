import { describe, expect, it } from "vitest";
import {
  buildDatastoreCreate,
  datastoreFormReady,
  pathProblem,
  validDatastoreName,
  type DatastoreCreateForm,
} from "./datastore-create";
import { keepAllDraft } from "./retention";

const FORM: DatastoreCreateForm = {
  type: "local",
  name: "datastore01",
  path: "/mnt/datastore/datastore01",
  device: "",
  s3Client: "",
  bucket: "",
  comment: "",
  gcSchedule: "daily",
  pruneSchedule: "",
  retention: { ...keepAllDraft(), keepAll: false },
  reuse: false,
  overwriteInUse: false,
};

describe("buildDatastoreCreate", () => {
  it.each<[string, Partial<DatastoreCreateForm>, object]>([
    [
      "local: the name, the path, the schedule and the notification mode",
      {},
      {
        name: "datastore01",
        path: "/mnt/datastore/datastore01",
        "gc-schedule": "daily",
        "notification-mode": "notification-system",
      },
    ],
    [
      "removable: the device UUID and the relative path",
      {
        type: "removable",
        path: "backups",
        device: "00000000-0000-0000-0000-000000000001",
      },
      {
        name: "datastore01",
        path: "backups",
        "backing-device": "00000000-0000-0000-0000-000000000001",
        "gc-schedule": "daily",
        "notification-mode": "notification-system",
      },
    ],
    [
      "S3: the backend property string, reuse and the in-use marker",
      {
        type: "s3",
        s3Client: "endpoint01",
        bucket: "bucket01",
        reuse: true,
        overwriteInUse: true,
        pruneSchedule: "daily",
        retention: {
          keepAll: false,
          keep: {
            ...FORM.retention.keep,
            "keep-last": "3",
          },
        },
      },
      {
        name: "datastore01",
        path: "/mnt/datastore/datastore01",
        backend: "type=s3,client=endpoint01,bucket=bucket01",
        "gc-schedule": "daily",
        "prune-schedule": "daily",
        "keep-last": 3,
        "reuse-datastore": true,
        "overwrite-in-use": true,
        "notification-mode": "notification-system",
      },
    ],
  ])("%s", (_name, change, want) => {
    expect(
      buildDatastoreCreate({ ...FORM, ...change }, { notificationMode: true }),
    ).toEqual(want);
  });

  it("leaves the notification mode out for a server that has none", () => {
    expect(
      buildDatastoreCreate(FORM, { notificationMode: false }),
    ).not.toHaveProperty("notification-mode");
  });
});

describe("what PBS's editor refuses", () => {
  it.each([
    ["local", "", "required"],
    ["local", "/", "root"],
    ["local", "mnt/store", "relative"],
    ["local", "/mnt/store", ""],
    ["removable", "/mnt/store", "absolute"],
    ["removable", "backups", ""],
    ["removable", "../backups", "unclean"],
    ["local", "/..", "unclean"],
    ["local", "/mnt/../mnt/datastore/store01", "unclean"],
    ["local", "/mnt/datastore/store01/", "unclean"],
    ["local", "/etc/pbs/store", "system"],
    ["local", "/etcetera/store", ""],
    ["s3", "/mnt", "topLevel"],
    ["s3", "/mnt/cache01", ""],
    ["s3", "/var/lib/cache01", "system"],
    ["s3", "/var/run/cache01", "system"],
    ["s3", "/home/alice/cache", "system"],
    ["local", "/var/run/sshd", "system"],
  ] as const)("%s path %j is %j", (type, path, want) => {
    expect(pathProblem(type, path)).toBe(want);
  });

  it("holds the name to PBS's rule and a type to its fields", () => {
    expect(validDatastoreName("ab")).toBe(false);
    expect(validDatastoreName("datastore01")).toBe(true);
    expect(datastoreFormReady(FORM)).toBe(true);
    expect(datastoreFormReady({ ...FORM, type: "s3" })).toBe(false);
    expect(
      datastoreFormReady({
        ...FORM,
        retention: {
          keepAll: false,
          keep: { ...FORM.retention.keep, "keep-daily": "0" },
        },
      }),
    ).toBe(false);
  });
});
