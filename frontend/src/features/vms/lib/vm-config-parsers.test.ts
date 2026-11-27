import { describe, it, expect } from "vitest";
import {
  parseKVString,
  buildKVString,
  parseNet,
  buildNet,
  parseAgent,
  buildAgent,
  parseVGA,
  buildVGA,
  parseAudio,
  buildAudio,
  parseBootOrder,
  bootDevices,
  buildBootOrder,
  parseMachine,
  buildMachine,
  compareMachineVersions,
  parseStartup,
  buildStartup,
  parseDisk,
  parseDriveMedia,
  buildCDROM,
  isCloudInitVolume,
  parseCPU,
  buildCPU,
  normalizeCPU,
  DEFAULT_CPU_TYPE,
  hotplugFeatures,
  hotplugValue,
  parseWatchdog,
  buildWatchdog,
  parseSMBIOS,
  buildSMBIOS,
  parseUSB,
  buildUSB,
  isRawUSBPassthrough,
  parsePCI,
  buildPCI,
  parseVirtioFS,
  buildVirtioFS,
  parseRNG,
  buildRNG,
  rngFields,
  rngUnlimited,
  isRootOnlyPCI,
} from "./vm-config-parsers";

describe("parseKVString / buildKVString", () => {
  it("parses empty string", () => {
    expect(parseKVString("").size).toBe(0);
  });

  it("parses key=value pairs", () => {
    const m = parseKVString("bridge=vmbr0,firewall=1");
    expect(m.get("bridge")).toBe("vmbr0");
    expect(m.get("firewall")).toBe("1");
  });

  it("handles bare keys", () => {
    const m = parseKVString("virtio,bridge=vmbr0");
    expect(m.get("virtio")).toBe("");
    expect(m.get("bridge")).toBe("vmbr0");
  });

  it("round-trips correctly", () => {
    const m = new Map<string, string>([
      ["bridge", "vmbr0"],
      ["firewall", "1"],
    ]);
    expect(buildKVString(m)).toBe("bridge=vmbr0,firewall=1");
  });
});

