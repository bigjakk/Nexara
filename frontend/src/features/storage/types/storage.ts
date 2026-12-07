import { PVE_FEATURES, PVE_NODE_FEATURES } from "@/lib/pve-version";

export interface StorageContentItem {
  volid: string;
  format: string;
  /** 0 where Proxmox reports none; see approximate_size. */
  size: number;
  ctime: number;
  content: string;
  vmid?: number;
  /** A guest volume's kind (libpve-storage-perl 9.1.17); vm-state is a VM's saved state, not a disk. */
  vtype?: "vm-vol" | "vm-state" | "ct-vol";
  /** A linked clone's base volume. */
  parent?: string;
  /** Proxmox's estimate where it cannot read the size (an inactive qcow2 LV on LVM, 9.1.5). */
  approximate_size?: number;
  used?: number;
  /** A backup's notes, their first line only, and whether pruning skips it. */
  notes?: string;
  protected?: boolean;
  /** A PBS backup's encryption, and its last verification ("ok" or "failed"). */
  encrypted?: boolean;
  verify_state?: string;
  /** The backup key's fingerprint, when PBS names one; and when the last verification started (epoch seconds). */
  encryption_fingerprint?: string;
  verified_at?: number;
}

export interface UploadRequest {
  content: "iso" | "vztmpl";
  file: File;
}

export interface StorageActionResponse {
  upid: string;
  status: string;
}

/** Body for POST /api/v1/clusters/:cid/storage/:sid/oci-pull */
export interface OCIPullRequest {
  reference: string;
  file_name?: string;
}

/** Body for POST /api/v1/clusters/:cid/storage/:sid/download-url */
export interface DownloadURLRequest {
  url: string;
  content: "iso" | "vztmpl" | "import";
  filename: string;
  checksum?: string;
  checksum_algorithm?:
    "md5" | "sha1" | "sha224" | "sha256" | "sha384" | "sha512";
  decompression_algorithm?: "gz" | "lzo" | "zst" | "bz2";
  verify_certificates?: boolean;
}

/** Body for POST /api/v1/clusters/:cid/storage/:sid/appliances */
export interface DownloadApplianceRequest {
  template: string;
}

/** Appliance entry from GET /api/v1/clusters/:cid/appliances */
export interface ApplianceTemplate {
  template: string;
  os: string;
  type: string;
  version: string;
  section: string;
  package: string;
  description: string;
  headline: string;
  info_page?: string;
  source?: string;
  location?: string;
  manage_url?: string;
  sha512sum?: string;
  architecture?: string;
}

export interface DiskResizeRequest {
  disk: string;
  size: string;
}

export interface DiskMoveRequest {
  disk: string;
  storage: string;
  /** Target image format; omit to let the target storage decide. */
  format?: string;
  delete: boolean;
  bwlimit_kib?: number;
}

/** Proxmox storage type identifiers */
export type StorageType =
  | "dir"
  | "nfs"
  | "cifs"
  | "lvm"
  | "lvmthin"
  | "zfspool"
  | "zfs"
  | "iscsi"
  | "nvmeof"
  | "iscsidirect"
  | "rbd"
  | "cephfs"
  | "glusterfs"
  | "btrfs"
  | "pbs";

/** Content types that can be stored */
export type StorageContentType =
  | "images"
  | "rootdir"
  | "iso"
  | "vztmpl"
  | "backup"
  | "snippets"
  | "import"
  | "vm-vol"
  | "vm-state"
  | "ct-vol";

/** The content types the storage dialogs offer, in their order. */
export const STORAGE_CONTENT_OPTIONS: {
  value: StorageContentType;
  label: string;
}[] = [
  { value: "images", label: "Disk images" },
  { value: "rootdir", label: "Container volumes" },
  { value: "iso", label: "ISO images" },
  { value: "vztmpl", label: "CT templates" },
  { value: "backup", label: "Backups" },
  { value: "snippets", label: "Snippets" },
  { value: "import", label: "Import" },
];