describe("parseNet / buildNet", () => {
  it("parses full net0 string with MAC", () => {
    const raw =
      "virtio=AA:BB:CC:DD:EE:FF,bridge=vmbr0,firewall=1,tag=100,rate=10,mtu=1500,queues=4";
    const parsed = parseNet(raw);
    expect(parsed.model).toBe("virtio");
    expect(parsed.mac).toBe("AA:BB:CC:DD:EE:FF");
    expect(parsed.bridge).toBe("vmbr0");
    expect(parsed.firewall).toBe(true);
    expect(parsed.vlanTag).toBe("100");
    expect(parsed.rateLimit).toBe("10");
    expect(parsed.mtu).toBe("1500");
    expect(parsed.multiqueue).toBe("4");
  });

  it("parses net0 without MAC", () => {
    const parsed = parseNet("e1000,bridge=vmbr1");
    expect(parsed.model).toBe("e1000");
    expect(parsed.mac).toBe("");
    expect(parsed.bridge).toBe("vmbr1");
  });

  it("handles empty string", () => {
    const parsed = parseNet("");
    expect(parsed.model).toBe("virtio");
    expect(parsed.mac).toBe("");
  });

  it("round-trips with MAC", () => {
    const original = "virtio=AA:BB:CC:DD:EE:FF,bridge=vmbr0,firewall=1";
    const parsed = parseNet(original);
    const rebuilt = buildNet(parsed);
    expect(rebuilt).toBe(original);
  });

  it("round-trips without MAC", () => {
    const original = "e1000,bridge=vmbr0";
    const parsed = parseNet(original);
    const rebuilt = buildNet(parsed);
    expect(rebuilt).toBe(original);
  });

  it("builds with only model", () => {
    expect(
      buildNet({
        model: "virtio",
        mac: "",
        bridge: "",
        firewall: false,
        vlanTag: "",
        rateLimit: "",
        mtu: "",
        multiqueue: "",
        linkDown: false,
      }),
    ).toBe("virtio");
  });

  it("builds a new NIC's options in the order it always has", () => {
    expect(
      buildNet({
        model: "e1000",
        mac: "",
        bridge: "vmbr0",
        firewall: true,
        vlanTag: "10",
        rateLimit: "5",
        mtu: "1400",
        multiqueue: "2",
        linkDown: true,
      }),
    ).toBe(
      "e1000,bridge=vmbr0,firewall=1,tag=10,rate=5,mtu=1400,queues=2,link_down=1",
    );
  });

  // Out of print_net's sorted order on purpose, and carrying options the
  // editor has no field for — trunks, and a key newer than this code — so a
  // builder that re-derives the string from its fields, or re-sorts it,
  // cannot reproduce it.
  const STORED =
    "virtio=02:00:00:00:00:01,bridge=vmbr0,queues=4,trunks=10;20;30,mtu=1500,rate=12.5,link_down=1,tag=5,future-opt=abc";

  it("reads every field of a NIC that carries options it has no field for", () => {
    expect(parseNet(STORED)).toEqual({
      model: "virtio",
      mac: "02:00:00:00:00:01",
      bridge: "vmbr0",
      firewall: false,
      vlanTag: "5",
      rateLimit: "12.5",
      mtu: "1500",
      multiqueue: "4",
      linkDown: true,
    });
  });

  it("reads model= and macaddr= spelled out, not macaddr as the model", () => {
    const parsed = parseNet(
      "model=e1000,macaddr=02:00:00:00:00:05,bridge=vmbr0",
    );
    expect(parsed.model).toBe("e1000");
    expect(parsed.mac).toBe("02:00:00:00:00:05");
    expect(parsed.bridge).toBe("vmbr0");
  });

  it.each([
    ["1", true],
    ["on", true],
    ["YES", true],
    ["True", true],
    ["0", false],
    ["off", false],
    ["no", false],
    ["FALSE", false],
  ])(
    "reads a firewall or link_down of %s as %s, as pve-common's parse_boolean does",
    (spelled, want) => {
      expect(parseNet(`virtio,firewall=${spelled}`).firewall).toBe(want);
      expect(parseNet(`virtio,link_down=${spelled}`).linkDown).toBe(want);
    },
  );

  it.each([
    ["out of print_net's order, with trunks and an unknown key", STORED],
    [
      "in print_net's own order",
      "virtio=02:00:00:00:00:02,bridge=vmbr0,firewall=1,link_down=1,mtu=1500,queues=4,rate=12.5,tag=5,trunks=10;20;30",
    ],
    [
      "with booleans spelled on and yes",
      "e1000=02:00:00:00:00:03,bridge=vmbr1,firewall=on,link_down=yes",
    ],
    [
      "with an explicit firewall=0",
      "virtio=02:00:00:00:00:04,bridge=vmbr0,firewall=0",
    ],
    [
      "with model= and macaddr= spelled out",
      "model=e1000,macaddr=02:00:00:00:00:05,bridge=vmbr0",
    ],
    ["with host-tunnel", "virtio=02:00:00:00:00:06,bridge=vmbr0,host-tunnel=1"],
    ["with no bridge", "virtio=02:00:00:00:00:07"],
    [
      "with no model, which Proxmox itself refuses",
      "bridge=vmbr0,macaddr=02:00:00:00:00:08",
    ],
  ])("rebuilds an untouched NIC %s to exactly what is stored", (_name, raw) => {
    expect(buildNet(parseNet(raw), raw)).toBe(raw);
  });

  it("rewrites only the edited option, where it stands", () => {
    expect(buildNet({ ...parseNet(STORED), bridge: "vmbr1" }, STORED)).toBe(
      "virtio=02:00:00:00:00:01,bridge=vmbr1,queues=4,trunks=10;20;30,mtu=1500,rate=12.5,link_down=1,tag=5,future-opt=abc",
    );
  });

  it("removes cleared options and nothing else", () => {
    expect(
      buildNet({ ...parseNet(STORED), vlanTag: "", linkDown: false }, STORED),
    ).toBe(
      "virtio=02:00:00:00:00:01,bridge=vmbr0,queues=4,trunks=10;20;30,mtu=1500,rate=12.5,future-opt=abc",
    );
  });

  it("appends options the NIC did not have", () => {
    const raw = "virtio=02:00:00:00:00:02,bridge=vmbr0,trunks=10";
    expect(
      buildNet({ ...parseNet(raw), firewall: true, mtu: "9000" }, raw),
    ).toBe(
      "virtio=02:00:00:00:00:02,bridge=vmbr0,trunks=10,firewall=1,mtu=9000",
    );
  });

  it("turns an explicit firewall=0 on where it stands", () => {
    const raw = "virtio=02:00:00:00:00:04,firewall=0,bridge=vmbr0";
    expect(buildNet({ ...parseNet(raw), firewall: true }, raw)).toBe(
      "virtio=02:00:00:00:00:04,firewall=1,bridge=vmbr0",
    );
  });

  it.each([
    [
      "the model=MAC shorthand",
      "virtio=02:00:00:00:00:01,bridge=vmbr0",
      "e1000=02:00:00:00:00:01,bridge=vmbr0",
    ],
    [
      "model= and macaddr=",
      "model=virtio,macaddr=02:00:00:00:00:05,bridge=vmbr0",
      "model=e1000,macaddr=02:00:00:00:00:05,bridge=vmbr0",
    ],
    ["a bare model", "bridge=vmbr0,virtio", "bridge=vmbr0,e1000"],
    // A blank segment is not the model: taking it for one would put the new
    // model there and drop the shorthand, and the MAC with it.
    [
      "the shorthand after a blank segment",
      ",virtio=02:00:00:00:00:01,bridge=vmbr0",
      ",e1000=02:00:00:00:00:01,bridge=vmbr0",
    ],
  ])(
    "changes the model written as %s, keeping the MAC and the form",
    (_name, raw, want) => {
      expect(buildNet({ ...parseNet(raw), model: "e1000" }, raw)).toBe(want);
    },
  );

  // A second MAC, as model=MAC beside macaddr=, is a duplicate key to
  // parse_property_string: the model goes in bare.
  it("gives a NIC stored with no model the one picked, leaving its macaddr= alone", () => {
    const raw = "bridge=vmbr0,macaddr=02:00:00:00:00:08";
    expect(buildNet({ ...parseNet(raw), model: "e1000" }, raw)).toBe(
      "e1000,bridge=vmbr0,macaddr=02:00:00:00:00:08",
    );
  });

  // Hand-edited configs can carry them, and Proxmox accepts them.
  it("skips blank segments in a NIC, as parse_property_string does", () => {
    expect(parseNet(",virtio=02:00:00:00:00:01,bridge=vmbr0,")).toEqual({
      model: "virtio",
      mac: "02:00:00:00:00:01",
      bridge: "vmbr0",
      firewall: false,
      vlanTag: "",
      rateLimit: "",
      mtu: "",
      multiqueue: "",
      linkDown: false,
    });
  });

  // The Hardware panel has no control that changes a MAC; these pin the path
  // one would take.
  it.each([
    [
      "rewrites the MAC inside the model=MAC shorthand",
      "virtio=02:00:00:00:00:01,bridge=vmbr0",
      "02:00:00:00:00:09",
      "virtio=02:00:00:00:00:09,bridge=vmbr0",
    ],
    [
      "leaves the model bare when the shorthand's MAC is cleared",
      "virtio=02:00:00:00:00:01,bridge=vmbr0",
      "",
      "virtio,bridge=vmbr0",
    ],
    [
      "rewrites macaddr= where it stands",
      "model=virtio,macaddr=02:00:00:00:00:05,bridge=vmbr0",
      "02:00:00:00:00:09",
      "model=virtio,macaddr=02:00:00:00:00:09,bridge=vmbr0",
    ],
    [
      "removes macaddr= when the MAC is cleared",
      "model=virtio,macaddr=02:00:00:00:00:05,bridge=vmbr0",
      "",
      "model=virtio,bridge=vmbr0",
    ],
    [
      "adds macaddr= beside a bare model",
      "virtio,bridge=vmbr0",
      "02:00:00:00:00:09",
      "virtio,bridge=vmbr0,macaddr=02:00:00:00:00:09",
    ],
  ])("%s", (_name, raw, mac, want) => {
    expect(buildNet({ ...parseNet(raw), mac }, raw)).toBe(want);
  });
});

describe("parseAgent / buildAgent", () => {
  const off = {
    enabled: false,
    fstrimClonedDisks: false,
    freezeFs: true,
    syncTimeOnResume: false,
    type: "",
  };
  // enabled is $agent_fmt's default_key, so a bare segment is enabled, beside
  // other options too; a value with none of it is enabled=0. freeze-fs is on
  // unless set off, under its own name or either alias.
  it.each([
    ["", off],
    ["0", off],
    ["1", { ...off, enabled: true }],
    [
      "1,fstrim_cloned_disks=1",
      { ...off, enabled: true, fstrimClonedDisks: true },
    ],
    [
      "enabled=on,fstrim_cloned_disks=yes,type=isa",
      { ...off, enabled: true, fstrimClonedDisks: true, type: "isa" },
    ],
    ["fstrim_cloned_disks=1", { ...off, fstrimClonedDisks: true }],
    ["1,freeze-fs=0", { ...off, enabled: true, freezeFs: false }],
    ["1,freeze-fs-on-backup=0", { ...off, enabled: true, freezeFs: false }],
    [
      "1,sync-time-on-resume=1",
      { ...off, enabled: true, syncTimeOnResume: true },
    ],
  ])("reads %j", (raw, want) => {
    expect(parseAgent(raw)).toEqual(want);
  });

  const STORED = "1,fstrim_cloned_disks=1,freeze-fs-on-backup=0,type=isa";

  it.each(["", STORED, "1,guest-fsfreeze=1"])(
    "rebuilds an untouched agent %j to exactly what is stored",
    (raw) => {
      expect(buildAgent(parseAgent(raw), raw)).toBe(raw);
    },
  );

  it.each([
    [
      "turns it off where it stands, keeping the rest",
      STORED,
      { enabled: false },
      "freeze-fs",
      "0,fstrim_cloned_disks=1,freeze-fs-on-backup=0,type=isa",
    ],
    [
      "clears fstrim and nothing else",
      STORED,
      { fstrimClonedDisks: false },
      "freeze-fs",
      "1,freeze-fs-on-backup=0,type=isa",
    ],
    [
      "keeps the enabled= spelling",
      "enabled=0,type=isa",
      { enabled: true, fstrimClonedDisks: true },
      "freeze-fs",
      "enabled=1,type=isa,fstrim_cloned_disks=1",
    ],
    [
      "writes a new agent as it always has",
      "",
      { enabled: true, fstrimClonedDisks: true },
      "freeze-fs",
      "enabled=1,fstrim_cloned_disks=1",
    ],
    // Proxmox's editor writes freeze-fs only when off, and drops it when on.
    [
      "turns freeze-fs back on by removing it, under whichever name",
      STORED,
      { freezeFs: true },
      "freeze-fs",
      "1,fstrim_cloned_disks=1,type=isa",
    ],
    [
      "turns freeze-fs off under its name on a node that has it",
      "1",
      { freezeFs: false },
      "freeze-fs",
      "1,freeze-fs=0",
    ],
    [
      "turns freeze-fs off under the older name every node reads",
      "1",
      { freezeFs: false },
      "freeze-fs-on-backup",
      "1,freeze-fs-on-backup=0",
    ],
    [
      "turns freeze-fs off where an alias stands",
      "1,guest-fsfreeze=1,type=isa",
      { freezeFs: false },
      "freeze-fs",
      "1,guest-fsfreeze=0,type=isa",
    ],
    [
      "writes sync-time-on-resume only when on",
      "1",
      { syncTimeOnResume: true },
      "freeze-fs",
      "1,sync-time-on-resume=1",
    ],
    [
      "drops sync-time-on-resume when off",
      "1,sync-time-on-resume=1,type=isa",
      { syncTimeOnResume: false },
      "freeze-fs",
      "1,type=isa",
    ],
    [
      "drops the type for Default",
      STORED,
      { type: "" },
      "freeze-fs",
      "1,fstrim_cloned_disks=1,freeze-fs-on-backup=0",
    ],
    ["sets the type", "1", { type: "isa" }, "freeze-fs", "1,type=isa"],
  ])("%s", (_name, raw, edit, freezeFsKey, want) => {
    expect(buildAgent({ ...parseAgent(raw), ...edit }, raw, freezeFsKey)).toBe(
      want,
    );
  });
});

describe("parseVGA / buildVGA", () => {
  // No vga line is no type: Proxmox's default, which is not always std. A
  // value may name none, spell it type=, or carry blank segments, which
  // parse_property_string skips.
  it.each([
    ["std", { type: "std", memory: "", clipboard: "" }],
    ["qxl,memory=64", { type: "qxl", memory: "64", clipboard: "" }],
    ["", { type: "", memory: "", clipboard: "" }],
    ["memory=32", { type: "", memory: "32", clipboard: "" }],
    ["type=qxl,memory=64", { type: "qxl", memory: "64", clipboard: "" }],
    [",qxl,memory=64,", { type: "qxl", memory: "64", clipboard: "" }],
    ["std,clipboard=vnc", { type: "std", memory: "", clipboard: "vnc" }],
  ])("reads %j", (raw, want) => {
    expect(parseVGA(raw)).toEqual(want);
  });

  it("builds simple type", () => {
    expect(buildVGA({ type: "virtio", memory: "", clipboard: "" })).toBe(
      "virtio",
    );
  });

  it("builds type with memory", () => {
    expect(buildVGA({ type: "qxl", memory: "64", clipboard: "" })).toBe(
      "qxl,memory=64",
    );
  });

  it.each([
    "",
    "std",
    "qxl,memory=64",
    "std,clipboard=vnc",
    "memory=32",
    "type=virtio",
    "qxl2",
  ])("rebuilds an untouched vga %j to exactly what is stored", (raw) => {
    expect(buildVGA(parseVGA(raw), raw)).toBe(raw);
  });

  it.each([
    [
      "keeps clipboard when the type changes",
      "std,clipboard=vnc",
      "qxl",
      "",
      "qxl,clipboard=vnc",
    ],
    ["sets a type where there was no vga line", "", "qxl", "", "qxl"],
    [
      "drops the clipboard on a switch to a serial terminal",
      "std,clipboard=vnc",
      "serial0",
      "",
      "serial0",
    ],
    ["puts a new type first", "memory=32", "std", "32", "std,memory=32"],
    ["removes the line when set back to the default", "qxl", "", "", ""],
    [
      "keeps the rest when set back to the default",
      "qxl,memory=64",
      "",
      "64",
      "memory=64",
    ],
    [
      "keeps the type= spelling",
      "type=std,memory=16",
      "qxl",
      "16",
      "type=qxl,memory=16",
    ],
    [
      "changes memory where it stands",
      "qxl,memory=64,clipboard=vnc",
      "qxl",
      "128",
      "qxl,memory=128,clipboard=vnc",
    ],
    // Not "qxl,memory=": Proxmox refuses a key with no value ("missing key in
    // comma-separated list property").
    ["removes memory when it is cleared", "qxl,memory=64", "qxl", "", "qxl"],
    // A blank segment is not the type, as it is not a NIC's model.
    [
      "changes the type after a blank segment",
      ",std,memory=16",
      "qxl",
      "16",
      ",qxl,memory=16",
    ],
  ])("%s", (_name, raw, type, memory, want) => {
    expect(buildVGA({ ...parseVGA(raw), type, memory }, raw)).toBe(want);
  });

  it.each([
    [
      "sets the VNC clipboard",
      "std,memory=16",
      "vnc",
      "std,memory=16,clipboard=vnc",
    ],
    [
      "drops it for Default",
      "std,clipboard=vnc,memory=16",
      "",
      "std,memory=16",
    ],
  ])("%s", (_name, raw, clipboard, want) => {
    expect(buildVGA({ ...parseVGA(raw), clipboard }, raw)).toBe(want);
  });
});