/**
 * The volume types of the generic types above, as Proxmox's content selector
 * offers them (Utils.js contentTypes), each beside the generic type it belongs to.
 */
export const STORAGE_VOLUME_TYPE_OPTIONS: {
  value: StorageContentType;
  label: string;
  generic: StorageContentType;
}[] = [
  { value: "vm-vol", label: "VM disk", generic: "images" },
  { value: "vm-state", label: "VM state", generic: "images" },
  { value: "ct-vol", label: "Container volume", generic: "rootdir" },
];

/**
 * Volume types a plugin's content does not include (plugindata of
 * ISCSIPlugin, ISCSIDirectPlugin, NVMeOFPlugin: images and vm-vol, no vm-state);
 * Proxmox refuses a save that names one.
 */
export const STORAGE_TYPE_NO_VOLUME_TYPES: Partial<
  Record<string, StorageContentType[]>
> = {
  iscsi: ["vm-state"],
  iscsidirect: ["vm-state"],
  nvmeof: ["vm-state"],
};

/** The release a content type first came with, for one that is newer than the dialogs' oldest. */
export const STORAGE_CONTENT_SINCE: Partial<
  Record<StorageContentType, string>
> = {
  import: PVE_FEATURES.STORAGE_CONTENT_IMPORT,
};

/** Create storage request body */
export interface CreateStorageRequest {
  storage: string;
  /** A built-in type, or the type of a third-party plugin Proxmox lists. */
  type: string;
  params: Record<string, string>;
  /**
   * For a pbs storage: a PBS server registered under Backup, whose address,
   * port, fingerprint and token the server side fills in.
   */
  pbs_server_id?: string;
}

/** Update storage request body */
export interface UpdateStorageRequest {
  params: Record<string, string>;
  /**
   * Comma-separated settings to clear. Proxmox decides which names it will
   * clear for the storage's type; the API refuses only a setting that params
   * also sets.
   */
  delete?: string;
  /** The digest of the read the change was made from; a stale one is a 409. */
  digest?: string;
}

/** Response to a storage create or update. */
export interface StorageWriteResponse {
  status: string;
  storage: string;
  /**
   * The PBS encryption key Proxmox generated for params.encryption-key =
   * "autogen", present only in the response to that request. Nexara keeps no
   * copy: this is the operator's one chance to save it.
   */
  generated_encryption_key?: string;
}

/** Full storage config from Proxmox (GET /storage/{id}/config) */
export interface StorageConfigResponse {
  /** The section's keys the forms have no field for (read-only), as text. */
  other?: Record<string, string>;
  storage: string;
  type: string;
  content?: string;
  nodes?: string;
  disable?: number;
  shared?: number;
  digest?: string;
  path?: string;
  mkdir?: number;
  is_mountpoint?: string;
  server?: string;
  export?: string;
  options?: string;
  share?: string;
  username?: string;
  domain?: string;
  smbversion?: string;
  password?: string;
  vgname?: string;
  base?: string;
  saferemove?: number;
  thinpool?: string;
  pool?: string;
  blocksize?: string;
  sparse?: number;
  portal?: string;
  target?: string;
  monhost?: string;
  krbd?: number;
  fuse?: number;
  subdir?: string;
  "fs-name"?: string;
  keyring?: string;
  namespace?: string;
  server2?: string;
  volume?: string;
  transport?: string;
  datastore?: string;
  port?: number;
  fingerprint?: string;
  "encryption-key"?: string;
  /** "1" once PBS keeps a copy of the backup key encrypted to a master key (a public key). */
  "master-pubkey"?: string;
  preallocation?: string;
  format?: string;
  maxfiles?: number;
  "prune-backups"?: string;
  "max-protected-backups"?: number;
  "snapshot-as-volume-chain"?: number;
  "managed-multipath"?: number;
  "on-volume-remove"?: string;
}