describe("parseAudio / buildAudio", () => {
  it.each([
    "device=ich9-intel-hda,driver=spice",
    "device=ich9-intel-hda,driver=none",
    "device=AC97",
    "driver=spice,device=intel-hda",
  ])("rebuilds an untouched audio0 %j to exactly what is stored", (raw) => {
    expect(buildAudio(parseAudio(raw), raw)).toBe(raw);
  });

  it("keeps the driver when the device changes", () => {
    const raw = "device=ich9-intel-hda,driver=none";
    expect(buildAudio({ ...parseAudio(raw), device: "AC97" }, raw)).toBe(
      "device=AC97,driver=none",
    );
  });

  it("removes audio0 when the device is cleared", () => {
    const raw = "device=AC97,driver=none";
    expect(buildAudio({ ...parseAudio(raw), device: "" }, raw)).toBe("");
  });

  it("builds a new device with its driver spelled out, as it always has", () => {
    expect(buildAudio({ device: "AC97", driver: "spice" })).toBe(
      "device=AC97,driver=spice",
    );
  });

  // The Hardware panel has no driver control; these pin the path one would
  // take.
  it.each([
    [
      "rewrites the driver where it stands",
      "driver=spice,device=AC97",
      "none",
      "driver=none,device=AC97",
    ],
    [
      "adds a driver the value did not spell out",
      "device=AC97",
      "none",
      "device=AC97,driver=none",
    ],
    [
      "removes the driver when it is cleared",
      "driver=none,device=AC97",
      "",
      "device=AC97",
    ],
  ])("%s", (_name, raw, driver, want) => {
    expect(buildAudio({ ...parseAudio(raw), driver }, raw)).toBe(want);
  });
});

describe("parseBootOrder / buildBootOrder", () => {
  it.each([
    ["order=scsi0;ide2;net0", ["scsi0", "ide2", "net0"]],
    ["", []],
    // $boot_fmt's default_key is the deprecated legacy=[acdn]{1,4}, not a
    // device, and device_bootorder boots by it even beside an order.
    ["cdn", []],
    ["legacy=dc", []],
    ["cdn,order=scsi0", []],
  ])("reads %j as the order %j", (raw, want) => {
    expect(parseBootOrder(raw)).toEqual(want);
  });

  it("builds boot order", () => {
    expect(buildBootOrder(["scsi0", "ide2"])).toBe("order=scsi0;ide2");
  });

  it("builds empty", () => {
    expect(buildBootOrder([])).toBe("");
  });
});

// device_bootorder and bootorder_from_legacy (src/PVE/QemuServer.pm): a
// legacy value, or no boot line, ranks CD-ROMs by d, the bootdisk by c and
// NICs by n, in the letters' order; a cloud-init drive is not a CD-ROM here.
describe("bootDevices", () => {
  const vm = {
    ide0: "store01:vm-101-cloudinit,media=cdrom",
    ide2: "store01:iso/install.iso,media=cdrom",
    scsi0: "store01:vm-101-disk-0,size=32G",
    scsi1: "store01:vm-101-disk-1,size=16G",
    net0: "virtio=02:00:00:00:00:01,bridge=vmbr0",
    net1: "virtio=02:00:00:00:00:02,bridge=vmbr0",
    bootdisk: "scsi1",
  };
  it.each([
    [undefined, ["scsi1", "ide2", "net0", "net1"], "cdn"],
    ["dcn", ["ide2", "scsi1", "net0", "net1"], "dcn"],
    ["legacy=n", ["net0", "net1"], "n"],
    ["a", [], "a"],
    ["cdn,order=scsi0", ["scsi1", "ide2", "net0", "net1"], "cdn"],
    ["order=scsi0;net1", ["scsi0", "net1"], null],
  ])("reads boot %j as %j (legacy %j)", (boot, devices, legacy) => {
    expect(bootDevices(boot === undefined ? vm : { ...vm, boot })).toEqual({
      devices,
      legacy,
    });
  });

  it("boots no disk by c without a bootdisk", () => {
    expect(
      bootDevices({ ...vm, bootdisk: undefined, boot: "c" }).devices,
    ).toEqual([]);
  });
});

describe("parseStartup / buildStartup", () => {
  // pve-startup-order takes the order bare too, and parts in any order.
  it.each([
    ["order=1,up=30,down=60", { order: "1", up: "30", down: "60" }],
    ["1,up=30", { order: "1", up: "30", down: "" }],
    ["up=30,order=2", { order: "2", up: "30", down: "" }],
    ["", { order: "", up: "", down: "" }],
  ])("reads %j", (raw, want) => {
    expect(parseStartup(raw)).toEqual(want);
  });

  it.each(["", "1,up=30", "down=5,order=2,up=30"])(
    "rebuilds an untouched startup %j to exactly what is stored",
    (raw) => {
      expect(buildStartup(parseStartup(raw), raw)).toBe(raw);
    },
  );

  it.each([
    [
      "keeps a bare order when a delay changes",
      "1,up=30",
      { up: "45" },
      "1,up=45",
    ],
    [
      "keeps the bare form of a changed order",
      "1,up=30",
      { order: "4" },
      "4,up=30",
    ],
    [
      "keeps the order= form where it stands",
      "up=30,order=2",
      { order: "3" },
      "up=30,order=3",
    ],
    ["puts an order added first", "up=30", { order: "1" }, "order=1,up=30"],
    ["drops a delay cleared", "1,up=30", { up: "" }, "1"],
    [
      "writes a new startup as it always has",
      "",
      { order: "1", up: "30", down: "60" },
      "order=1,up=30,down=60",
    ],
  ])("%s", (_name, raw, edit, want) => {
    expect(buildStartup({ ...parseStartup(raw), ...edit }, raw)).toBe(want);
  });
});

describe("parseMachine / buildMachine", () => {
  // type is $machine_fmt's optional default_key: a value can name none.
  it.each([
    ["", { type: "", viommu: "" }],
    [
      "pc-q35-9.2+pve1,viommu=intel",
      { type: "pc-q35-9.2+pve1", viommu: "intel" },
    ],
    ["type=q35,viommu=virtio", { type: "q35", viommu: "virtio" }],
    ["viommu=virtio", { type: "", viommu: "virtio" }],
  ])("reads %j", (raw, want) => {
    expect(parseMachine(raw)).toEqual(want);
  });

  it.each([
    [
      "keeps viommu= and the rest when the type changes",
      "pc-q35-9.2+pve1,viommu=intel,aw-bits=48",
      "q35",
      "q35,viommu=intel,aw-bits=48",
    ],
    [
      "keeps the type= spelling",
      "type=q35,viommu=virtio",
      "pc",
      "type=pc,viommu=virtio",
    ],
    [
      "puts a type first in a value naming none",
      "viommu=virtio",
      "q35",
      "q35,viommu=virtio",
    ],
    ["writes a type where there was no machine line", "", "q35", "q35"],
    // Proxmox refuses an Intel vIOMMU beside a type without q35, and
    // aw-bits beside no vIOMMU; a virtio one runs on any type.
    [
      "drops an Intel vIOMMU and its aw-bits for a type without q35",
      "q35,viommu=intel,aw-bits=48",
      "pc",
      "pc",
    ],
    [
      "keeps a virtio vIOMMU for any type",
      "q35,viommu=virtio,aw-bits=48",
      "pc",
      "pc,viommu=virtio,aw-bits=48",
    ],
    // q35 anywhere in the type, as Proxmox matches it: the versioned types
    // the machine select lists first are q35 types too.
    [
      "keeps an Intel vIOMMU for a versioned q35 type",
      "q35,viommu=intel,aw-bits=48",
      "pc-q35-9.2+pve1",
      "pc-q35-9.2+pve1,viommu=intel,aw-bits=48",
    ],
    [
      "rebuilds the same type to exactly what is stored",
      "q35,enable-s3=1",
      "q35",
      "q35,enable-s3=1",
    ],
  ])("%s", (_name, raw, type, want) => {
    expect(buildMachine(type, raw)).toBe(want);
  });

  // Proxmox's Machine editor sets the vIOMMU; Default (None) drops it with
  // its aw-bits, and an Intel one needs q35.
  it.each([
    ["sets a vIOMMU", "q35", "q35", "virtio", "q35,viommu=virtio"],
    ["on a value naming no type", "", "", "virtio", "viommu=virtio"],
    [
      "drops it and its aw-bits for Default",
      "q35,viommu=intel,aw-bits=48,enable-s3=1",
      "q35",
      "",
      "q35,enable-s3=1",
    ],
    ["refuses an Intel one beside i440fx", "pc", "pc", "intel", "pc"],
    // An Intel vIOMMU takes 39 or 48 bits only (Machine.pm :144-147).
    [
      "drops an aw-bits an Intel one refuses",
      "q35,viommu=virtio,aw-bits=50",
      "q35",
      "intel",
      "q35,viommu=intel",
    ],
    [
      "keeps an aw-bits an Intel one takes",
      "q35,viommu=virtio,aw-bits=48",
      "q35",
      "intel",
      "q35,viommu=intel,aw-bits=48",
    ],
  ])("%s", (_name, raw, type, viommu, want) => {
    expect(buildMachine(type, raw, viommu)).toBe(want);
  });

  // The machine selects sorted ids as text, so 9.2+pve1 came first and was
  // recommended over 11.0+pve2. Proxmox's machine_version_cmp: major, minor,
  // then +pve revision, a missing part 0.
  it.each([
    ["pc-q35-11.0+pve2", "pc-q35-10.0+pve1"],
    ["pc-q35-10.0+pve1", "pc-q35-9.2+pve1"],
    ["pc-q35-11.0+pve2", "pc-q35-11.0+pve1"],
    ["pc-i440fx-10.1", "pc-i440fx-10.0+pve1"],
  ])("orders %s above %s", (newer, older) => {
    expect(compareMachineVersions(newer, older)).toBeGreaterThan(0);
    expect(compareMachineVersions(older, newer)).toBeLessThan(0);
  });
});

describe("parseDisk", () => {
  it("parses full disk string", () => {
    const d = parseDisk(
      "local-lvm:vm-100-disk-0,size=32G,format=qcow2,cache=none,discard=on,ssd=1,iothread=1",
    );
    expect(d.storage).toBe("local-lvm");
    expect(d.volume).toBe("local-lvm:vm-100-disk-0");
    expect(d.size).toBe("32G");
    expect(d.format).toBe("qcow2");
    expect(d.cache).toBe("none");
    expect(d.discard).toBe(true);
    expect(d.ssd).toBe(true);
    expect(d.iothread).toBe(true);
  });

  // ssd and iothread are booleans, which Proxmox reads as 1, on, yes or true
  // and 0, off, no or false, in any case (pve-common's parse_boolean).
  it.each([
    ["ssd=on,iothread=yes", true],
    ["ssd=TRUE,iothread=1", true],
    ["ssd=off,iothread=no", false],
    ["ssd=0,iothread=false", false],
  ])("reads %s as %s", (flags, on) => {
    const d = parseDisk(`store01:vm-100-disk-0,size=32G,${flags}`);
    expect([d.ssd, d.iothread]).toEqual([on, on]);
  });

  it("derives the format from the volume extension when format= is absent", () => {
    // How Proxmox actually writes file-based disks — the extension is the only
    // record of the image format.
    expect(parseDisk("nas:121/vm-121-disk-0.qcow2,size=81G").format).toBe(
      "qcow2",
    );
    expect(parseDisk("local:100/vm-100-disk-0.raw,size=32G").format).toBe(
      "raw",
    );
    expect(parseDisk("nfs:100/vm-100-disk-1.vmdk,size=10G").format).toBe(
      "vmdk",
    );
  });

  it("reports no format for block-backed volumes", () => {
    // LVM/ZFS/RBD volumes have no extension and are raw by definition.
    expect(parseDisk("local-lvm:vm-100-disk-0,size=32G").format).toBe("");
    expect(parseDisk("test:vm-121-disk-0,size=81G").format).toBe("");
  });

  it("lets an explicit format= win over the extension", () => {
    expect(
      parseDisk("local:100/vm-100-disk-0.raw,format=qcow2,size=32G").format,
    ).toBe("qcow2");
  });

  it("parses minimal disk string", () => {
    const d = parseDisk("local-lvm:vm-100-disk-0,size=10G");
    expect(d.storage).toBe("local-lvm");
    expect(d.size).toBe("10G");
    expect(d.discard).toBe(false);
  });

  it("handles empty string", () => {
    const d = parseDisk("");
    expect(d.storage).toBe("");
  });

  it("parses cdrom entry", () => {
    const d = parseDisk("none,media=cdrom");
    expect(d.volume).toBe("none");
    expect(d.storage).toBe("");
  });
});