/** What a picker in Add storage discovers (see useStorageScan). */
export type ScanKind = "nfs" | "cifs" | "lvm" | "lvmthin" | "zfs";

/** One thing a scan found: an export path, share, VG, thin pool or pool. */
export interface ScanOption {
  value: string;
  detail: string;
}

/** Metadata describing a field in the storage form */
export interface StorageFieldDef {
  key: string;
  label: string;
  required?: boolean;
  type?: "text" | "select" | "number" | "password" | "checkbox";
  options?: { value: string; label: string }[];
  placeholder?: string;
  help?: string;
  /**
   * Renders the field as a discovery-backed combobox instead of a plain input.
   * "iscsi" scans the portal named by `scanFrom` for advertised target IQNs,
   * the way the PVE GUI fills its Target dropdown. The other kinds (ScanKind)
   * read the form fields they need by key (SCAN_TARGET_FIELDS). Manual entry
   * stays available for a target that refuses discovery.
   */
  scan?: "iscsi" | ScanKind;
  /** Key of the field whose value drives an iSCSI `scan` (the portal address). */
  scanFrom?: string;
  /**
   * With Monitor hosts empty, the storage is on this cluster's own Ceph, and
   * Add offers its RBD pools ("ceph-pool") or CephFS file systems ("cephfs")
   * to pick from, as the PVE GUI does; text otherwise.
   */
  pick?: "ceph-pool" | "cephfs";
  /**
   * Set at creation only. Proxmox marks the backend-identifying options of some
   * plugins `fixed => 1` and rejects a PUT that carries them, so the edit form
   * shows them read-only rather than offering an edit that cannot succeed.
   * Add still offers them.
   */
  fixed?: boolean;
  /** Fixed once the storage exists: offered on Add, read-only on Edit (a volume chain on dir, nfs and cifs). */
  fixedOnEdit?: boolean;
  /**
   * The first pve-manager version that knows this setting. An older node drops
   * a key it does not know when it rewrites storage.cfg, so the field is hidden
   * only when every node is older, and warns when some are.
   */
  since?: string;
  /** A checkbox that is cleared with `delete` rather than sent as 0. */
  deleteEmpty?: boolean;
  /** The value a ticked checkbox writes (default "1") and an unticked one (default "0"; "" with deleteEmpty). */
  valueOn?: string;
  /** Shown under the field on Edit only. */
  editWarning?: string;
  /** What Add starts the field with, as Proxmox's editor does. */
  defaultValue?: string;
  /** Shown, and required if `required`, only while another field of the form holds one of these values. */
  visibleWhen?: { key: string; in: readonly string[] };
  /** A checkbox that is ticked while the setting is NOT on (Proxmox's "Write cache" for nowritecache). */
  inverted?: boolean;
}

/** A target IQN advertised by an iSCSI portal, from GET /clusters/:id/scan/iscsi */
export interface ISCSITarget {
  target: string;
  portal: string;
}

/**
 * Which content types each storage type supports: each plugin's plugindata
 * (pve-storage src/PVE/Storage/*Plugin.pm), as Proxmox's editors offer them.
 * CephFS holds no guest volumes; a type a plugin does not list is dropped by
 * Proxmox with a warning (Plugin.pm decode_value).
 */
export const STORAGE_TYPE_CONTENT: Record<StorageType, StorageContentType[]> = {
  dir: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  btrfs: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  nfs: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  cifs: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  glusterfs: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets"],
  lvm: ["images", "rootdir"],
  lvmthin: ["images", "rootdir"],
  zfspool: ["images", "rootdir"],
  zfs: ["images"],
  iscsi: ["images"],
  nvmeof: ["images"],
  iscsidirect: ["images"],
  rbd: ["images", "rootdir"],
  cephfs: ["iso", "vztmpl", "backup", "snippets", "import"],
  pbs: ["backup"],
};

/**
 * What Add storage preselects for each type, as Proxmox's editors do
 * (www/manager6/storage/*Edit.js): disk images for a directory, NFS, CIFS or
 * RBD store, guest volumes for BTRFS, LVM, LVM-thin and ZFS, backups for
 * CephFS and PBS.
 */
export const STORAGE_TYPE_DEFAULT_CONTENT: Record<
  StorageType,
  StorageContentType[]
> = {
  dir: ["images"],
  btrfs: ["images", "rootdir"],
  nfs: ["images"],
  cifs: ["images"],
  glusterfs: ["images"],
  lvm: ["images", "rootdir"],
  lvmthin: ["images", "rootdir"],
  zfspool: ["images", "rootdir"],
  zfs: ["images"],
  iscsi: ["images"],
  nvmeof: ["images"],
  iscsidirect: ["images"],
  rbd: ["images"],
  cephfs: ["backup"],
  pbs: ["backup"],
};

/**
 * The types whose content is one choice, whether the volumes behind the target
 * go to guests as disks ("images") or not ("none"), carried by a toggle.
 */
export const STORAGE_DIRECT_CONTENT: Partial<
  Record<StorageType, { label: string; help: string; defaultOn: boolean }>
> = {
  iscsi: {
    defaultOn: true,
    label: "Use LUNs directly",
    help: "Attach the target's LUNs to guests as disks. Turn off to use the target only as a base for LVM on top of it.",
  },
  nvmeof: {
    // NVMeOFEdit.js leaves it unticked: the new storage's content is none.
    defaultOn: false,
    label: "Use namespaces directly",
    help: "Attach the subsystem's namespaces to guests as disks. Turn off to use it only as a base for LVM on top of it.",
  },
};

/** Labels for storage types */
export const STORAGE_TYPE_LABELS: Record<StorageType, string> = {
  dir: "Directory",
  btrfs: "BTRFS",
  nfs: "NFS",
  cifs: "CIFS/SMB",
  glusterfs: "GlusterFS",
  lvm: "LVM",
  lvmthin: "LVM-Thin",
  zfspool: "ZFS",
  zfs: "ZFS over iSCSI",
  iscsi: "iSCSI",
  nvmeof: "NVMe over Fabrics",
  iscsidirect: "iSCSI Direct",
  rbd: "RBD (Ceph)",
  cephfs: "CephFS",
  pbs: "Proxmox Backup Server",
};

/**
 * Storage types whose `images` volumes can be allocated in a chosen format.
 *
 * These are the file-based plugins (raw | qcow2 | vmdk). Block-backed plugins
 * (LVM, LVM-thin, ZFS, RBD, iSCSI) only ever hold raw, and BTRFS is limited to
 * raw/subvol, so a format choice is meaningless — and rejected — for those.
 */
const FORMAT_CHOICE_STORAGE_TYPES = new Set<string>([
  "dir",
  "nfs",
  "cifs",
  "glusterfs",
]);

/**
 * One storage as GET .../nodes/:node_name/storage answers it with format=1:
 * the formats a new volume on it may take (Proxmox's formats, or the older
 * tuple the server decodes the same), absent for a disabled storage.
 */
export interface NodeStorage {
  storage: string;
  type: string;
  content: string;
  enabled: boolean;
  active: boolean;
  shared: boolean;
  total: number;
  used: number;
  avail: number;
  formats?: { supported: string[]; default: string };
  select_existing?: boolean;
}

/** Image formats offered when the target storage is file-based. */
export const DISK_IMAGE_FORMATS = [
  { value: "qcow2", label: "QEMU image format (qcow2)" },
  { value: "raw", label: "Raw disk image (raw)" },
  { value: "vmdk", label: "VMware image format (vmdk)" },
] as const;

/**
 * Whether a disk moved onto this storage type can have its format chosen.
 * Mirrors how Proxmox greys out the Format field in its Move disk dialog.
 */