describe("parseDriveMedia / buildCDROM", () => {
  // file is the drive format's default_key, and volume an alias of it.
  it.each([
    [
      "store01:iso/install.iso,media=cdrom,size=600M",
      "store01:iso/install.iso",
      true,
    ],
    ["none,media=cdrom", "none", true],
    [
      "volume=store01:iso/install.iso,media=cdrom",
      "store01:iso/install.iso",
      true,
    ],
    ["store01:vm-101-disk-0,size=32G", "store01:vm-101-disk-0", false],
    ["store01:vm-101-disk-0,media=disk", "store01:vm-101-disk-0", false],
  ])("reads %j as %j, cdrom %s", (raw, file, cdrom) => {
    expect(parseDriveMedia(raw)).toEqual({ file, cdrom });
  });

  it.each([
    [
      "puts a new ISO in place of the stored volume, keeping the drive's options",
      "store01:iso/install.iso,media=cdrom,size=600M,aio=native",
      "store02:iso/other.iso",
      "store02:iso/other.iso,media=cdrom,size=600M,aio=native",
    ],
    [
      "keeps the volume= spelling when the media is taken out",
      "volume=store01:iso/install.iso,media=cdrom",
      "none",
      "volume=none,media=cdrom",
    ],
    [
      "rebuilds the same volume to exactly what is stored",
      "media=cdrom,store01:iso/install.iso",
      "store01:iso/install.iso",
      "media=cdrom,store01:iso/install.iso",
    ],
    ["builds a new drive", "", "none", "none,media=cdrom"],
  ])("%s", (_name, raw, file, want) => {
    expect(buildCDROM(file, raw)).toBe(want);
  });

  // The volume create_disks allocates for one, on a block or a file storage.
  it.each([
    ["store01:vm-101-cloudinit", true],
    ["store02:101/vm-101-cloudinit.qcow2", true],
    ["store01:iso/cloudinit.iso", false],
    ["store01:vm-101-disk-0", false],
  ])("reads %j as a cloud-init volume: %s", (file, want) => {
    expect(isCloudInitVolume(file)).toBe(want);
  });
});

describe("parseCPU / buildCPU", () => {
  it("parses a bare model", () => {
    const c = parseCPU("host");
    expect(c.model).toBe("host");
    expect(c.flags).toEqual({});
    expect(c.extra.size).toBe(0);
  });

  it("parses the cputype= form to the same shape as the bare form", () => {
    expect(parseCPU("cputype=host").model).toBe("host");
  });

  it("parses +/- flags", () => {
    const c = parseCPU("host,flags=+nested-virt;-pcid;+aes");
    expect(c.flags).toEqual({ "nested-virt": "on", pcid: "off", aes: "on" });
  });

  it("keeps options it has no UI for", () => {
    const c = parseCPU("host,flags=+aes,hidden=1,phys-bits=host");
    expect(c.extra.get("hidden")).toBe("1");
    expect(c.extra.get("phys-bits")).toBe("host");
  });

  it("treats an empty field as no model", () => {
    expect(parseCPU("").model).toBe("");
    expect(buildCPU(parseCPU(""))).toBe("");
  });

  it("round-trips a model with flags and extras without dropping either", () => {
    const raw = "host,flags=+aes;+nested-virt,hidden=1";
    expect(buildCPU(parseCPU(raw))).toBe(raw);
  });

  it("emits flags in a stable order so an untouched config is not dirty", () => {
    const a = buildCPU(parseCPU("host,flags=+nested-virt;+aes"));
    const b = buildCPU(parseCPU("host,flags=+aes;+nested-virt"));
    expect(a).toBe(b);
  });

  it("changing the model preserves the flags (the drop bug)", () => {
    const c = parseCPU("x86-64-v2-AES,flags=+nested-virt");
    c.model = "host";
    expect(buildCPU(c)).toBe("host,flags=+nested-virt");
  });

  it("a VM with no cpu line runs kvm64, so a flag edit keeps that model", () => {
    expect(normalizeCPU("")).toBe("kvm64");
    expect(
      buildCPU({
        ...parseCPU(""),
        model: DEFAULT_CPU_TYPE,
        flags: { pcid: "on" },
      }),
    ).toBe("kvm64,flags=+pcid");
    expect(normalizeCPU("host,flags=+aes")).toBe("host,flags=+aes");
  });

  it("drops the flags= segment entirely when no flag is set", () => {
    const c = parseCPU("host,flags=+aes");
    c.flags = {};
    expect(buildCPU(c)).toBe("host");
  });
});