export function storageSupportsFormatChoice(type: string | undefined): boolean {
  return type !== undefined && FORMAT_CHOICE_STORAGE_TYPES.has(type);
}

/**
 * Whether the forms have a field map for this type. Proxmox also reports types
 * they do not (esxi, zfs over iSCSI, nvmeof, third-party plugins).
 */
export function isFormStorageType(type: string): type is StorageType {
  return Object.hasOwn(STORAGE_TYPE_FIELDS, type);
}

/** Proxmox's Preallocation selector (Base.js): a choice, or the storage's default. */
const PREALLOCATION_FIELD: StorageFieldDef = {
  key: "preallocation",
  label: "Preallocation",
  type: "select",
  options: [
    { value: "", label: "Default" },
    { value: "off", label: "Off" },
    { value: "metadata", label: "Metadata" },
    { value: "falloc", label: "Falloc" },
    { value: "full", label: "Full" },
  ],
};

/**
 * "Allow Snapshots as Volume-Chain" (Base.js volumeChainField). Chosen on Add;
 * afterwards fixed on dir, nfs and cifs, and editable on lvm.
 */
const VOLUME_CHAIN_FIELD: StorageFieldDef = {
  key: "snapshot-as-volume-chain",
  label: "Snapshots as volume chain",
  type: "checkbox",
  help: "Allow Snapshots as Volume-Chain",
  deleteEmpty: true,
  since: PVE_FEATURES.STORAGE_VOLUME_CHAIN,
};

const SHARED_HINT =
  "Enable if the underlying file system is already shared between nodes.";

/** Type-specific fields for each storage type */
export const STORAGE_TYPE_FIELDS: Record<StorageType, StorageFieldDef[]> = {
  dir: [
    {
      key: "path",
      label: "Directory path",
      required: true,
      placeholder: "/mnt/storage",
      fixed: true,
    },
    { key: "mkdir", label: "Create directory", type: "checkbox" },
    { key: "is_mountpoint", label: "Is mountpoint", type: "checkbox" },
    {
      key: "shared",
      label: "Shared",
      type: "checkbox",
      help: SHARED_HINT,
    },
    PREALLOCATION_FIELD,
    { ...VOLUME_CHAIN_FIELD, fixedOnEdit: true },
  ],
  btrfs: [
    {
      key: "path",
      label: "Directory path",
      required: true,
      placeholder: "/mnt/btrfs",
      fixed: true,
    },
    { key: "mkdir", label: "Create directory", type: "checkbox" },
    PREALLOCATION_FIELD,
  ],
  nfs: [
    {
      key: "server",
      label: "Server",
      required: true,
      placeholder: "192.168.1.100",
      fixed: true,
    },
    {
      key: "export",
      label: "Export path",
      required: true,
      placeholder: "/export/share",
      fixed: true,
      scan: "nfs",
    },
    { key: "options", label: "NFS options", placeholder: "vers=4.2" },
    PREALLOCATION_FIELD,
    { ...VOLUME_CHAIN_FIELD, fixedOnEdit: true },
  ],
  cifs: [
    {
      key: "server",
      label: "Server",
      required: true,
      placeholder: "192.168.1.100",
      fixed: true,
    },
    {
      key: "share",
      label: "Share name",
      required: true,
      placeholder: "backups",
      fixed: true,
      scan: "cifs",
    },
    { key: "username", label: "Username", placeholder: "admin" },
    { key: "password", label: "Password", type: "password" },
    { key: "domain", label: "Domain" },
    {
      key: "smbversion",
      label: "SMB version",
      type: "select",
      options: [
        { value: "", label: "Default" },
        { value: "2.0", label: "2.0" },
        { value: "2.1", label: "2.1" },
        { value: "3", label: "3.0" },
        { value: "3.0", label: "3.0 (strict)" },
        { value: "3.11", label: "3.11" },
      ],
    },
    {
      key: "subdir",
      label: "Subdirectory",
      placeholder: "/some/path",
      editWarning:
        "A mounted share keeps its old subdirectory until it is mounted again.",
    },
    PREALLOCATION_FIELD,
    { ...VOLUME_CHAIN_FIELD, fixedOnEdit: true },
  ],
  lvm: [
    {
      key: "vgname",
      label: "Volume group",
      required: true,
      placeholder: "pve",
      fixed: true,
      scan: "lvm",
    },
    { key: "base", label: "Base volume", fixed: true },
    {
      key: "shared",
      label: "Shared",
      type: "checkbox",
      help: "Enable if the LVM is located on a shared LUN.",
    },
    { key: "saferemove", label: "Safe remove", type: "checkbox" },
    {
      key: "on-volume-remove",
      label: "Discard removed volumes",
      type: "checkbox",
      help: "Issue discard (TRIM) requests for logical volumes before removing them.",
      deleteEmpty: true,
      valueOn: "discard=1",
      since: PVE_NODE_FEATURES.STORAGE_ON_VOLUME_REMOVE,
    },
    {
      ...VOLUME_CHAIN_FIELD,
      editWarning:
        "Keep Snapshots as Volume-Chain enabled if qcow2 images exist!",
    },
  ],
  lvmthin: [
    {
      key: "vgname",
      label: "Volume group",
      required: true,
      placeholder: "pve",
      fixed: true,
      scan: "lvm",
    },
    {
      key: "thinpool",
      label: "Thin pool",
      required: true,
      placeholder: "data",
      fixed: true,
      scan: "lvmthin",
    },
  ],
  zfspool: [
    {
      key: "pool",
      label: "ZFS pool",
      required: true,
      placeholder: "rpool/data",
      fixed: true,
      scan: "zfs",
    },
    { key: "blocksize", label: "Block size", placeholder: "8k" },
    { key: "sparse", label: "Sparse volumes", type: "checkbox" },
  ],
  // Both iSCSI plugins declare portal and target `fixed => 1` upstream — they
  // identify the backend, so Proxmox only accepts them at creation.
  iscsi: [
    {
      key: "portal",
      label: "Portal (IP or host)",
      required: true,
      placeholder: "192.168.1.100",
      fixed: true,
    },
    {
      key: "target",
      label: "Target IQN",
      required: true,
      placeholder: "iqn.2024-01.com.example:target",
      scan: "iscsi",
      scanFrom: "portal",
      fixed: true,
    },
    {
      key: "managed-multipath",
      label: "Multipath",
      type: "checkbox",
      help: "Combine the paths of each LUN into one device on every node using the storage. Active volumes and guests keep their single paths until restarted or reactivated.",
      deleteEmpty: true,
      since: PVE_NODE_FEATURES.STORAGE_MANAGED_MULTIPATH,
    },
  ],
  iscsidirect: [
    {
      key: "portal",
      label: "Portal (IP or host)",
      required: true,
      placeholder: "192.168.1.100",
      fixed: true,
    },
    {
      key: "target",
      label: "Target IQN",
      required: true,
      placeholder: "iqn.2024-01.com.example:target",
      scan: "iscsi",
      scanFrom: "portal",
      fixed: true,
    },
  ],
  rbd: [
    {
      key: "monhost",
      label: "Monitor hosts",
      placeholder: "10.0.0.1,10.0.0.2",
    },
    { key: "pool", label: "Ceph pool", placeholder: "rbd", pick: "ceph-pool" },
    { key: "username", label: "Ceph user", placeholder: "admin" },
    { key: "krbd", label: "Use kernel RBD", type: "checkbox" },
    { key: "namespace", label: "Namespace" },
  ],
  cephfs: [
    {
      key: "monhost",
      label: "Monitor hosts",
      placeholder: "10.0.0.1,10.0.0.2",
    },
    {
      key: "path",
      label: "Mount point",
      placeholder: "/mnt/pve/<ID>",
      fixed: true,
    },
    { key: "username", label: "Ceph user", placeholder: "admin" },
    { key: "fuse", label: "Use FUSE", type: "checkbox" },
    { key: "subdir", label: "Subdirectory" },
    { key: "fs-name", label: "FS name", pick: "cephfs" },
  ],
  glusterfs: [
    {
      key: "server",
      label: "Primary server",
      required: true,
      placeholder: "192.168.1.100",
    },
    { key: "server2", label: "Backup server", placeholder: "192.168.1.101" },
    { key: "volume", label: "Volume name", required: true, placeholder: "gv0" },
    {
      key: "transport",
      label: "Transport",
      type: "select",
      options: [
        { value: "", label: "Default (tcp)" },
        { value: "tcp", label: "TCP" },
        { value: "rdma", label: "RDMA" },
        { value: "unix", label: "Unix" },
      ],
    },
  ],
  zfs: [
    {
      key: "portal",
      label: "Portal",
      required: true,
      placeholder: "192.0.2.10",
      fixed: true,
      help: "Proxmox logs in to the portal as root with an SSH key it keeps under /etc/pve/priv/zfs; Nexara cannot place it.",
    },
    { key: "pool", label: "Pool", required: true, fixed: true },
    {
      key: "blocksize",
      label: "Block size",
      required: true,
      fixed: true,
      defaultValue: "4k",
      placeholder: "4k",
    },
    { key: "target", label: "Target", required: true, fixed: true },
    {
      key: "iscsiprovider",
      label: "iSCSI provider",
      required: true,
      fixed: true,
      type: "select",
      defaultValue: "comstar",
      options: [
        { value: "comstar", label: "Comstar" },
        { value: "istgt", label: "istgt" },
        { value: "iet", label: "IET" },
        { value: "LIO", label: "LIO" },
      ],
    },
    {
      key: "comstar_tg",
      label: "Target group",
      visibleWhen: { key: "iscsiprovider", in: ["comstar"] },
    },
    {
      key: "comstar_hg",
      label: "Host group",
      visibleWhen: { key: "iscsiprovider", in: ["comstar"] },
    },
    {
      key: "lio_tpg",
      label: "Target portal group",
      required: true,
      visibleWhen: { key: "iscsiprovider", in: ["LIO"] },
    },
    { key: "sparse", label: "Thin provision", type: "checkbox" },
    {
      key: "nowritecache",
      label: "Write cache",
      type: "checkbox",
      help: "Write cache",
      inverted: true,
      deleteEmpty: true,
      visibleWhen: { key: "iscsiprovider", in: ["comstar", "istgt"] },
    },
    {
      key: "zfs-base-path",
      label: "Base path",
      placeholder: "/dev/zvol",
      help: "Where Proxmox looks for the created block devices; found for you when empty.",
      since: PVE_FEATURES.ZFS_BASE_PATH,
    },
  ],
  nvmeof: [
    {
      key: "subsysnqn",
      label: "Subsystem",
      required: true,
      placeholder: "nqn.2014-08.org.example:subsystem01",
      fixed: true,
    },
    {
      key: "portals",
      label: "Portals",
      required: true,
      placeholder: "192.0.2.20,[2001:db8::20]:4421",
      help: "TCP portals as IPv4 or bracketed IPv6 addresses with an optional port (4420), separated by commas.",
    },
    {
      key: "fast-io-fail-tmo",
      label: "Fail I/O After (s)",
      type: "number",
      placeholder: "120",
      help: "Applies to newly connected paths. -1 disables the timeout.",
    },
  ],
  pbs: [
    {
      key: "server",
      label: "Server",
      required: true,
      placeholder: "pbs.example.com",
      fixed: true,
    },
    { key: "port", label: "Port", type: "number", placeholder: "8007" },
    {
      key: "datastore",
      label: "Datastore",
      required: true,
      placeholder: "main",
      fixed: true,
    },
    {
      key: "namespace",
      label: "Namespace",
      // PVE's own field is free text, empty for the root (PBSEdit.js).
      placeholder: "Root namespace",
      help: "Backups go to this namespace of the datastore.",
    },
    {
      key: "username",
      label: "Username",
      required: true,
      placeholder: "backup@pbs!token",
    },
    {
      key: "password",
      label: "Password or API token",
      required: true,
      type: "password",
    },
    {
      key: "fingerprint",
      label: "TLS fingerprint",
      placeholder: "AA:BB:CC:...",
    },
    // encryption-key is not a field here: the dialogs render the PBS
    // encryption choice themselves (PBSEncryptionField), because storage.cfg
    // holds only the key's fingerprint and an existing key is shown, never
    // edited in place.
  ],
};