describe("parseWatchdog / buildWatchdog", () => {
  it("treats an empty field as no watchdog device", () => {
    expect(parseWatchdog("")).toEqual({ model: "", action: "" });
    expect(buildWatchdog({ model: "", action: "" })).toBe("");
  });

  it("parses the bare default_key model form", () => {
    expect(parseWatchdog("i6300esb")).toEqual({
      model: "i6300esb",
      action: "",
    });
  });

  it("parses model and action", () => {
    expect(parseWatchdog("model=i6300esb,action=reset")).toEqual({
      model: "i6300esb",
      action: "reset",
    });
  });

  it("treats a model-less watchdog as PVE's default device, not as none", () => {
    // `watchdog: action=reset` is legal — PVE's model is optional and
    // defaults to i6300esb. Reporting model "" would claim the VM has no
    // watchdog and leave the action stranded behind a disabled control.
    expect(parseWatchdog("action=reset")).toEqual({
      model: "i6300esb",
      action: "reset",
    });
  });

  it("normalises a model-less watchdog to the same string on both sides", () => {
    // The panel compares buildWatchdog(state) against
    // buildWatchdog(parseWatchdog(original)), so normalising must not make an
    // untouched VM look dirty.
    const raw = "action=reset";
    const normalized = buildWatchdog(parseWatchdog(raw));
    expect(normalized).toBe("model=i6300esb,action=reset");
    expect(buildWatchdog(parseWatchdog(normalized))).toBe(normalized);
  });

  it("normalises the bare form to model= on build", () => {
    expect(buildWatchdog(parseWatchdog("i6300esb"))).toBe("model=i6300esb");
  });

  it("drops the action when none is set", () => {
    expect(buildWatchdog({ model: "ib700", action: "" })).toBe("model=ib700");
  });

  it("removes the device when the model is cleared, even with an action", () => {
    expect(buildWatchdog({ model: "", action: "reset" })).toBe("");
  });
});

describe("parseSMBIOS / buildSMBIOS", () => {
  it("treats an empty field as empty values", () => {
    const p = parseSMBIOS("");
    expect(p.uuid).toBe("");
    expect(p.values.manufacturer).toBe("");
    expect(buildSMBIOS(p)).toBe("");
  });

  it("decodes text fields only when base64=1 is set", () => {
    // "RGVsbA==" is "Dell"
    const encoded = parseSMBIOS("manufacturer=RGVsbA==,base64=1");
    expect(encoded.values.manufacturer).toBe("Dell");
  });

  it("leaves plain values alone when base64 is absent", () => {
    // Without the flag this is literal text that merely looks like base64 —
    // decoding it would turn a real manufacturer name into mojibake.
    const plain = parseSMBIOS("manufacturer=Dell");
    expect(plain.values.manufacturer).toBe("Dell");
  });

  it("keeps the uuid unencoded", () => {
    const u = "00000000-0000-4000-8000-000000000001";
    const p = parseSMBIOS(`uuid=${u},base64=1`);
    expect(p.uuid).toBe(u);
    expect(buildSMBIOS(p)).toBe(`uuid=${u}`);
  });

  it("always encodes text on write and flags it", () => {
    const p = parseSMBIOS("");
    p.values.manufacturer = "Dell";
    expect(buildSMBIOS(p)).toBe("manufacturer=RGVsbA==,base64=1");
  });

  it("encodes values Proxmox's plain grammar could not carry", () => {
    const p = parseSMBIOS("");
    p.values.product = "PowerEdge R740, Gen 2";
    const built = buildSMBIOS(p);
    expect(built).toContain("base64=1");
    // The comma must survive inside the encoded value, not split the string.
    expect(parseSMBIOS(built).values.product).toBe("PowerEdge R740, Gen 2");
  });

  it("round-trips non-ASCII text", () => {
    const p = parseSMBIOS("");
    p.values.family = "Bäckerei";
    expect(parseSMBIOS(buildSMBIOS(p)).values.family).toBe("Bäckerei");
  });

  it("omits base64=1 when only a uuid is set", () => {
    const p = parseSMBIOS("");
    p.uuid = "00000000-0000-4000-8000-000000000001";
    expect(buildSMBIOS(p)).not.toContain("base64");
  });
});

describe("parseUSB / buildUSB", () => {
  it("reads each form qemu-server's $usb_fmt allows", () => {
    expect(parseUSB("host=1-2,usb3=1")).toEqual({
      host: "1-2",
      mapping: "",
      usb3: true,
      spice: false,
    });
    // host is the default_key: `qm set --usb0 1234:5678` stores it bare.
    expect(parseUSB("1234:5678")).toEqual({
      host: "1234:5678",
      mapping: "",
      usb3: false,
      spice: false,
    });
    expect(parseUSB("mapping=usbdev01,usb3=1")).toEqual({
      host: "",
      mapping: "usbdev01",
      usb3: true,
      spice: false,
    });
    // spice in any case, bare or as host=, keeping its usb3.
    for (const raw of ["spice", "SPICE,usb3=1", "host=Spice"]) {
      expect(parseUSB(raw).spice).toBe(true);
      expect(parseUSB(raw).host).toBe("");
    }
    expect(parseUSB("spice,usb3=1").usb3).toBe(true);
    // usb3 is a pve boolean: on/yes/true count too.
    expect(parseUSB("host=1-2,usb3=on").usb3).toBe(true);
    expect(parseUSB("host=1-2,usb3=0").usb3).toBe(false);
    expect(parseUSB("")).toEqual({
      host: "",
      mapping: "",
      usb3: false,
      spice: false,
    });
  });

  it("writes spice, then a mapping, then a host, with usb3 after", () => {
    expect(
      buildUSB({ host: "", mapping: "usbdev01", usb3: true, spice: false }),
    ).toBe("mapping=usbdev01,usb3=1");
    expect(buildUSB({ host: "", mapping: "", usb3: true, spice: true })).toBe(
      "spice,usb3=1",
    );
    expect(buildUSB({ host: "", mapping: "", usb3: false, spice: true })).toBe(
      "spice",
    );
    expect(
      buildUSB({ host: "1-2", mapping: "", usb3: false, spice: false }),
    ).toBe("host=1-2");
    for (const raw of ["mapping=usbdev01,usb3=1", "spice,usb3=1", "host=1-2"]) {
      expect(buildUSB(parseUSB(raw))).toBe(raw);
    }
  });

  it("names the raw passthroughs only root@pam may change", () => {
    expect(isRawUSBPassthrough(parseUSB("host=1-2"))).toBe(true);
    expect(isRawUSBPassthrough(parseUSB("1234:5678,usb3=1"))).toBe(true);
    expect(isRawUSBPassthrough(parseUSB("mapping=usbdev01"))).toBe(false);
    expect(isRawUSBPassthrough(parseUSB("spice"))).toBe(false);
    expect(isRawUSBPassthrough(parseUSB(""))).toBe(false);
  });
});