/** The Ceph credential field an rbd or cephfs storage shows. */
export interface CephSecretFieldDef {
  label: string;
  /** A keyring runs to several lines; a CephFS secret is one token. */
  multiline: boolean;
  placeholder: string;
  help: string;
}

/**
 * The credential an rbd or cephfs storage takes for an EXTERNAL Ceph cluster
 * — one reached through Monitor hosts rather than this Proxmox cluster's own
 * Ceph.
 *
 * It is the credential's CONTENTS, never a path: Proxmox writes the value
 * itself to /etc/pve/priv/ceph/<storage>.keyring for rbd, or .secret for
 * cephfs (ceph_create_keyfile, pve-storage src/PVE/CephConfig.pm). Which it is
 * differs by plugin: rbd reads a whole keyring file, while CephFS mounts with
 * `secretfile=`, which holds the bare key — so the Proxmox GUI asks for a
 * "Keyring" in RBDEdit.js and a "Secret Key" in CephFSEdit.js, and offers
 * either only when the storage is not the cluster's own Ceph: given none,
 * Proxmox derives it from the local admin keyring, which is right only for the
 * cluster's own Ceph. The GUI also takes it on creation only; the API accepts
 * a replacement on update too (on_update_hook in RBDPlugin.pm and
 * CephFSPlugin.pm), and so does the edit dialog.
 *
 * Never pre-filled: the config read never returns it (Proxmox keeps it under
 * /etc/pve/priv, and newStorageConfigResponse blanks it besides), so an empty
 * field means "leave the stored one alone" and it is sent only when typed.
 */