// 09.12: dirid and source are their formats' default keys, so a bare
// segment holds them (Proxmox's editor writes the dirid bare); an empty RNG
// Limit is max_bytes=0, which is no limit at all.
describe("parseVirtioFS, parseRNG and their builds on the stored value", () => {
  it.each([
    [
      "a bare dirid is read, and kept bare by an edit",
      () => {
        const stored = "share01,expose-acl=1";
        expect(parseVirtioFS(stored)).toMatchObject({
          dirid: "share01",
          acl: true,
          cache: "",
        });
        return buildVirtioFS(
          { ...parseVirtioFS(stored), cache: "metadata" },
          stored,
        );
      },
      "share01,expose-acl=1,cache=metadata",
    ],
    [
      "a bare source is read, and an emptied limit writes max_bytes=0",
      () => {
        const stored = "/dev/hwrng,max_bytes=2048";
        expect(parseRNG(stored).source).toBe("/dev/hwrng");
        return buildRNG({ ...rngFields(stored), limit: "" }, stored);
      },
      "/dev/hwrng,max_bytes=0",
    ],
    [
      "max_bytes=0 reads as no limit and rebuilds as stored",
      () => {
        const stored = "source=/dev/urandom,max_bytes=0";
        expect(rngUnlimited(parseRNG(stored))).toBe(true);
        expect(rngFields(stored).limit).toBe("");
        return buildRNG(rngFields(stored), stored);
      },
      "source=/dev/urandom,max_bytes=0",
    ],
  ])("%s", (_name, build, want) => {
    expect(build()).toBe(want);
  });
});

describe("parsePCI / buildPCI", () => {
  const none = {
    host: "",
    mapping: "",
    pcie: false,
    rombar: true,
    xvga: false,
    mdev: "",
    romfile: "",
    vendorId: "",
    deviceId: "",
    subVendorId: "",
    subDeviceId: "",
  };

  it("reads a host, bare or as host=, and its options", () => {
    // host is the default_key: `qm set --hostpci0 01:00.0` stores it bare.
    expect(parsePCI("0000:01:00.0,pcie=1,x-vga=1,rombar=0")).toEqual({
      ...none,
      host: "0000:01:00.0",
      pcie: true,
      xvga: true,
      rombar: false,
    });
    expect(parsePCI("host=01:00,mdev=nvidia-63")).toEqual({
      ...none,
      host: "01:00",
      mdev: "nvidia-63",
    });
  });

  it("reads a mapping, a ROM file, and booleans in every form Proxmox writes", () => {
    expect(parsePCI("mapping=gpu01,pcie=on,x-vga=yes,romfile=vbios.bin")).toEqual({
      ...none,
      mapping: "gpu01",
      pcie: true,
      xvga: true,
      romfile: "vbios.bin",
    });
    expect(parsePCI("")).toEqual(none);
  });

  it("writes the mapping in place of any host, and never a ROM file", () => {
    expect(
      buildPCI({ ...none, host: "0000:01:00.0", mapping: "gpu01", pcie: true, romfile: "vbios.bin" }),
    ).toBe("mapping=gpu01,pcie=1");
    expect(buildPCI({ ...none, host: "0000:01:00.0", rombar: false, xvga: true })).toBe(
      "0000:01:00.0,rombar=0,x-vga=1",
    );
    expect(buildPCI({ ...none, mapping: "gpu01", mdev: "nvidia-63" })).toBe(
      "mapping=gpu01,mdev=nvidia-63",
    );
  });

  it("skips a blank part, as Proxmox does, and reads rombar in every form", () => {
    // Proxmox stores "0000:01:00.0," verbatim and reads the host from it.
    expect(parsePCI("0000:01:00.0,").host).toBe("0000:01:00.0");
    expect(isRootOnlyPCI(parsePCI("0000:01:00.0,"))).toBe(true);
    expect(parsePCI("mapping=gpu01,rombar=off").rombar).toBe(false);
    expect(parsePCI("mapping=gpu01,rombar=on").rombar).toBe(true);
    expect(parseUSB("host=1-2,").host).toBe("1-2");
    expect(parseUSB("1234:5678,").host).toBe("1234:5678");
  });

  it("names what only root@pam may change or remove", () => {
    expect(isRootOnlyPCI(parsePCI("0000:01:00.0"))).toBe(true);
    expect(isRootOnlyPCI(parsePCI("mapping=gpu01"))).toBe(false);
    expect(isRootOnlyPCI(parsePCI("mapping=gpu01,romfile=vbios.bin"))).toBe(true);
    // qemu-server refuses to store both, but check_hostpci_perm reads host
    // first: beside a mapping, a host still makes it root@pam's.
    expect(isRootOnlyPCI(parsePCI("0000:01:00.0,mapping=gpu01"))).toBe(true);
    expect(isRootOnlyPCI(parsePCI(""))).toBe(false);
  });
});

describe("hotplugFeatures / hotplugValue", () => {
  it.each([
    { stored: "", ticked: ["network", "disk", "usb"], out: null },
    { stored: "1", ticked: ["network", "disk", "usb"], out: null },
    { stored: "0", ticked: [], out: null },
    {
      stored: "",
      ticked: ["network", "disk", "usb", "memory"],
      out: "network,disk,usb,memory",
    },
    {
      stored: "1",
      ticked: ["usb", "network", "disk", "cpu"],
      out: "network,disk,usb,cpu",
    },
    { stored: "0", ticked: ["memory"], out: "memory" },
    {
      stored: "network,cloudinit",
      ticked: ["network", "cloudinit", "cpu"],
      out: "network,cpu,cloudinit",
    },
    { stored: "network,disk", ticked: [], out: "0" },
    { stored: "network,disk", ticked: ["disk", "network"], out: null },
  ])(
    "stored '$stored', ticked $ticked sends $out",
    ({ stored, ticked, out }) => {
      expect(hotplugValue(ticked, stored)).toBe(out);
    },
  );

  it("reads absent, 1 and 0 as Proxmox does and keeps unknown features", () => {
    expect(hotplugFeatures("")).toEqual(["network", "disk", "usb"]);
    expect(hotplugFeatures("1")).toEqual(["network", "disk", "usb"]);
    expect(hotplugFeatures("0")).toEqual([]);
    expect(hotplugFeatures("disk,cloudinit")).toEqual(["disk", "cloudinit"]);
  });
});