export const CEPH_SECRET_FIELD: Partial<
  Record<StorageType, CephSecretFieldDef>
> = {
  rbd: {
    label: "Keyring",
    multiline: true,
    placeholder: "[client.admin]\n\tkey = ...",
    help: "The keyring for the Ceph user above, pasted in full — the file's contents, not a path (ceph auth get client.<user> prints it).",
  },
  cephfs: {
    label: "Secret key",
    multiline: false,
    placeholder: "The user's key",
    help: "The Ceph user's secret key itself, not a path to it (ceph auth get-key client.<user> prints it).",
  },
};

/** One setting of a storage plugin's schema (GET .../plugins/storage). */
export interface StoragePluginProperty {
  type: string;
  title?: string;
  description?: string;
  enum?: string[];
  default?: string;
  minimum?: number;
  maximum?: number;
  min_length?: number;
  max_length?: number;
  pattern?: string;
  optional: boolean;
  fixed: boolean;
  /** A value Proxmox hands to the plugin and never stores or returns. */
  sensitive: boolean;
  advanced: boolean;
  hidden: boolean;
}

/** A storage plugin and its metadata, as Proxmox describes it. */
export interface StoragePlugin {
  type: string;
  origin: "builtin" | "custom";
  display_name?: string;
  content: { supported: string[]; default: string[] };
  schema: Record<string, StoragePluginProperty>;
}
