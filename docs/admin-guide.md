# Administration Guide

This guide covers day-to-day administration of Nexara: managing clusters, users, security, backups, alerts, and more.

Nexara carries this guide and the [Installation Guide](installation.md): **Docs** in the navigation rail opens them as the running version shipped them, and the **?** beside a page's title opens the section about that page.

## Table of Contents

- [Dashboard](#dashboard)
- [Cluster Management](#cluster-management)
- [Infrastructure Health](#infrastructure-health)
- [Topology Map](#topology-map)
- [Guests](#guests)
- [Consoles](#consoles)
- [Migration](#migration)
- [Folders and Favorites](#folders-and-favorites)
- [Node Management](#node-management)
- [Node Options](#node-options)
- [Memory Modules](#memory-modules)
- [Metric History and Pressure](#metric-history-and-pressure)
- [Block Jobs](#block-jobs)
- [Pools, Replication and Cluster Options](#pools-replication-and-cluster-options)
- [Your Account](#your-account)
- [User Management](#user-management)
- [RBAC Setup](#rbac-setup)
- [Proxmox Access Control](#proxmox-access-control)
- [Authentication Providers](#authentication-providers)
- [Self-service portal](#self-service-portal)
- [DRS Configuration](#drs-configuration)
- [High Availability](#high-availability)
- [Storage Management](#storage-management)
- [Ceph](#ceph)
- [Networking](#networking)
- [Certificates (ACME)](#certificates-acme)
- [Device Passthrough](#device-passthrough)
- [VM Imports](#vm-imports)
- [Backup Management](#backup-management)
- [Veeam Backup & Replication](#veeam-backup--replication)
- [Snapshots](#snapshots)
- [Power (UPS monitoring)](#power-ups-monitoring)
- [Windows Guest Tools](#windows-guest-tools)
- [Alert Configuration](#alert-configuration)
- [CVE Scanning](#cve-scanning)
- [Rolling Updates](#rolling-updates)
- [Scheduled Tasks](#scheduled-tasks)
- [Tasks & Audit Log](#tasks--audit-log)
- [Reports](#reports)
- [Mobile & PWA](#mobile--pwa)
- [UI Tips](#ui-tips)
- [Branding & Theming](#branding--theming)
- [Trusted CA Certificates](#trusted-ca-certificates)
- [Logs & Support Bundle](#logs--support-bundle)
- [Security & Deployment Settings](#security--deployment-settings)

---

## Dashboard

The dashboard is the landing page. It needs no permission of its own: each widget shows what your grants on each cluster let you read.

- **Controls.** The **Layout** menu of presets, **Customize** (on screens at least 768 px wide; widgets move and resize only where the dashboard has its full 12 columns, from about 1000 px of dashboard width), the time range (**Live**, **1h**, **6h**, **24h**, **7d**, which applies to the charts and is not saved), the refresh rate (5, 10, 30 or 60 seconds, remembered per browser) and **Add cluster**.
- **Default layout.** **Needs attention**, the open health issues (above every layout, only while there are some); **Fleet**, a row per cluster with its load, which opens to its nodes' load and a cell per guest (a lone cluster starts open, several start closed, and each stays as you leave it in this browser; a closed row names its busiest node once one reaches 75% CPU or memory); for each cluster the **CPU usage**, **Memory usage**, **Disk I/O** and **Network in** charts and **Live load**; and **Top consumers**, the top 10 per cluster. **All clusters** and **Clusters**, the old stat and cluster cards, are in **Add widget**.
- **Customize.** **Add widget**, drag a widget by its bar, resize it by its corner, remove it with its ✕, or **Reset to default**. **Fleet** is as tall as what is open in it, so only its width changes, by its side. **Lock** saves; leaving the page before that loses the changes. **UPS status** appears only if you add it, and needs a global `view:ups`.
- **Presets.** In the **Layout** menu, pick a preset (**Default** resets), or **Save current as preset**; a name already in use is overwritten. Picking a preset and **Reset to default** replace the layout at once, without asking.

Layouts and presets are stored per user on the server, so they follow you between browsers. A saved layout does not gain new widgets on its own, such as **Fleet** or the charts of a cluster added later: a **New widgets** panel offers them once, with **Add to my layout** and **Dismiss**, and a reset brings them too. A layout or preset saved with the **Clusters** card at 4 rows, its height before v1.18.0, opens with it at the new 5, once; a height you give it after that stays.

---

## Cluster Management

### Adding a Cluster

1. Click **Add cluster**: with no cluster yet, the one on the Dashboard; after that, the one in the Dashboard's header, or the **+** beside **Datacenter** in the inventory tree's **Hosts** view. It is offered only to a holder of `manage:cluster` across the whole install, which the server requires
2. Fill in the **Cluster name** and the **API URL** (e.g., `https://pve.example.com:8006`) and click **Connect**. Nexara probes the endpoint's certificate:
   - a certificate from a public CA, or [one you imported](#trusted-ca-certificates), is confirmed as **Trusted certificate** and you continue. It is not pinned, so a renewed one needs nothing from you
   - any other certificate, such as the self-signed one Proxmox makes, or one that does not list the host in the URL, shows its **SHA-256 fingerprint**; verify it against the Proxmox host, then tick *I have verified this fingerprint and trust this certificate*
3. Choose how Nexara gets its credential:

   **Create a token for me** (the default tab). Supply a privileged Proxmox login once — typically `root@pam` and its password; a **One-time code** field appears only if Proxmox asks for one: the current code from the account's authenticator app, or `recovery:` followed by one of its recovery keys, which the login uses up as Proxmox's own login does, even when the onboarding fails after it. Hardware keys (WebAuthn/U2F) cannot be used there; add such a cluster with **I have a token**. Nexara logs in, creates a dedicated `nexara@pve` user, grants it an ACL, mints an API token and verifies it works before saving anything. It retries the verification to ride out ACL replication across the cluster.

   A datacenter **API Token Policy** (Proxmox VE 9.2.31) is followed: when it requires privilege separation, the token is separated and granted `Administrator` on `/` as well; when it requires an expiry, the token gets one, and the summary says when. The health pill warns from 14 days before a cluster's token expires, a pasted token's too when it may read its own entry (User.Modify, which Administrator includes).

   The password is used for that single request: it is never persisted, never logged and never written to the audit log. Only the minted token's ciphertext is stored, and the dialog's summary reports object names only — never the secret. The `pve` realm is deliberate: a PVE-realm account has no shell, no home directory and no `/etc/passwd` entry, so it cannot be used to log into a node. You can override the **Token name** (`nexara`) if you have a naming convention; the created user id (`nexara@pve`) is overridable only through the API's `bootstrap.user_id` field, not the dialog.

   Over plain HTTP the dialog warns before accepting a password — it belongs to a privileged human account that is very likely reused elsewhere. It warns rather than hides the option, because a lab reached over a trusted LAN is a legitimate setup.

   **I have a token.** Supply the **API token ID** (e.g. `root@pam!nexara`) and **API token secret** you created in the Proxmox UI.

4. Click **Create token and add**, which ends on a summary of what it created, or **Add cluster**

If the API URL resolves to a private address, Nexara warns before connecting — confirm to proceed. That is a guard against pointing the server at something on its own network by accident, not a block.

The collector starts syncing inventory (nodes, VMs, containers, storage) and metrics immediately.

### Editing a Cluster

Open the cluster's **⋯** menu in the inventory tree's **Hosts** view, or right-click it there, and choose **Edit** (or click **Edit** on the cluster's page) to update the name, API URL, or token. **Edit** needs `manage:cluster` and **Delete** `delete:cluster`, and each is offered only with its permission.

**Changing the API URL, or pinning a different certificate or none, requires re-entering the token secret.** A stored credential is only ever sent to the address and certificate it was saved for — leaving the secret blank while moving the address would deliver it to whatever the new URL points at, and a new pin to whoever holds that certificate. A refused address change is audited. **Verify certificate** (below) re-pins without it, after checking the new certificate against what the cluster reports. A PBS server's **Edit** follows the same rule.

**To stop pinning a cluster** whose certificate a trusted CA vouches for, choose **Re-fetch certificate** in **Edit**, enter the token secret and save. For a PBS server, clear **TLS fingerprint** in its **Edit**.

Changing the address also **clears the cluster's stored SSH credential and every pinned host key**, because node addresses are learned from the cluster API and those secrets were entrusted to machines the cluster is leaving. Nexara warns first, naming what will be lost; the credential cannot be recovered afterwards.

### Removing a Cluster

From the same **⋯** menu choose **Delete**, or **Delete cluster** under the cluster page's **More actions** (**⋯**), and type the cluster's name. It is refused while a rolling update runs on the cluster; one that has ended but not yet released what it held leaves that on the Proxmox cluster (see [Ceph Clusters](#ceph-clusters)). This removes the cluster from Nexara but does **not** affect the actual Proxmox cluster, unless you tick **Also delete the Proxmox user and API token Nexara created for this cluster**, which is offered only with `manage:cluster` across the whole install. Everything else scoped to the cluster goes with it and does not come back if you add it again: DRS rules and settings, alert rules scoped to it with their alerts, maintenance windows, scheduled tasks, report schedules and runs, rolling-update jobs, CVE scans and schedules, migration jobs, folders, guest tools and virtio-win settings, and favorites. The audit entries recorded against it are kept, labelled with the cluster's name followed by `(removed)`. Earlier releases deleted them with the cluster. Like entries that belong to no cluster, they are shown only to someone who can view the audit log across all clusters. Role assignments scoped to the removed cluster are removed with it, so a user who held one loses it and it leaves their role list (a global role is not affected). The removal itself is recorded among them, with how many role assignments went with the cluster. A cluster you add again is a new cluster, and its entries do not join the old ones.

Removing a cluster leaves its audit entries untouched, so it takes no longer for having many.

### The Cluster Page

Click a cluster in the inventory tree. Its tabs are **Overview**, **VMs**, **Storage**, **Backup**, **Ceph**, **Configure**, **History** and **Log**. **Log** is the cluster log, Proxmox's clog (`manage:node`, as Proxmox asks `Sys.Syslog` on `/` for all of it; it holds sign-in failures): what the nodes report to the whole cluster, newest first, with errors marked; Proxmox shows every entry only to a token with `Sys.Syslog` on `/`, and otherwise just the token's own. **Configure** lists the cluster's settings beside the one open (a drop-down on a narrow screen), in four groups: **Options**, **Resource pools**, **Resource mappings**, **Custom CPU models**, **Guest tools**, **Metric servers** and **Notifications**; **High availability**, **DRS** and **Replication**; **Networks** and **Firewall**; **Access control** and **Certificates**. It opens on the setting last shown, **Options** at first. Each is covered in its own section below. **Custom CPU models** (Proxmox VE 9.1.15 or newer on every node) lists the CPU types a VM can use as `custom-<name>`, built on a base model with CPU flags, a Hyper-V vendor, Hide Hypervisor and Physical Address Bits; deleting one does not check the VMs that use it, and they will not start until a model of that name exists again.

The header shows the cluster's state, Proxmox VE version, guest count and API URL, and on Proxmox VE 9.3 its **Cluster ID**, the random identifier Proxmox gives every cluster and standalone node, as Proxmox's Health view shows it.

**Subscription** in the header sums the nodes' subscriptions as Proxmox's Datacenter summary does: **No subscription** when any node has none, **Mixed subscriptions** when they are on different levels, else their level (Community, Basic, Standard or Premium). Offline nodes, and nodes whose subscription Nexara has not read yet, are left out. The Nodes panel's **Support** column gives each node's level, `-` for none.

### When the Node Behind the API URL Is Down

When a request cannot connect to the cluster's API URL at all — the connection is refused, there is no route, the name does not resolve, or nothing answers the connect within 10 seconds, as with a node that is powered off — or when the cluster is not pinned and no trusted CA vouches for the certificate there, Nexara stops using that address for a minute and sends the cluster's next requests to another node: the first that is online and has a certificate fingerprint on record, pinned to that fingerprint. That fingerprint is the one the cluster reports for the node at each sync, not one you confirmed: a member's new certificate is trusted for failover from the next sync after its upload, and only the API URL's own pin waits for **Verify certificate** ([When a Node's Certificate Changes](#when-a-nodes-certificate-changes)). The request that found the address gone still fails, at once or after those 10 seconds; the ones after it go through. A request whose own time limit is shorter than 10 seconds and runs out while connecting is not counted. A node Nexara switched to that cannot be reached either is passed over the same way. After the minute, the choice follows the node states the collector has recorded, which by then show a rebooting node offline. An answer of any kind, an error status or a certificate that does not match its pin, is not treated as the node being down. Nothing changes when the API URL is a VIP, a load balancer, a host name or anything other than a node's address on port 8006, or when no other node has a fingerprint on record. The collector does the same on its own, and audits it as `cluster_endpoint_failover`.

### When a Node's Certificate Changes

Nexara pins a self-signed certificate's fingerprint, and a Proxmox upgrade can regenerate the certificate. Live calls to that address then fail the TLS handshake while the collector fails over to another node, so inventory and metrics keep flowing and the only symptom is tabs that render empty or answer 502. The health pill says **TLS certificate changed**, and the cluster's page shows a banner.

A cluster that is not pinned, as a [trusted CA](#trusted-ca-certificates) vouches for its certificate, needs nothing when the certificate is renewed. When no trusted CA vouches for it any more (it expired, the CA was removed, or the node went back to its self-signed one), the pill says **TLS certificate not trusted** and the banner says why. Import the CA or give the node a good certificate, and the warning goes by itself. To accept the certificate as it is, **Verify certificate** pins it, as below, when the API URL names a node's address on port 8006; otherwise use **Edit manually** → **Re-fetch certificate**. Meanwhile, live calls go through another node if the API URL names a node's address on port 8006, and fail if it is a host name.

**Verify certificate** (`manage:cluster`) checks the certificate two ways: a live handshake, and what the cluster itself reports for that node, read over a connection pinned to a fingerprint already trusted. It re-pins only when they agree, and the change is audited as `tls_fingerprint_verified`. When they disagree it refuses: investigate first, since a mismatch is what an interception looks like, then use **Edit manually** → **Re-fetch certificate**, with the token secret entered again.

**After you upload or delete a node's certificate**, whether Nexara's pin breaks depends on the API URL (a cluster that is not pinned is affected only when no trusted CA issued the new certificate). If it names that node's address on port 8006, live calls fail until you verify. If it is a host name, a proxy or a load balancer, or the node's address is not yet known, Nexara cannot tell and warns anyway. If it names another member's address, the pin holds. Either way, the collector reads the member's new fingerprint on its next sync, and failover then trusts it without an operator, so live calls may continue through that member. A pinned cluster with a single node, or whose API URL is a host name, shows no banner: use **Edit cluster** → **Re-fetch certificate**.

The check applies only when the API URL names a node on port 8006. A VIP, a load balancer or a proxy in front of the node is not compared, since the cluster reports nothing about the certificate that endpoint serves.

### API Token Requirements

A token Nexara minted itself already holds everything it needs — onboarding grants its user the `Administrator` role on `/`, and a privilege-separated token the same — so this section only applies to tokens you create by hand. The cluster row records which route its token came from, so you can tell later which clusters Nexara onboarded itself.

For full functionality, the token needs `Administrator` on `/`: grant the role to the token's user and create the token with privilege separation off (`--privsep 0`, or **Privilege Separation** unchecked), as in [Creating a Proxmox API Token](installation.md#creating-a-proxmox-api-token). A privilege-separated token holds only what both it and its user are granted, so it would need the grant twice. For read-only monitoring, `PVEAuditor` is sufficient, except for [Proxmox VE's own backups](#proxmox-ve-backups), which it cannot see.

`PVEAdmin` covers most of what Nexara does, but it lacks seven privileges that `Administrator` has — `Sys.Modify`, `Sys.PowerMgmt`, `Sys.Incoming`, `Sys.AccessNetwork`, `Realm.Allocate`, `Permissions.Modify` and `Mapping.Modify` — and whatever needs one of them either fails or, where Nexara treats the step as optional, is skipped: node power actions need `Sys.PowerMgmt`, saving a node's [options](#node-options) needs `Sys.Modify` on `/`, creating a USB or PCI mapping for [device passthrough](#device-passthrough) needs `Mapping.Modify`, a rolling update cannot pause Proxmox VE 9.2's native CRS auto-rebalance without `Sys.Modify` on `/` and drains with it still on, node maintenance on Proxmox VE 9.2.33 or later needs `Sys.Modify` on `/` unless the cluster has [SSH credentials](#prerequisites), creating or changing a backup job needs `Sys.Modify` on `/`, and some backup jobs cannot be run on demand (see [Backup Jobs](#backup-jobs)).

**Grant the role on `/` itself**, not only on `/nodes`, `/vms` or `/storage`. Proxmox answers some cluster-wide reads only to a holder of `Sys.Audit` on `/` — HA status, the HA resource, group and rule listings, and the backup job definitions among them — and Nexara will not act without HA state:

- **DRS** skips the evaluation rather than plan migrations it cannot check against HA maintenance, node pins and anti-affinity rules, and tries again at its next interval.
- **Node evacuation** is refused whenever Nexara has to choose the target nodes. Naming an explicit target still works, because Nexara does not score that choice.
- **A rolling update that drains guests** fails before it migrates any of them, because it cannot tell which HA rules would fight the drain or where HA lets each guest go. An in-place update drains nothing and is unaffected.

A grant that stops at `/nodes` therefore blocks every DRS evaluation, every evacuation that leaves the targets to Nexara, and every rolling update that drains guests.

Once a cluster is connected, the cluster's **Configure** → **Access control** manages Proxmox's own users, tokens, groups, roles and ACLs from Nexara — see [Proxmox Access Control](#proxmox-access-control).

---

## Infrastructure Health

Nexara aggregates health across everything it manages, server-side, and surfaces it as a health pill in the top bar. Click the pill to see every current issue with its reason; the dashboard's **Needs attention** lists the same issues.

### What It Checks

| Issue | Severity |
|-------|----------|
| Node offline / fenced | error |
| Failed disk (S.M.A.R.T.) | error |
| Storage inactive | warning |
| Storage near-full | warning from 85%, error at ≥ 95% |
| Node root filesystem near-full | warning from 85%, error at ≥ 95% |
| Failed tasks | warning |
| HA resource errors | error |
| Quorum lost | error |
| Guest I/O errors | error |
| Replication failures | error |
| Ceph health checks | mirrors Ceph's own severity |
| [TLS certificate changed](#when-a-nodes-certificate-changes) | error |
| UPS on battery, low battery, overloaded, unreachable, or with a battery to replace — for holders of a global `view:ups` ([Power](#power-ups-monitoring)) | warning; error for low battery and overload |
| A node a UPS powers that has no `upsmon` ([Not protected](#shutdown-protection)) | warning; error while that UPS is on battery |

### Dismissing and Muting

- **Dismiss** hides one specific current issue. It stays hidden until the underlying condition resolves; if the same problem comes back later, it reappears.
- **Mute** suppresses an entire issue type everywhere until you click **Restore** at the foot of the pill's list, which brings back everything dismissed and muted.

Both are stored in your browser (localStorage), not server-wide — other admins still see the issues. Signing out clears dismissals; mutes stay in that browser for whoever uses it next.

---

## Topology Map

Open **Topology** in the navigation rail for an interactive map of your infrastructure — clusters, nodes, guests, and storage rendered as a live graph.

- **Filters** — pick a cluster (**All clusters** by default), toggle **Guests** (off by default) and **Storage**; switch the layout between **Top-down** and **Left-right**
- **Health coloring** — elements are colored by status: healthy, degraded, or offline
- **Click-through** — click any element to jump to its detail page
- **Power** — with a global `view:ups`, the **Power** toggle shows each UPS just above the hosts it powers (left of the clusters in the Left-Right layout), joined to them by a solid line while it is on mains and a dashed one on battery, and marks **No upsmon** on a host that would lose power without shutting down (see [Shutdown Protection](#shutdown-protection))
- Pan and zoom with the mouse or trackpad
- **Arrange** — drag an element to move it; it stays where you leave it as the map refreshes, until you click **Reset layout** (beside the zoom buttons) or change a filter, the layout or the Power toggle

---

## Guests

### Creating a Guest

Click **Create** in the top bar and choose **Virtual machine** or **Container**, or right-click a cluster in the tree, or a folder in its **Folders** view, for **Create VM** or **Create CT** (from a folder, the guest goes into it: see [Folders and Favorites](#folders-and-favorites)). They need `manage:vm` and `manage:container`, and each is offered, there and in the command palette, only to a role that holds it; a role allowed no create gets no **Create** button. **Import VM**, in the same menu, is under [VM Imports](#vm-imports).

- The VM wizard's steps are General, OS, System, Disks, CPU, Memory, Network, Cloud-init and Review, which also has **Start after creation** and **Start on boot**. As in Proxmox's wizard, **Machine type** starts at Default (i440fx) and is sent only when another is picked; a Windows 11 OS type picks q35, which Proxmox pins to the node's newest version itself, and OVMF leaves the machine as it is. Windows 2000 and XP get Proxmox's default SCSI controller, LSI 53C895A. Proxmox's other wizard fields are there too, each sent only when set: on System the **Graphic card**, **Pre-Enroll keys** for an EFI disk (ticked) and the TPM's version (v2.0 or v1.2); on General, under **Advanced**, the **Start/shutdown order**, **Startup delay** and **Shutdown timeout** (setting them needs `Sys.Modify` on `/`); on CPU **VCPUs**, **CPU limit**, **CPU units** and the **CPU flags** of the Hardware tab; on Memory **Shares** (with a minimum below the memory) and **Allow KSM** (ticked; Proxmox VE 9.1 or later, as on the Hardware tab); on Network **No network device**, which also leaves the network out of the boot order. The Cloud-init step has **Add cloud-init drive**, ticked once a field is filled, on a storage that holds images and the first free of IDE 2, IDE 0, SCSI 1 and SATA 0; without a drive the settings never reach the guest. Each disk on the Disks step has the disk options of **Hardware** below, from Proxmox's defaults: **IO thread** on for VirtIO Block, and for SCSI on the VirtIO SCSI single controller; **Backup** on; the rest off.
- The container wizard's are General, Template, Root disk, CPU and memory, Network, DNS and options, and Review. **Unprivileged container** is on by default, with **Nesting** ticked (a privileged container clears it), the network interface's **Firewall** on and **IPv4** Static with no address, as in Proxmox's wizard; **CPU units** is left to Proxmox and sent only when typed. The Root disk step also has the root disk's options (ACLs, quota, skip replication, mount options) and **Add mount point**, for new volumes on a storage that holds container disks; the Network step has **Disconnect**, **Host-managed** (Proxmox VE 9.0.16 or later) and **Add interface** for net1 and up, each name unique.

### The Guest Page

A VM's tabs are **Overview**, **Hardware**, **Snapshots**, **Cloud-init**, **Guest tools** (Windows guests), **Backups**, **Schedules**, **Replication**, **Firewall**, **Monitor**, **Permissions** (`view:access`) and **History**. A container's have **Resources** in place of Hardware, and no Cloud-init or Guest tools. The header leads with the console (**VNC console** or **Attach**), then the power actions in one split button (the one that fits the guest's state, the rest under its arrow), **Snapshot** and **Migrate**; **Clone**, **Clone to template**, **Convert to template** and **Destroy** are under **More actions** (**⋯**).

The Overview's **Notes** panel shows the guest's notes as Markdown, as Proxmox's Summary does (raw HTML shows as text, a link opens in a new tab, and a remote image shows as a link). **Edit notes** (`manage:vm` / `manage:container`) reads the configuration again and saves up to 8,192 characters; if the configuration changed in Proxmox meanwhile, Save is refused and you open Edit notes again.

| Action | Needs | Notes |
|--------|-------|-------|
| **Start**, **Shutdown**, **Reboot**, **Stop**, **Reset** (VMs), **Suspend**, **Hibernate** (VMs), **Resume** | `execute:vm` / `execute:container` | Shutdown, Stop, Reset and Hibernate ask first. **Hibernate** saves a running VM's memory to disk and stops it: it shows as **Hibernated**, and **Resume** restores it. Until then Proxmox's lock refuses snapshots, backups, clones, migrations, disk moves and config changes: Snapshot, Clone, Clone to template, Migrate and a storage page's disk move are not offered, its Snapshots tab changes nothing, and Destroy is still offered. A container suspended through Nexara stays **Suspended**, though Proxmox lists it as stopped, until it is resumed, started, restored over or moved: **Resume** restores it, and **Start** asks first, as it boots the container afresh and loses the state it was suspended in. Stop offers **Overrule active shutdown tasks** (Proxmox VE 8.2 or later), ticked while a shutdown of the guest runs and unavailable for an HA-managed guest; on the guest's page, Stop stays available while its Shutdown runs |
| **Snapshot** (**Take snapshot** in the right-click menu) | `execute:vm` / `execute:container` | |
| **Clone**, **Clone to template**, **Deploy from template** (on a template) | `manage:vm` / `manage:container` | As in Proxmox's Clone window: the new VMID (the first free one from 100), name, target node and **Resource pool**; for a template, **Mode**, **Linked clone** by default (it shares the template's disks) or **Full clone**; **Target storage** for a full clone, and for a VM onto a store that takes more than one format its **Format**, qcow2 when the store takes it (else raw) unless you pick one. A guest with snapshots offers a **Snapshot** to clone from; a running container can be cloned only from one, and its storage list shows the storages that hold container disks. **Clone** asks Proxmox which nodes the clone may go to, again when Mode or Snapshot changes, and offers no other (a VM's local disks keep it on its node; a node too old to keep the guest's identity is refused). Through the API, a clone's bandwidth limit of 0, or one above the lowest clone limit the cluster configures, needs `manage:storage` as well |
| **Convert to template** | `manage:vm` / `manage:container` | Stopped guests only. Irreversible, so you type the name |
| **Migrate** | `manage:migration` | See [Migration](#migration) |
| **Destroy** | `delete:vm` / `delete:container` | Disabled while the guest runs. Irreversible, so you type the name. Two unticked boxes, **Purge from job configurations** (needed for an HA-managed or replicated guest) and **Destroy unreferenced disks owned by guest**, are the same as in Proxmox. A failed destroy stays on its banner, which gives Proxmox's reason |

Each action is offered only to a user who holds what it needs, on the guest's page, its Snapshots tab, its right-click menu, a table's row menu and the console (its **Power** and **Media** menus and the stopped guest's **Start**) alike; the inventory's bulk toolbar shows an action only when the role allows it for every kind of guest selected. A guest's **Backups** tab offers **Back up now** and **Restore** only with `manage:backup`, and **Delete backup** only with `delete:backup`. The guest's name on its page can be changed only with `manage:vm` (`manage:container` for a container) and its pool only with `manage:pool`, the **Schedules** tab adds and deletes only with `manage:schedule`, and **Move to folder…** and dragging a guest onto a folder need `manage:vm_folder`. A failed power action, clone, template change, deploy, create, snapshot rollback or snapshot delete stays on its banner, which gives Proxmox's reason, and the guest's state is left as Nexara last read it.

**Unique ID.** On Proxmox VE 9.3 the header also shows the guest's **Unique ID**, which Proxmox keeps across restores and migrations; hovering it shows when the guest was registered in this cluster. The search finds a guest by its whole Unique ID.

**Halted VMs.** A VM whose QEMU process is up while the guest is halted still counts as running (in counts, the Running filter, DRS and rolling updates), but Inventory, the tree and the guest page show its state instead: **I/O error** (paused on a storage error), **Asleep** (S3 sleep), **Watchdog fired**, **Panicked**, **Shut down** (the guest shut down and QEMU is still up), **Internal error** or **In debugger**. The `status:` search finds it by that state (`status:io-error`, `status:asleep`) as well as by `status:running`. On the guest page, in the right-click menus and in the console toolbar such a VM offers **Stop** and **Reset**, and **Resume** where Proxmox can resume it: from I/O error once the storage is back (QEMU retries the failed I/O), from Asleep (Proxmox wakes it), Watchdog fired and In debugger. Start, Shutdown and Reboot are not offered for it or for a paused VM. Proxmox refuses Start for any running VM, and Shutdown and Reboot for a paused or sleeping one; for the other halted states it accepts them, but the request times out because the guest cannot answer.

These are also on a guest's right-click menu, with **Console**: in the tree, the search results and Favorites, where it also has **Move to folder…**, and in tables. In those tables the menu is also on each guest row's **⋮** button, at the end of the row. The Inventory page lists templates under **Templates**.

**Overview**. A running VM's **Guest agent** panel and a running container's **Network** panel list the guest's network interfaces with their live addresses, DHCP and SLAAC ones included: three at a time, loopback left out. A container's are read every 10 seconds, as Proxmox's Summary reads them. The VM panel also lists up to four mounted filesystems with their use, the logged-in users, the time zone and the freeze status; each is its own agent read, so an agent that blocks one loses that row only. The panel's menu freezes (asking first: every write in the guest blocks until it is thawed), thaws and trims the filesystems (`manage:vm`), shuts the guest down or suspends it through its agent after asking (`execute:vm`), and sets a guest user's password (`manage:vm` and `console:vm`; the password is sent once, and never kept, shown or audited).

**Hardware** (`manage:vm`). Changes are staged until **Save changes**, and on a running VM stay pending until it restarts. The tab shows a change Proxmox has queued for the next start in blue, with its value now and next, strikes out a queued removal, and **Revert** drops it, asking first while there are unsaved edits, which it would lose; a queued removal's slot is not offered to **Add device**. A Save carries the digest of the configuration the tab loaded, as Proxmox's own editors do, so if the VM was changed since, Proxmox refuses it and the tab says to reload and save again; a disk resize is sent once the rest of the Save has succeeded. **Add device** offers Hard disk, CD/DVD drive, Network device, USB device and PCI device ([Device Passthrough](#device-passthrough)), Serial port, Cloud-init drive, VirtIO RNG, VirtioFS share, EFI disk and TPM state, and **Import hard disk**, which adds a qcow2, vmdk or raw image of an import storage as a new disk on the bus, slot and target storage picked, with the disk options of **Add disk**, as a task. It needs `manage:vm_import` as well as `manage:vm`, and the image must be one the VM's node lists in an import storage; it takes effect at once, not on Save. An import storage must be writable only by trusted parties: Proxmox checks qcow2 and vmdk images for backing files and extents, but a raw file on a share is read as it is. A new disk's **Format** (also for an EFI disk, a TPM state and an import) lists what the VM's node says the store takes, preselecting qcow2 where the store takes it, else raw, as Proxmox does, and is sent whenever there is a choice; until the node answers, the store's type decides. A disk row has move, **Resize to** (growing only) and **Remove**. Its editor, like **Add disk**, has Proxmox's disk options: **Cache**, **Async IO**, **Discard**, **IO thread**, **SSD emulation**, **Read-only** (SCSI and VirtIO Block), **Backup**, **Skip replication** and the **Bandwidth limits**; an option it has no control for, such as a disk's serial, is kept as it is. On a running VM a change of limits alone applies at once; with any other option of the disk changed, the whole change waits for the next restart. A USB device, PCI device, VirtIO RNG or VirtioFS share has **Edit**, staged like the rest with **Undo**. An API token can add or change an RNG or a VirtioFS share from Proxmox VE 8.4. A VirtioFS share's **Directory ID** is picked from the directory mappings Proxmox lists for the VM's node, or typed when they cannot be read. An **EFI disk** is added as the Secure Boot capable 4M type in the **Format** picked, and a **TPM state** in the **Format** picked on a file store (Proxmox VE 9.0.13 on the node; an older one keeps it raw), as in the Create VM wizard; on a VM whose BIOS is not OVMF the dialog warns, and the BIOS is left as it is. On an EFI disk with pre-enrolled keys, **Enroll updated certificates** adds the Microsoft UEFI 2023 certificates once confirmed (pve-manager 9.1.7 on the VM's node); suspend BitLocker on a Windows guest first, as the confirmation says. A hibernated VM lists its **Hibernation VM state**; removing it, once confirmed, deletes the saved state. An unused disk's **Attach** puts it back on the bus picked, on the next free slot, with the disk options a new disk starts from. The guest agent's options are Proxmox's: freezing filesystems for snapshots and backups (on unless unticked), syncing the guest clock after a resume (Proxmox VE 9.2.31 on the node) and the agent type. **Use local time for RTC** is Default (on for a Windows OS type, as Proxmox runs it), Yes or No, and Default clears it. What only root@pam can change is shown read-only, as Proxmox shows it: a CPU affinity and the vCPU architecture under **Processor** when set, and under **Advanced options** → **Root-only settings** SPICE enhancements, AMD SEV, Intel TDX and, when set, a hookscript. **Machine** has the **vIOMMU** (Intel on q35 only), the display a memory size for any type that has a screen (4 to 512 MiB) and the VNC **Clipboard**, and an audio device its driver. A network device's editor also sets its **MAC address** (cleared, Proxmox generates a new one) and **Multiqueue**, and **Add device** → **Network device** offers both with **Disconnect**; Proxmox refuses a multicast MAC, so Save waits for one it accepts. A container's **Resources** tab is the equivalent for it, with `manage:container`. Without that permission either tab shows the settings read-only, though a container's volume move stays: it takes `execute:container`.

A config read answers the digest only to a caller with `manage:vm` (`manage:container` for a container), because it is a hash of the whole file, which can hold a cloud-init password. **Resources** (`manage:container`) saves the same way. A Save carries the digest of the configuration the tab was read from, as Proxmox's own editors do, so a change made since, in Proxmox or by another Save, is not overwritten: Proxmox refuses the Save, and the tab says to reload and save again. Each volume's row opens Proxmox's mount point options: Path, Backup, Enable quota, Read-only, Mount options, ACLs, Skip replication and Keep attributes (the root disk has no Path, Backup, Read-only or Keep attributes; Keep attributes and the discard option need Proxmox VE 9.1.6 and 8.2.9 on the node). **Detach** takes a mount point off on Save and keeps its volume as an unused volume; on a running container Proxmox detaches it at the next start. A bind or device mount only root@pam can change, and its **Remove** asks first. With Protection on, Proxmox refuses every volume change but a resize, and the tab offers no other. A volume's **Resize** is sent at once, not on Save, and runs as a Proxmox task: the row shows the task running, then *Resized*, or Proxmox's error if it fails; if the task's log shows the file system could not be grown, which Proxmox reports but still ends the task OK, the row says *Resized, with a warning* and shows that line. **Add mount point** allocates a new volume as Proxmox's does: on the first free mount point ID, 8 GiB, Backup ticked. **Attach** mounts an unused volume again. **Move** lists only the storages that hold container volumes. While the container runs, each network interface lists the addresses it has, any that is not its configured one (from DHCP or SLAAC) marked dynamic. A network interface's MAC address (emptied, Proxmox assigns a new one), Disconnect and Host-managed can be set, Host-managed with Proxmox VE 9.0.16 or later on the node. A volume's ID mapping, Passthrough or maps of container UIDs and GIDs to the disk's, needs Proxmox VE 9.1.12 on the node; a privileged container ignores it. **Options** has Proxmox's **/dev/console** (unticked, it writes 0), **TTY count** and **Console mode**, whose **Default (tty)** removes the setting, and, with Proxmox VE 9.0.16 on the node, **Entrypoint**, which warns that a changed command can stop the container starting, and **Environment**, a name and a value per variable, which reads **Hidden** without `manage:container`, as Proxmox withholds it; a running container takes these at its next start. A change Proxmox has queued for the next start shows in blue above its group (volumes, network, options), with its value now and next, and **Revert** drops it, asking first while there are unsaved edits; the queued **Environment** is hidden like the rest of it. **OS type**, **Architecture**, a **Hookscript** and passed-through **Devices** are shown read-only, and only root@pam can change the last two.

**Reassign** (a VM disk row on the Hardware tab, a mount point row on Resources) moves the disk or volume to another guest of the same kind on the same node, as Proxmox's Reassign Disk and Reassign Volume do: pick the target and the key it takes there (the first free one is filled in). It needs `manage:vm` or `manage:container` on the cluster, since the target guest is written too, and is refused for a template, the guest itself or a guest on another node. The two configurations' digests go with the request, so a change made since the dialog opened is refused (409) and nothing moves. The root disk cannot be reassigned, and an unused volume goes only to an unused slot. It runs as a task named for both guests.

**Monitor** (a VM, `console:vm`, interactive sessions only, 60 calls a minute) is Proxmox's Monitor tab: a command line to the VM's QEMU monitor and what it printed (cut at 1 MiB), with ↑ and ↓ for the last 20 commands. `help`, `?` and `info` need nothing more. The 68 commands Proxmox lists as Sys.Modify (`stop`, `cont`, `system_reset`, `block_resize`, `eject`, `savevm`, `delvm`, `qemu-io`, `set_password` …) can stop or reset the guest and destroy its disks, so they also need `manage:cluster`, `manage:vm`, `execute:vm` and `delete:vm`. The 48 root-only ones (`device_add`, `migrate`, `change`, `drive_mirror`, `qom-set`, `screendump` …) and any command Proxmox does not list are refused and audited as refused; before Proxmox VE 9.0.3 this refusal is the only barrier, as qemu-server has no command classes. The audit log names each command and its class and keeps the first 200 characters of the line, except for `set_password`, `expire_password`, `ringbuf_write` and `sendkey`. The API also has `PUT …/vms/:vm_id/sendkey` (`console:vm`, interactive sessions only) for a key such as `ctrl-alt-delete`.

**Cloud-init** needs a cloud-init drive. It sets User, Password, DNS domain, DNS servers, SSH public keys, **Upgrade packages** (on unless turned off; Proxmox VE 8.1 or later) and an IP config for each network device, with `manage:vm`; without it the tab is read-only. As in Proxmox, an emptied field is cleared, and **Remove password** clears the password set. A Save carries the digest of the configuration the tab loaded, so if the VM was changed since, Proxmox refuses it and the tab says to reload and save again. Changes reach the guest when its cloud-init drive is regenerated, at its next start. A key whose saved value is not in the drive's image yet is marked **Not in the image yet** (hover for the image's value; Proxmox does not report a changed IP config, so it is never marked), and **Regenerate image** (`manage:vm`) rebuilds the drive at once from the saved configuration (it waits while edits are unsaved); no confirmation, as the guest reads it at boot.

### Bulk Actions

Tick rows in a guest table (Inventory, a cluster's or node's VMs, a folder's) and the toolbar offers **Start**, **Shutdown**, **Reboot** and **Migrate**, with **Stop** and **Delete** under its **⋯** menu. Stop, Shutdown and Delete ask first, without a typed name, and the progress count includes failures. **Start** resumes a suspended guest rather than booting it afresh, which would lose a container's suspended state.

The toolbar sends one request per guest, at most four at a time (Proxmox's own default for parallel jobs), so a long selection does not start every task at once.

**Datacenter bulk actions.** The cluster's header has **Bulk actions** (`execute:vm` or `execute:container`, and Proxmox VE 9.0.13 or later on every node): the node's Bulk Action window over every guest of the cluster, as Proxmox's Datacenter menu has it. **Bulk migrate** is offered with a second online node and always migrates online. One Proxmox worker handles the guests, each in its own task, and it ends in error when one of them failed. The API is `POST /api/v1/clusters/:cluster_id/bulk-action/guest/{start,shutdown,suspend,migrate}`: `vms` limits it to those VMIDs, and without it every guest is reached, so the caller needs `execute:vm` and `execute:container`; with `vms` each guest needs the permission of its kind. `max_workers` is 1 to 64 on every release, refused while a node on Proxmox VE 9.1.2, which ignores the spelling older nodes need, shares the cluster with an older node or one whose version is not known; without `vms` the caller also needs `manage:node`, as the node calls do. `vms` takes at most 1000 guests, and the window holds a larger selection. The datacenter's **Bulk suspend (pause in RAM)** only pauses running VMs in memory, as Proxmox's window does, while the node's Bulk suspend hibernates them to disk; `to_disk` and `statestorage` (suspend) are API-only. The task appears in the cluster's History.

### Searching Lists

The guest tables (Inventory, and a cluster's, node's or folder's VMs), the **Storage** page, and Backup's **Archives** and **Coverage** lists share one search box.

- **Plain words** narrow the list as they are typed. Each word must appear somewhere in a row (its name, its VMID or any column the search knows, such as its node, tags or state), in any order: `web prod` finds a guest named web01 that is tagged prod. A word with `-` in front leaves out the rows that hold it.
- **A value picked from the list under the box** becomes a filter. Type `pve-02`, `prod` or `stopped` and the list offers the fields that hold it (Node, Tag or Pool, Status), each with how many rows it would leave. `node:` lists that field's values, `cpu 80` offers above or below 80%, and a leading `-` offers each value as **is not**. On an empty box, **Narrow by** lists the fields.

Each filter is a chip in the box, and filters combine with AND. Click a chip to change it: tick more values (a row matches any of them), switch **is** to **is not**, or pick another bound. Its **×** removes it, and so does Backspace in an empty box. **Filters** beside the box opens a panel of every field with how many rows each value would leave (a sheet on a phone). A search that leaves nothing offers to remove each filter that would bring rows back. On a guest table, **All**, **Running** and **Stopped** set the Status filter; on **Coverage**, the four figures set the Coverage filter.

A search can also be typed in the search syntax. A filter typed in full applies as soon as a space follows it, and Enter, or leaving the box, turns it into a chip:

| Typed | Filter |
|--------|---------|
| `status:running,paused` | Status is Running or Paused. A VM that is up but halted also answers to its state: `status:io-error`, `status:asleep` |
| `type:vm` | `vm` (or `qemu`), `ct` (or `lxc`, `container`), `node` |
| `node:pve` | The value typed, or, when it names none exactly, every value holding it: here each node with `pve` in its name |
| `vmid:101` | That VMID exactly |
| `template:yes` | Templates (on a table that lists them) |
| `!status:stopped`, `-status:stopped` | Not that value |
| `cpu>80%`, `mem<50%`, `cpu > 80` | Live CPU or memory use. A guest with no reading, such as a stopped one, matches neither. A `-` in front turns the bound around: `-cpu>80%` is below 80% |
| `cpus>4` (or `cores>4`) | The number of CPU cores |
| `uptime>1d` | Uptime; the units are `s`, `m`, `h`, `d` and `w` |
| `name:"my server"` | Plain text, quoted when it holds a space |

The other lists take their own fields the same way: `type:nfs` and `used>75%` on **Storage**, `guest:none` (an archive no guest holds) and `taken>30d` on **Archives**, `coverage:stale` and `job:no` on **Coverage**. A word with a colon whose key the list does not know is searched as plain text. The inventory tree's filter box also matches each word on its own.

---

## Consoles

A console needs `console:vm`, `console:container` or `console:node` (`console:pbs` for a [PBS server's shell](#pbs-shell)), which the built-in Viewer does not hold.

- **Open one** with **VNC console** on a VM's page or **Attach** on a container's, **Console** on a running guest's right-click menu, **Shell** on a node's page or a cluster's **Overview**, or **New console** on the **Console** page in the navigation rail. A guest that is stopped parks the console on **Start VM** (**Start container** for a container) and **Connect anyway**, and connects when the guest powers on. A running VM's page also shows a small view-only preview.
- **Node shell.** It opens at the host's login prompt, not a root shell: Proxmox logs a shell straight in only for `root@pam` itself, and an API token is never that.
- **The floating window** holds a tab per console, with **New console** (**+**), minimize, maximize and **Open in new tab**. **Close** ends its sessions; minimize keeps them.
- **In its own browser tab.** Set **Open consoles in** to **New browser tab** under [Appearance](#appearance), or Ctrl/⌘-click any console button. The tab has **Reconnect** and **Fullscreen**, and a link to a console that Nexara did not open itself asks **Open this console?** first. The tab checks its link against the cluster's nodes, so it needs `view:node` there.
- **The VNC toolbar** has **Power**; **Media** on a VM (**Mount ISO...** and **Eject CD-ROM**, `execute:vm`, which creates `ide2` if the VM has no CD-ROM); **Keys** (Ctrl+Alt+Del, Ctrl+Alt+F1–F12, Alt+Tab, Alt+F4, Print Screen, SysRq); paste, typed on a US layout, which reports any character it cannot type; a PNG screenshot; **Scale** and **Resize**; and on a phone or tablet **Keyboard**, which brings up the device's own keyboard to type into the guest (also on a US layout) and keeps a full-screen console above it.
- **A console ends with its sign-in.** Within about 5 seconds of the session that opened it ending, the server closes the console and it reads **Session ended**.

A VM's button opens VNC, and a container's **Attach** is its VNC terminal. The `vm_serial` and `ct_attach` console types still exist, but both relay Proxmox's VNC stream rather than a text terminal, and no button opens them. **Shell** is the only text terminal.

---

## Migration

**Migrate** on a guest, or in the bulk toolbar, moves it within its cluster or to another one.

1. Set **Migration type**: **Within this cluster** or **To another cluster**. Within a cluster, choose **What to move** (the guest, its disks, or both), a **Target node** (the least loaded is picked for you) and a **Target storage**, per disk where there are several. A running VM with disks on local storage copies them to the target node, as Proxmox's Migrate window does; moving the guest, **Target storage** then offers the target node's stores for disk images, and **Current layout** keeps each disk on a storage of the same name. Across clusters, choose a **Target cluster**, **Target node**, **Storage mapping** and **Network mapping** (an unmapped storage or network keeps its name), and optionally a **Target VMID**
2. Under **Options**, set **Live migration** for a VM; a container has none and shows its **Mode** instead, as Proxmox's Migrate window does: **Restart mode** while it runs (it is shut down, moved and started again on the target), **Offline** when it is stopped. A running container also has a **Shutdown timeout (s)** (Proxmox waits 180 seconds without it), a move within a cluster has **Skip config check** (offered when the source node runs Proxmox VE 9.2.31 or later), and a live VM move has **Conntrack state**, offered when the source node reports support and used only when the target does too, as in Proxmox's window. Set **Bandwidth limit (KiB/s)**, blank leaving the cluster's limit in place (moving the guest, one above the lowest migration limit the cluster configures, on the datacenter or a storage, needs `manage:cluster`, and moving its disks (storage or both), one above the lowest move limit needs `manage:storage`, since Proxmox lets only someone who may change those limits exceed them), **Format** where the target allows a choice, and **Delete source after migration**, which is on for a storage move and off across clusters, where it destroys the source
3. Click **Run pre-flight checks**, then **Execute migration**. A failed check blocks it; a warning does not

Moving **The guest and its disks** migrates the guest, then moves its disks on the target node, so they may go to any storage. Where that cannot work, the migration takes the disks on a local storage straight to their target (Proxmox's `targetstorage`, a container's `target-storage`), each storage to one target: when the target node lacks that storage (a VM's **Format** must then be the disks' own, as only a move converts one), and for a running container, since Proxmox moves no volume of a running container on its node. So **Its disks, to another storage** waits until a container is stopped, and the checks refuse a running container's disk on shared storage, one going to or from ZFS (Proxmox copies ZFS only to ZFS), or any while HA manages it: stop it first.

When it opens, the dialog asks Proxmox where a guest can go within its cluster. A node Proxmox refuses is shown disabled with Proxmox's reason: an HA rule, mapped resources it lacks, for a stopped VM a storage it lacks, or, on Proxmox VE 9.3, a version that would drop the guest's identity. If Proxmox cannot be asked, every node is offered as before.

The bulk toolbar's dialog asks the same questions for every selected guest at once, except that a storage move sends every disk to one **Target storage**. Its **Live migration** is for the VMs: each container moves in restart mode if it runs and offline if not. It has no **Target VMID**, names under a guest that failed its checks each check it failed and why, and starts every guest that passed with one **Execute *n* migrations** button.

For an HA-managed guest, Proxmox only queues the migration with the HA manager. The job follows the migration the HA manager starts and ends as that does; if the HA manager starts none within two minutes, the job fails as not moved, and the HA log on the source node says why. A stopped HA guest is handed to the HA manager to move offline, and when that cannot run it stays where it is, so both migrate dialogs warn about one and execute only after **Execute migration anyway**; to move it now, start it and migrate it live. While HA is disarmed in ignore mode, Proxmox migrates an HA-managed guest directly, as any other, and neither dialog warns.

The bulk dialog cannot ask Proxmox per guest, so in a cluster partly upgraded to Proxmox VE 9.3 it disables a target older than 9.2.33 whenever a selected guest is on a node at 9.2.33 or later, as Proxmox's bulk migrate does: that node would refuse a guest with an identity. DRS, Node Evacuate and rolling updates follow the same rule.

Across clusters, a source node on Proxmox VE 9.2.33 or later migrates only into a target cluster whose node at its API address, where the migration lands, runs 9.2.33 or later: Proxmox refuses an older one as a remote tunnel endpoint too old, so the dialog says so when it creates the job, before anything is sent. When no node has that address, as behind a load balancer, only a target cluster whose every node is older is refused. **Give the guest a new identity if the target cluster already has it**, under **Options** and offered for such a source, in **New migration** too (in the bulk dialog, when a selected guest is on one), lets the migration go on when another guest in the target cluster already has the guest's uid; the moved guest then gets a new one.

Within a cluster the checks are that the target node is online and, when a guest's disks move, that Proxmox can carry them. A volume on a storage the target node lacks needs a target storage, which a local storage gets only when all its disks go to one other storage in their own format, and which HA never sends; a shared storage keeps its name, so the target node must be allowed to use it. Every other local volume is copied offline, a running VM's TPM state, cloud-init drive and unused disks included; only a running VM's disks are mirrored, to any storage. An offline copy takes a ZFS volume only to ZFS and none to it from another type, a VM's qcow2 or vmdk disk only to a Directory, NFS, CIFS or GlusterFS storage and none from LVM, and a container's directory volume only to a Directory or BTRFS storage, and writes none to an iSCSI, NVMe-oF or ZFS over iSCSI storage. A running container's restart migration copies even a volume on a storage the target node has, when its disks go elsewhere: stop it first. Move any other such volume first; a stopped VM whose only such volumes are disks can instead be started to migrate live, unless a snapshot holds one. The checks read no snapshots: Proxmox itself refuses a local disk a snapshot holds, except on ZFS, BTRFS or a qcow2 file, and copies a BTRFS one only to BTRFS. Across clusters they add both clusters being Proxmox VE 7 or later, CPU compatibility (a warning), the storage and network mappings, and that the guest is not an HA resource, since Proxmox migrates none to another cluster: take it out of HA first. Nothing checks capacity.

A guest handed over to a customer keeps its handover across a move to another cluster when you may hand it over there, and the checks say whether it will (see [Same Machine, Different Guest](#same-machine-different-guest)).

This needs `manage:migration` on the source cluster and, across clusters, on the target too, and a bandwidth limit above the cluster's migration limit `manage:cluster` as well (for a job that moves disks, storage or both, one above its move limit `manage:storage`; across clusters, one above the target cluster's migration limit `manage:cluster` on the target too, which applies its own limits). The **Migrations** page (`view:migration`) lists the jobs and has **New migration**. It is not in the navigation rail: **View migrations**, in the migrate dialog once a migration starts and on the **Imports** page, opens it. `GET /api/v1/migrations` lists the jobs too. A pending job, one created but not yet started, has a cancel button (**×**) on its row, for `manage:migration`; `POST /api/v1/migrations/:id/cancel` does the same, and answers `409` for any other job, one being checked included. `POST /api/v1/migrations/:id/check` runs the checks again only on a job not yet started, and answers `409` for any other: a failed, completed or cancelled job is not reopened, so create a new one. A job whose Nexara instance stops while it runs reads **Failed**: at once on an orderly stop (an upgrade, a restart), and within about a quarter of an hour after a crash or a kill, saying Nexara stopped following it and naming its last Proxmox task, since the guest may have moved all the same; a cross-cluster one's task leaves Running as interrupted. A check cut off the same way is pending again after an hour. The API's simpler `POST …/vms/:vm_id/migrate` and `…/containers/:ct_id/migrate` need `execute:vm` and `execute:container`, and take Proxmox's own options: a bandwidth limit for either, and for a container its target storage, shutdown timeout and config check.

### Node Evacuation

**Evacuate**, under **More actions** (**⋯**) in a node's header (`manage:node`, and `execute:vm` and `execute:container` for the kinds of guest it moves, as each guest's own Migrate asks; needs another online node) moves its running guests away, **Distribute across nodes (DRS-aware)** or to a **Single target**. Stopped guests stay. **Allow local disk migration**, ticked by default as in Proxmox's bulk migrate, copies a running VM's local disks to its target node; unticked, such a VM stays and its result says why. The results list per-guest errors, and "migrated" there means the migration started, so follow the tasks. See [API Token Requirements](#api-token-requirements) for what Proxmox must let the token read.

A VM moves live; a container moves in restart mode, so it is shut down, moved and started again, and is down while it moves. **Distribute across nodes (DRS-aware)** first reads the cluster's HA resources, groups and rules, which Proxmox answers only to a token with `Sys.Audit` on `/`, and refuses the whole evacuation, naming the listing it could not read, if it cannot read them. It then picks each guest's target so that HA rules and groups are not broken, and also weighs your Nexara DRS rules. A **Single target** skips that read and those checks: the guests go to the node you chose, and Proxmox refuses any it will not place there.

---

## Folders and Favorites

**Folders** live in the inventory tree's **Folders** view, and belong to Nexara, not Proxmox. Right-click a cluster for **New folder**, and a folder for **New subfolder**, **Rename** or **Delete** (its guests fall back to **Discovered**, and its subfolders are deleted). Both menus also have **Create VM** and **Create CT**, and a cluster's **Import VM**: a guest made from a folder's menu goes into that folder once its create task has succeeded, even if the dialog was closed by then, as long as the browser tab stays open. These menus open only with `manage:vm_folder`. Move a guest by dragging it or with **Move to folder…**. A name is 1 to 128 characters, unique at its level, and this needs `view:vm_folder` and `manage:vm_folder`.

A folder's page has **Overview** (its totals, subfolders and guests), **History** (see [A Folder's History](#a-folders-history)) and **Alerts** (`view:alert`).

**Favorites.** **Add to favorites** on a cluster's, node's or guest's menu pins it to a **Favorites** section above the tree, per user. The section shows only what your grants still let you see, and a guest there keeps its full menu.

---

## Node Management

A node's tabs are **Summary**, **VMs**, **Network**, **Disks**, **Services**, **Firewall**, **Syslog**, **Access log** (Proxmox VE 9.2.31), **PCI devices**, **Updates**, **Replication**, **History** and **Task History**. While it is online, its header has **Shell**, **Web UI** and **Enter maintenance** (or **Exit maintenance**); the rest are under **More actions** (**⋯**):

- **Shell** — see [Consoles](#consoles)
- **Web UI** — opens the node's own Proxmox web interface in a new tab, at `https://<address>:8006/` with the address Proxmox reports for the node; it is there while the node is offline too. Your browser has to reach the node itself, and you sign in to Proxmox there
- **Enter maintenance** / **Exit maintenance** — see [Node Maintenance](#node-maintenance)
- **Support bundle** (`manage:node`, audited) — downloads its `pvereport`, which discloses storage paths, network layout, packages and every guest's configuration. Nexara replaces with `<redacted>` the subscription key, server ID and signature, URL credentials, guests' cloud-init passwords, SDN tokens and keys, container environment and mount-option secrets, and Ceph options named like a credential, whatever the Proxmox version; the datacenter notes are blanked unless you also hold `manage:cluster`
- **Evacuate** — see [Node Evacuation](#node-evacuation)
- **Reboot** and **Shutdown** (`manage:node`) — they ask first and do not migrate anything

**Summary** shows the node's **Performance**, the **Guests on this node**, its **Hardware** (processor and memory: **Cores** counts every socket's cores, with the cores per socket, **Threads** is per core, and **KSM sharing** is read from the node) and its **System** (**Kernel** and **Boot mode** as Proxmox shows them, read from the node; while it is offline, the kernel it last reported; the **Subscription** with Proxmox's message when it is not active, and its **Type**, **Sockets**, **Next due date** and **Last checked**, but never the subscription key or server ID, which are the login of the enterprise repository; with `manage:node` the row has **Upload key**, **Check** and **Remove**, each answering as Proxmox does, **Remove** asking first (it deletes the node's key file only; the key can stay in the enterprise repository's login on the node), and the key is write-only: typed into a password field that is gone with its dialog, and never returned, logged or audited), with a pencil for the **Timezone**, which offers Proxmox's list of time zones as you type (a zone the node has that the list lacks, such as `Etc/UTC`, stays on offer; one in neither is warned of, as the node refuses a zone it does not know), the node's own clock as **Server time**, read every 10 seconds, and a pencil for the **DNS servers** (**Search domain**, **DNS server 1** to **3**; a save replaces them all, `manage:node`). A time zone or DNS server changed in Proxmox itself shows here within a few minutes. It also has [Options and Notes](#node-options), [Memory modules](#memory-modules) and **Temperatures**, the node's hardware sensors, read over the cluster's [SSH credentials](#prerequisites) with a pinned host key (`view:node`).

**Network** — see [Network Interfaces](#network-interfaces). **Firewall** — see [Node Firewall](#node-firewall).

**Disks** (`manage:node`). While the node is online the disks are read from Proxmox as its own Disks view reads them: each disk with its partitions under it, its **Usage** (LVM, ZFS, a filesystem, its partitions, or a Ceph OSD, DB or WAL), **GPT**, **Mounted**, and **Wearout** as the share of the drive's endurance used. An offline node lists the disks last collected, with a dash for what only Proxmox can say. Click a disk for its S.M.A.R.T. data. **Initialize with GPT**, in the **⋯** menu of an unused disk (Proxmox initializes no other), acts on it, **Wipe disk** is shown disabled (Proxmox allows it only for `root@pam`, and Nexara connects with an API token), and ZFS, LVM, LVM-Thin and Directory storage can be created from the node's unused disks and unused partitions, as in Proxmox. **LVM volume groups** lists each group's physical volumes under it, the group and each volume with the share **Assigned to LVs**. **Create ZFS** has Proxmox's fields and defaults: every RAID level from Single disk to dRAID3 (a dRAID level also takes its data devices and spares), compression on, ashift 12, and **Add as Proxmox storage** ticked, which also needs `Datastore.Allocate` on `/storage`. Destroying one, a Directory included, offers **Clean up disks** and **Clean up storage configuration**, both ticked. Click a ZFS pool's name (`view:node`) for Proxmox's status window: **Health**, **Scan**, **Status**, **Action**, **Errors** and the device tree with each device's read, write and checksum counters and message; **Reload** reads it again.

**Services.** Start, restart and stop node daemons (`manage:node`). **Restart** and **Stop** ask first; **Start** does not. **Restart** reloads the service, or restarts it if it cannot reload, as Proxmox's own Restart does. Proxmox will not stop `pveproxy`, `pvedaemon` or `pve-cluster`, so those offer **Restart** only. **Show only installed services** (ticked) hides the services the node does not have; a masked service shows as **disabled**, and one that is masked, not installed or of unknown unit state offers no **Start**. **System log** on a row opens that service's log, the journal view below with its **Unit** preset; both the **System log** button and the **Syslog** tab need `manage:node`. **Syslog.** On a node from Proxmox VE 9.2.4, Proxmox's journal view (`manage:node`, not just `view:node`: Proxmox asks `Sys.Syslog`, and the journal can hold a secret such as the error text of a failed notification test): **Live** shows the newest 500 lines and follows new ones while you are at the end, keeping up to 5,000, with **Load older entries** to page back, and **Time span** reads whole days, up to their newest 5,000 lines, saying when a span holds more. **Minimum priority**, **Unit**, **Identifier** (a glob such as `pve*`) and **Kernel only** filter it on the node (**Unit** suggests the node's services and takes any other systemd unit typed in), and lines are coloured by priority, with a rule at each reboot. An older node shows its log for the last hour, day, three days or week, filtered by service, 500 lines a page. **PCI devices** is read-only.

**Task History.** The node's own task archive as Proxmox keeps it (`view:task`), newest first, 50 to a page with Proxmox's total. It reaches back past what Nexara's task history retains. Filter by **Since** and **Until** (whole days), **Task type** (exact, such as `qmstart`), **Task result**, **User name** and **VMID**; **Running too** adds the tasks still running. A row opens the task's log, with **Stop** while it runs (`manage:task`) and **Download** once it has ended. Proxmox shows another user's tasks only to a token with `Sys.Audit` on the node.

**Access log.** On Proxmox VE 9.2.31 or later, the node's API access log as Proxmox's own panel shows it (`manage:node`; Proxmox asks `Sys.Syslog` on the node, and the log records every request, including each key a console sent). The apt transaction's terminal output, in **Updates**, needs `manage:node` too. The newest requests come first, and more are read as you scroll or with **Load older requests**. **Live mode** looks for new requests every 3 seconds while you are at the top, and starts over after 5,000 or when the log has rotated. **Filters** narrow it by user (with **Exact match**, so a user does not match its API tokens), client address, method, status (a code, or Successful, Errors, Client errors or Server errors), path, path group and free text, and, off Live mode, by a time range. A row's **⋯** menu filters by that row's client, user or path, and **Details** (or a double click) shows the whole request. Proxmox answers a request's query values redacted to everyone but `root@pam`, so a token never reads them. A warning above the list says when part of the log could not be read, when rotated files named by date are skipped, or when lines failed to parse. **Statistics** opens the totals, the requests over time, and the clients, users, path groups and statuses with the most requests; a row there sets that value as the log's filter. A node before 9.2.31 has no such tab, and the route answers 501.

**PCI devices.** While the node is online, the list Proxmox gives its own selectors, read live: **PCI ID**, **IOMMU group**, **Vendor**, **Device**, the **Subsystem**, whether the device offers **Mediated devices**, and its **SR-IOV** link (a virtual function names its physical function, a physical one counts its functions). An offline node shows the devices last collected, without the last three columns.

**Updates.** **Pending updates**, grouped by origin as in Proxmox, with each package's **Description** and **Show details** for its long description (so is the package list of a rolling update's node), with [**Update this node**](#updating-a-single-node-in-place) (`view:rolling_update` and `manage:rolling_update`), **Refresh**, which refreshes the node's package lists as a task and reaches the Activity feed only if it fails, a **Changelog** for each package and, on Proxmox VE 9.2.31 or later, **All changelogs** of the pending updates grouped by source package (all three `manage:rolling_update`), and **Package versions**, the installed versions of Proxmox's packages with the running kernel. Below the repositories, on Proxmox VE 9.2.31 or later, **Update history** lists the node's apt transactions (`view:node`), newest first, as Proxmox's Updates > History does: when each ran, how long it took, its command line, a summary of the changes and how it ended (OK, Failed with the error, Interrupted, or Running, which refreshes the list every 5 seconds). The filters (status, **Major upgrades**, days, package names, command line or user) work in the browser. Selecting a transaction shows its **Packages** with **Copy list**, its **Changelogs** grouped by source package, its **Terminal log**, and a package's **Changelog** between the versions the transaction moved it across. Then **APT repositories**, which switches repositories on and off and adds the standard Proxmox ones (`view:apt_repository` and `manage:apt_repository`).

### Node Removal

Nexara's nodes follow the Proxmox cluster's members. A node removed with `pvecm delnode` leaves Nexara after two collection passes in a row that each read the cluster's node list and status, find them in agreement, find the cluster quorate, and do not list the node. Open pages drop it, and the audit log records `node_removed` by the system. An offline node is still a member and stays. A pass that fails, gets an empty or disagreeing answer, or reaches a node that is not part of a cluster removes nothing and starts the count again. Nothing is removed either when none of the nodes still listed was known to Nexara while the missing node was last seen, or when the cluster's API URL now reaches a Proxmox cluster with a different corosync name from the one Nexara recorded the first time it read the cluster (kept across restarts). That case is audited once as `cluster_name_mismatch` and shown as a **Cluster name changed** issue on the cluster. It clears itself when the URL reaches the recorded cluster again. If the cluster was renamed, or you moved this entry to another cluster on purpose, accept the new name with **Accept new name** beside the issue under **Needs attention** on the cluster's Overview (`manage:cluster`; it asks first, naming both clusters), or with `POST /api/v1/clusters/:id/accept-cluster-name` (see the API reference); from then on removals follow the new cluster, and the nodes it does not list leave after two passes, even when it shares no node name with them. A single-node install has no corosync name, and no node is ever removed from it. The token needs `Sys.Audit` on `/` to read the cluster status; without it no node is ever removed.

The node's guests, storage and hardware rows go with it. Proxmox keeps a removed node's guest configurations under `/etc/pve/nodes/<node>/` and goes on listing those guests on that node, so move their configurations to a member and they come back as usual. The node's CVE scan results, alert rules and alerts, maintenance windows, metrics, audit entries and tasks stay. Its node alert rules are turned off and its open alerts resolved, with the usual "resolved" notification for one that fired; the `node_removed` entry counts both. Meanwhile its node alert rules stay listed, turned off, and its maintenance windows stay listed but cover nothing. A node that rejoins under the same name appears again on the next pass, as a new node, and its alert rules and maintenance windows follow it back: the rules that were on are turned on again. A rule or window you pointed at another node meanwhile stays where you put it. Rules and windows of a node removed by a release before this one do not follow it back.

### Node Bulk Actions and Wake-on-LAN

**Wake-on-LAN.** A node that is not online shows **Wake-on-LAN** in its header (`manage:node`). Another node of the cluster, the one Nexara is connected to, sends the packet with the MAC address stored in the target's [Options](#node-options), and Nexara shows that address. Proxmox refuses a node that has no MAC address stored and the node that receives the call, which cannot wake itself, and Nexara shows its sentence.

**Bulk calls.** `POST /api/v1/clusters/:cluster_id/nodes/:node_name/{startall,stopall,suspendall,migrateall}` run one Proxmox task over a node's guests: `vms` limits it to those VMIDs, `max_workers` (1 to 64, Proxmox VE 9.1.2 or later; before it only migrate takes a count) sets how many are handled at once. They take `manage:node` and, as Proxmox asks `VM.PowerMgmt` for each guest, also `execute:vm` for the VMs and `execute:container` for the containers they reach: both when `vms` is omitted or names a VMID Nexara does not know. Start and shutdown leave guests under HA to HA unless `vms` names them. Migrate moves HA guests and templates too, all to the one target with no HA or DRS placement, and needs `max_workers` unless the datacenter sets its own (Proxmox answers 502 otherwise). A task ends OK although a guest failed: its log says which. Suspend (Proxmox VE 8.0.8 or later) hibernates VMs to disk. The tasks appear in the node's History.

**Bulk actions** (the node's header, `manage:node` and `execute:vm` or `execute:container`) open Proxmox's Bulk Action window for the node: **Bulk start**, **Bulk shutdown**, **Bulk suspend** (VMs only, Proxmox VE 8.0.8 or later; hidden before it) and **Bulk migrate** (hidden on a cluster of one node). Start opens on the stopped guests, and warns when the list selects a suspended container, which it boots afresh, losing the state it was suspended in; shutdown and suspend open on the running ones; **Name**, **Status**, **Type**, **Pool**, **Include tags**, **Exclude tags** and **HA status** narrow the list, every guest that matches starts out selected, and the button names how many it will act on. Shutdown has **Force stop** (ticked) and a **Timeout** that is 180 seconds when empty; **Migrate** needs a **Target node**, offers **Allow local disk migration** (ticked) and warns that running containers migrate in restart mode and that HA guests and templates are moved too, to that one node. **Parallel jobs** is shown from Proxmox VE 9.1.2 (migrate's always, 1 to start with). Only guests you may power are listed. The task opens in the task log; it ends OK although a guest failed, so read its log.

---

## Node Options

A node's own settings are on its **Summary** tab, in the **Options** and **Notes** panels. They are the settings Proxmox shows in a node's **Options** and **Notes** panels, changed with the pencil button on each and saved to the node without leaving Nexara.

| Setting | What it does | Shown when unset |
|---------|--------------|------------------|
| **Start on boot delay** | Seconds the node waits, once it has booted, before it starts the guests marked to start on boot (0–300). Raise it when guests start before their storage is online. Proxmox waits 0 seconds when it is unset. | *Default (no delay)* |
| **RAM ballooning target** | The RAM usage, in percent of the node's memory, that automatic ballooning aims for (0–100). Proxmox aims for 80% when it is unset. | *Default (80%)* |
| **Wake-on-LAN** | The MAC address this node is woken by and, optionally, the interface and the broadcast address this node uses when it sends a wake packet to another node. | *Not configured* |
| **Location** | Latitude, longitude and an optional name of up to 128 characters. The datacenter's location applies when it is unset. | *From datacenter* |
| **Notes** | Free text, shown as Markdown as Proxmox shows it; raw HTML shows as text. | *No notes.* |

**Unset is not the same as the default.** A node's config file holds only what has been set, and Nexara shows what is stored: a delay saved as `0` is a stored value, not an absent one. To remove a setting, clear its field and save; Nexara tells Proxmox to delete it, which returns the node to its default. A field you left as it was is not sent at all.

**Wake-on-LAN is read from two nodes.** The MAC is the one Proxmox wakes a node with, and it reads it from the node being woken. It is the required part of the setting, and a bare MAC is enough. The interface and the broadcast address are what a node uses when it *sends* a wake packet, and Proxmox reads them from the sending node, so set them on the node you wake others from. That also means entering that node's own MAC, because the setting is not valid without one.

**Version floors.** A field is shown only when the node's Proxmox VE is new enough to have it, and is not sent to one that is not: **RAM ballooning target** needs pve-manager 8.3.6, the Wake-on-LAN interface and broadcast address need 8.1.9, and **Location** needs 9.1.13 (Proxmox VE 9.2). A setting already stored on an older node is still shown and can be removed; changing it needs a Proxmox VE that knows the setting, because Proxmox refuses a setting it has no schema for, while removing one works for any.

**The node must be online.** Proxmox forwards the read and the write to the node itself, so an offline node cannot be edited, and shows no options, or only those it last read, with a note saying so.

**Concurrent edits.** Saving is a compare-and-swap against the whole node config file, and that file is shared with the node's ACME certificate settings and with the Notes panel in Proxmox's own UI. If anything changed it after you opened the dialog, the save is refused with *The node's configuration changed since it was read*; Nexara re-reads the node's stored settings, so check what changed and save again. The exception is a node that had no config file when you opened the dialog, or whose file was empty (every setting and the notes cleared, which Proxmox reads as no file): it has nothing to be checked against, so that next save is unconditional and cannot conflict.

**The `digest` is an opaque token.** What the API returns as `digest` for a node's options, notes and ACME settings, and takes back on a save, is a save token that Nexara makes, not Proxmox's own digest of the file; send it back exactly as the read returned it. Proxmox's digest is never returned, because it is an unsalted hash of the whole file, notes included, and would let anyone shown it test guesses at the file's content. The token is tied to the cluster and the node it was read from and is checked against the file as it is when you save, so one read's token is refused for another node, and a client that sends Proxmox's own digest is always refused with the same *changed since it was read* message. See [the save token](api-reference.md#the-node-config-save-token) in the API reference.

**ACME settings are checked on every save.** Every save of options or notes makes Proxmox re-check the node's ACME settings, so a broken ACME configuration, such as a domain whose DNS plugin has since been deleted, makes the save fail with Proxmox's own message. Fix the ACME settings first.

**Size and characters.** Proxmox refuses a request over 64 KiB (512 KiB from Proxmox VE 8.4), counted after encoding, where a line break or a non-ASCII character takes several bytes. Very long notes can therefore fail well inside the 65,536-character limit: Nexara answers *The request is too large for Proxmox* and the node is unchanged, so shorten the notes. Nexara refuses a request over 512 KiB itself, before sending it. On a Proxmox VE before 8.4, a request between 64 and 512 KiB is sent, and it is Proxmox that refuses it: it answers after reading only the head of the request and may reset the connection instead, so you can see a connection error (a 502) in place of that message. The node is unchanged in either case. The Wake-on-LAN and Location fields refuse line breaks and other control characters; the notes keep them.

**Permissions.** Reading the settings needs `view:node`. Reading the notes, and changing either, needs `manage:node`: notes are shown only to users who hold `manage:node` on the cluster, and everyone else sees a note saying so. The same goes for the save token a save is checked against: Nexara returns it only to users who can save, whether they read it through the node's options (`manage:node`) or through its ACME settings (`manage:certificate`), although it reveals nothing about the file's content (a holder of a token can still tell that the file changed). The cluster's Proxmox API token needs `Sys.Audit` on `/` for either read and `Sys.Modify` on `/` to write, and `Sys.Modify` is held by `Administrator` and not by `PVEAdmin`; see [API Token Requirements](#api-token-requirements).

**Audit.** Each save writes one `set_options` entry against the node. It records which settings were set and which were cleared, by name, and the values of the two integers. It never records the notes, the location or the Wake-on-LAN setting: every built-in Viewer holds `view:audit`, and a position or a MAC address identifies a machine.

> **Keep credentials out of notes.** Nexara shows them only to users with `manage:node`, but anyone whose Proxmox account holds `Sys.Audit` on `/` can still read them in Proxmox's own Notes panel, and they are stored as plain text in the node's config file.

---

## Memory Modules

A node's page shows its memory DIMM layout in the **Memory modules** panel on the Summary tab: every slot, the module in it (size, type, the speed the board runs it at against its rating, manufacturer and part number), and the totals: installed memory, slots used, the firmware's maximum and ECC. The same layout feeds the **Memory headroom** section of the capacity forecast report.

Proxmox has no API for this, so Nexara reads it with `/usr/sbin/dmidecode -t 16 -t 17` over the cluster's **SSH credentials** (Security → Rolling updates → SSH access). That needs root.

- **Daily.** The collector reads each online node of every active cluster once its last read is older than `NODE_MEMORY_READ_INTERVAL` (default `24h`; `0` turns it off). That is one root SSH login per node per day, recorded in the audit log as the system user, and in the Activity panel only when it fails. A cluster without SSH credentials, or a node whose host key is not pinned, is never dialed.
- **Read now.** The panel's **Read now** button (`manage:node`) reads the node at once, and is audited. It works once a minute per node: each read is a root login, and repeated rejected logins get Nexara's address banned by fail2ban.
- **A failed read keeps the last good one.** The panel shows why the newest read failed above the last good read, for example *Reading the memory layout needs root* when the SSH user is not root, or a warning when the node's host key no longer matches the pinned one.
- **What is not stored.** Serial numbers and asset tags are skipped and never kept. The firmware's maximum is the board's own figure, which boards often misstate.
- **Virtual nodes.** A node that is itself a VM lists only the memory it booted with; memory hot-plugged later is in no DIMM table. When the firmware lists less than the node has, the panel says so, and the capacity forecast calls that node's table incomplete rather than reading its headroom from it.

---

## Metric History and Pressure

The CPU, memory, disk and network charts on the dashboard, a node's page and a guest's page read Nexara's stored samples, one per `METRICS_COLLECT_INTERVAL`, kept for 30 days.

- **Resolution.** **1h** shows the samples themselves, in 10-second buckets; **6h** one-minute buckets; **24h** five-minute and **7d** hourly averages.
- **Live** shows the last hour of stored samples, refreshed every minute, followed by the newest ticks.
- **A break in a line means nothing was measured:** Nexara took no sample (for example while a collection pass stalled), a counter fell (a guest restarted or moved), or Proxmox left it unreported. A drop to zero is a real zero.
- **A cluster's charts** show the total disk and network throughput of its nodes, the average of their CPU, and memory as a share of the cluster's total.

**Pressure.** Below those charts, the **Pressure** panel shows Linux pressure stall information (PSI): the share of time tasks waited for CPU, memory or IO. The area is time at least one task waited ("some"); the dashed line is time every non-idle task waited at once ("full"). A storage stall shows here even when throughput only dips, because the tasks wait. Each point is the highest value in its interval.

- **Proxmox VE 9 or later.** A node or guest on Proxmox VE 8 shows no pressure data. A node's RRD keeps no CPU "full", so a node's panel has no dashed CPU line.
- **Guests** report pressure with every metrics cycle.
- **Nodes** keep it in their RRD, at one-minute steps for a day. A background pass copies new steps every `NODE_PRESSURE_SYNC_INTERVAL` (default `5m`; `0` turns it off), so a node's pressure survives a Nexara outage of up to a day.
- Pressure is kept as long as the other raw metrics, 30 days.

### History from Proxmox

A node's **Summary**, a guest's **Overview** and a storage's page carry a collapsed **History from Proxmox** panel. Opened, it charts Proxmox's own RRD history, the series its web interface draws, for the **Hour**, **Day**, **Week**, **Month** or **Year**, as the **Average** or the **Maximum** of each step. Nothing is read until it is opened. It reaches back further than Nexara's 30 days and before Nexara was installed, and it holds series Nexara does not collect: a node's IO delay, load average and ZFS ARC, and a QEMU guest's host memory. The API serves the same history at `/nodes/:node_name/rrddata`, `/vms/:vm_id/rrddata` and `/containers/:ct_id/rrddata` and `/storage/:storage_id/rrddata`.

---

## Block Jobs

A running VM's [History](#a-guests-history) tab opens with the QEMU block jobs working on its disks, as live rows above the history: a mirror while a disk moves, a live migration copies local disks, or a running VM is cloned; a stream during a live restore from Proxmox Backup Server, or while a snapshot is removed on Proxmox VE 9's volume-chain storage; a backup. Each shows how far it has got, its speed limit, and the rate and time left, worked out between refreshes. The rows refresh every 3 seconds while a job runs, every 15 seconds otherwise, and every minute after a failed read, and only while the History tab is open. With no job running there are no rows.

- The read needs `view:vm`, and the History tab it sits in needs `view:audit` and `view:task` — every built-in role holds all three. Without the History tab, the jobs show in a **Block jobs** panel on the **Overview** instead. Nexara reads the jobs through Proxmox's QEMU monitor with one fixed, read-only command (`info block-jobs`). For that the cluster's API token needs `Sys.Audit` on the VM on Proxmox VE 9, or `VM.Monitor` on Proxmox VE 8.
- A QEMU too stuck to answer (a hung storage backend, say) shows that as a row's message: Proxmox waits up to 25 seconds for QEMU, and Nexara up to 30 for Proxmox. Several people watching the same VM share one read.
- A line QEMU prints in a shape Nexara does not recognise is shown as printed rather than dropped.

---

## Pools, Replication and Cluster Options

All four are under the cluster's **Configure** tab.

**Resource pools** (`view:pool`, `manage:pool`). **Create pool**, then expand a pool's row for **Add VM** and **Add storage**. **Add VM** lists every guest outside the pool with its current pool; a guest already in another pool leaves it first, as in Proxmox (Proxmox VE 8.1 and later; an older cluster refuses it), and both pools' History show the move. Proxmox refuses to delete a pool that still has members, and on success the delete removes the ACL entries on it too. A nested pool (`infra/prod`) is read, edited and deleted like any other, but has no History tab; a pool whose id has a `.` or `..` segment is left to the Proxmox web UI.

**Replication** (`view:replication`, `manage:replication`). **Create job** takes the guest, **Target node**, **Schedule** (a Proxmox calendar event, `*/15` by default), **Rate limit** and **Comment**. **Edit** reads the job afresh and saves only what you changed: an emptied **Rate limit** or **Comment** is cleared, and an emptied **Schedule** goes back to `*/15`. If a replication job changed in Proxmox meanwhile, Save is refused and **Reload** starts the editor over. A row's action triggers a sync now. Deleting a job also removes the target's copy once Proxmox gets to it. Each job's **Status** is read from the node holding its guest: **Error** (with the failure count) for a failing job, **Removal scheduled** for one Proxmox is deleting, and **Unknown** when no node could be read for it; while a sync runs, a spinner, and **Last sync** reads Syncing. **Duration** is the last run's and **Next sync** when the next is due (Pending once that has passed); both fold away on a small screen. A failing job also raises the "Replication failing" health issue. A guest's **Replication** tab lists its own jobs, and its **Create job** has the guest fixed; a node's **Replication** tab (`view:replication`) lists the jobs it sources. A row's **Log** (`view:replication`) shows the job's log on the node that reported it, which holds the last run only, kept current while open; a long log shows its last 500 lines.

**Options** (`manage:cluster`). **Notes**, the datacenter's notes, shown as Markdown (raw HTML shows as text) up to Proxmox's 64 KiB, and only to users who can manage the cluster because notes often hold credentials (everyone else sees a line saying so); **Edit notes** opens the stored text afresh; **General**, whose **Datacenter options** include the console viewer, keyboard layout and language from Proxmox's own lists, the migration network, fencing, the HA **Shutdown policy**, [CRS](#native-crs-coexistence-proxmox-ve-92), **Bandwidth limits** and the **Next VMID range**, saved with **Save changes**; **Tags**; and **Cluster info**.

From Proxmox VE 9.0, **Replication** sets the network replication jobs use; unset, they use the migration settings. A new setting is secure, and a stored one's type is shown, not edited, as in Proxmox's own editor. Emptying the network removes the setting. Both network fields suggest the nodes' IPv4 and IPv6 networks.

**Authentication** holds the U2F and WebAuthn settings of Proxmox's own sign-in. Emptied, an option is removed; WebAuthn needs a name and an ID once any of its fields is set, and an ID that is neither the origin's host name nor a domain it is under is warned of. A save that changes or clears a stored WebAuthn ID, changes a stored U2F AppID or removes either setting asks first: the second factors already registered of that kind stop working, and Proxmox reports it only at sign-in. Allow-subdomains, which has no field, is kept. There is no Auto-fill: in Nexara it would fill in Nexara's own host name.

From Proxmox VE 9.2.31, **API token policy** sets what Proxmox asks of an API token when one is created or changed, with the rules of Proxmox's own editor: a **Maximum lifetime** (in days, kept to the second while untouched) implies and locks **Require expiration date**, **Default to max. lifetime** needs a maximum, and **Allow extension on regeneration** needs **Disallow extending expiration**. Existing tokens stay valid. With nothing set, the policy is removed.

**Login and location** holds, from Proxmox VE 8.4, the **Consent text** Proxmox's login page shows first, edited as text and stored as Proxmox stores it, base64 (a stored value that is not base64 of text is shown as it is), and, from Proxmox VE 9.2, the cluster's **Location**: a name and both coordinates, which every node without a location of its own takes. Emptied, either is removed.

**Tags** also sets how Proxmox's own interface shows tags: **Tag shape**, **Tag ordering**, **Case-sensitive** and **Color overrides** (a tag, its background and, optionally, its text colour, as RRGGBB), saved with **Save tags**. Back at the defaults, the setting is removed. Nexara draws a guest's tags in that style too: the inventory's **Tags** column in the shape chosen here (circle by default), and a guest's header as full chips, ordered and coloured as Proxmox does. In the header, the pencil beside the tags (`manage:vm` or `manage:container`) opens the tag editor, which the guest's **Description and tags** panel also uses: it suggests the **allowed tags** Proxmox lists for Nexara's token, takes only the characters a tag may hold, and saves emptied tags by removing them. Where the tag access is not free, or a tag is registered, Proxmox refuses adding or removing a tag outside the token's allowed set unless it has Sys.Modify on `/`; the editor warns and still sends it, and Proxmox's answer is shown.

**Cluster info** opens with **Cluster information**, the cluster's name, its configuration version and its number of nodes (`view:cluster`), and a **QDevice** panel with its state, QNetd host, algorithm, tie-breaker, model, echo reply and last poll call when one is configured. It also lists the corosync nodes with a **Link** column for each corosync link any node has, and names the node a new one joins through (Proxmox's preferred node, the one Nexara's token reached) with its fingerprint. **Join information** shows that node's address and fingerprint and, as Proxmox's own dialog does, the text to paste into the new node's **Join Cluster** dialog, with **Copy information**.

**Metric servers** (`manage:cluster`). **Add server** points Proxmox at an external metrics server, with the fields of Proxmox's own editor: InfluxDB over UDP, or over HTTP or HTTPS with InfluxDB 2's organization, bucket and token; Graphite over UDP or TCP; and, from Proxmox VE 9.0, OpenTelemetry over HTTP or HTTPS, with its HTTP headers and resource attributes entered as JSON. A row's **Edit** changes everything but the name and type. The InfluxDB token and the OpenTelemetry headers are never shown, and left blank the stored ones stay; headers of `{}` remove them. Changing a server's address, port, protocol or path, or turning off certificate verification, asks for the token (or headers) again, so a secret someone else entered is never sent to a new address; an InfluxDB server over UDP sends no token and is not asked, and an HTTP(S) InfluxDB server with no token moves with **Remove the stored token**. The **Enabled** box in a row turns sending on and off. Proxmox tests the connection to an enabled server when it is saved, and to an OpenTelemetry server on every save, and saves nothing if that fails: save an InfluxDB or Graphite server disabled to keep the settings.

**Notifications** (`view:cluster` to read, `manage:cluster` to change; Proxmox VE 8.1 or later). Proxmox's own notification targets, the endpoints it sends its backup, replication and system messages through, as its Datacenter, Notifications panel lists them: **Enabled**, **Target name**, **Type**, **Comment** and **Origin** (Custom, Built-in, Built-in (modified)). They are not Nexara's alert channels, which are set up on the Alerts page ([Notification Channels](#notification-channels)). **Add** offers Sendmail, SMTP, Gotify and, from Proxmox VE 8.3, Webhook, each with the fields of Proxmox's own editor; a row's **Edit** changes one, **Test** sends a test notification through it after asking (it reaches whoever the target notifies), and **Remove** deletes a custom target, or **Reset** puts a modified built-in one back to its defaults; an untouched built-in one has neither. A failed **Test** of an SMTP or Gotify target shows its server's reply (an SMTP code or an HTTP status) or Proxmox's configuration or template error, or else only that it could not connect; a sendmail target's shows Proxmox's words, and a webhook's only that it failed. The reason is in Proxmox's system log. The editor reads the target afresh and sends only what changed, and a save made after someone else changed the configuration in Proxmox is refused: close the editor and open it again. Secrets are write-only: an SMTP password, a Gotify token and a webhook secret's value are never shown or filled in, and a field left empty keeps the stored value. Moving the address a stored secret is sent to is refused until the secret is entered again: an SMTP server, port or encryption, a Gotify server, a webhook's URL, headers or body, or the value of any one secret (then every stored secret is typed again). Turning off **Authenticate** on an SMTP target deletes its username and password. A webhook's headers and body can hold a credential inline, so reading one target for editing needs `manage:cluster`. Proxmox sends Gotify and webhook messages through the datacenter's **HTTP proxy** (**Options**) when one is set, so the proxy sees what a plain-HTTP target is sent, a secret included: use HTTPS targets.

Below the targets, **Notification matchers** route notifications to targets, with the columns **Enabled**, **Matcher name**, **Comment** and **Origin**, and the same **Add**, **Edit** and **Remove** (**Reset** for a modified built-in one). A matcher's editor has three tabs as Proxmox's: **General** (name, enabled, comment), **Match rules** and **Targets to notify** (at least one). Where every node of the cluster runs pve-manager 9.2.26 or later, the rules are Proxmox's rule tree: a group (all, at least one, or exactly one sub-rule matches), **Always match**, or a field, severity or calendar rule, each with **Invert**; an existing matcher built of the older match options opens as the equivalent tree, and saving a changed tree replaces those options. Before that the rules are the flat match options, with **Match if** all, any, not all or none of the rules matching. A field rule matches exact values or a regular expression, and offers the fields and values Proxmox knows (notification types, job ids and node names) while accepting any text; a calendar rule takes a calendar event, or the builder's weekdays and time range. A matcher whose expression the editor cannot show says so: change it in Proxmox.

---

## Your Account

The user menu (your name, top right) holds **Profile**, **Security**, **API keys**, **What's new**, **About**, **Sign out** and **Sign out all devices**.

**Profile** shows your email, role, sign-in method, 2FA status and join date. A local account can change its **Display name** and use **Change password**: 8 to 72 characters with an upper-case letter, a lower-case letter, a digit and a special character. Changing it ends every session; an API key is not affected. Five wrong current passwords within 60 minutes, here and at Enable 2FA together, lock both for 30 minutes on that sign-in; signing in again starts afresh.

**Security** has [two-factor authentication](#two-factor-authentication-totp) and **Active sessions**: each sign-in's device and address, when it was last active and **This device**. **Revoke** ends one, and asks first for your own. That sign-in is refused at its next request. Once an hour Nexara deletes the records of sessions that have expired.

An account that can manage users and roles and has no second factor is recommended to add one: a note on **Security**, and a dot beside it in the user menu, until 2FA is on or the note is dismissed (in that browser). Nothing requires it.

**Sign out all devices** asks first, then ends every session, and each is refused at its next request. An API key is not affected.

### API Keys

**API keys** → **Create API key** takes a name and an expiration (**Never**, **30 days**, **90 days** or **1 year**; through the API, from an hour to 100 years) and shows the key once. Send it as `Authorization: Bearer nxra_…`.

- It acts with its owner's permissions as they are at each request, and stops working if the owner is deactivated.
- It survives a password change and **Sign out all devices**, so revoke it yourself if it may have leaked: **Revoke** → **Revoke key**. A revoked key stays on record, folded under **Show revoked** in the list.
- It cannot change its owner's credentials or end their sessions: change-password, the two-factor routes, sign-out-all, ending a session and creating another key answer 403.
- Creating one needs a global `manage:api_key`, which every built-in role holds. An account holds at most 25 unrevoked keys, expired ones counted. `manage:user` lists and revokes other users' keys through the API (`/api/v1/admin/api-keys`).
- In the audit log, what a key does is recorded under its owner, and each entry made by a request that used the key carries `api_key_id` in its details: the key's `id` as `GET /api/v1/api-keys` returns it. Entries that background code writes later (a migration's own progress and failure entries, DRS moves, scheduled and collector entries) do not carry it, and ordinary reads are not audited at all. The key's `last_used_ip` and `last_used_at`, in the same list, hold the address and time of its most recent request only, as Nexara sees the address (the proxy's, unless `TRUSTED_PROXIES` is set).

For a script that should not depend on your account, use a key of a [service user](#service-users) instead.

**API reference** on that page opens the live catalog of every route, with its permission and parameters, for any signed-in user.

---

## User Management

Navigate to **Admin > Users** to manage user accounts.

### Creating Users

The **first** user self-registers via the registration page and is automatically promoted to Admin — that is the install bootstrap. After that, self-registration is closed: only an administrator can create accounts.

To add a user, go to **Admin > Users** and click **Create user**, then supply an email, a password, an optional display name and a **Role**: **Viewer**, given globally, which reads every cluster, guest and user, or **No role (portal only)**, for a customer, who needs none. Invite a customer from the guest's **Portal** tab instead where you can. Assign anything more from the user's role dialog.

Creating a user takes the `manage:user` permission, which the Admin role carries. Until this release it took the legacy `role` field being `admin`, which only the first user had, so someone granted the Admin role got 403 *Only admins can register new users*.

### Service Users

A **service user** is an account for a script or an integration. It has roles and API keys, but no email address, password or two-factor setup, and nobody can sign in with it, so its keys do not depend on a person's account and the audit log names the service user for what they do.

1. On **Admin > Users**, under **Service users**, click **Create service user**
2. Give it a **Name** (lowercase letters, digits, dots, dashes and underscores; it cannot be changed later), an optional **Display name**, and a **Role**: **Viewer**, given globally, or **No role**
3. Its **API keys** dialog opens: click **Create API key** and copy the key, which is shown once. Keys work as described under [API Keys](#api-keys)
4. For any other role, click **Manage roles** on its row, as for a user

The list shows how many of its keys work now and when one was last used. **API keys** on a row adds or revokes keys at any time; to replace one, create the new key, switch the script over, then revoke the old one. **Active** turned off refuses all its keys at once, and turned on again lets them work again. **More > Delete service user** removes the account with its keys; as for a person, it is refused once the account has created an alert rule, a report or another record that names it ([below](#managing-users)). Its audit entries stay but no longer show its name, so deactivate it instead when you want to keep that.

A role you give or take away applies at once to the keys it already has, whoever holds them. Its keys also keep working when the administrator who created them leaves or is deactivated: the audit log says who created each one, so revoke those you do not trust.

Creating and managing service users takes `manage:user`. Creating a key for one that holds a role other than Viewer also takes `manage:role`, since whoever has the key acts with that role. A key cannot create keys, its own service user's included: that takes a signed-in administrator. A service user cannot be invited to the [self-service portal](#self-service-portal). The audit log records `service_user_created`, and `api_key_created` naming the service user.

### Managing Users

From the Users page, administrators can:

- **View** all registered users with their roles, auth source, and 2FA status. The Roles column lists global roles only, so a user who holds only cluster-scoped roles reads "No roles"
- **Active** — a switch that deactivates the account, without asking: it ends the user's sessions and refuses their API keys at once, and a browser they are signed in on is signed out at its next request. Your own is greyed out (you cannot switch off your own), but nothing stops the last administrator being deactivated by another
- **Manage roles** — opens the user's role dialog
- **Edit** — changes a local account's **Email**, the address they sign in with and where password links go. Saving ends every session of the account and stops any set-password or password-reset link sent before; the password and two-factor setup stay. The address is a plain one, ASCII with no display name (an international domain in its `xn--` form), here and when creating a user. An account with no password yet needs a new invite from the guest's **Portal** tab. A directory or single sign-on account's address is changed at its provider. The person keeps their machines, people and API keys, so to give a machine to someone else, change its owner instead. On top of `manage:user`, another user's account needs `manage:role` when it holds any role, and, when it is a portal account, `manage:portal` everywhere plus view, execute, console, manage and delete on the guest's kind at each of its machines' clusters, since the new address can take over the account. Your own needs only `manage:user` and a sign-in, not an API key. Report schedules and notification channels keep the addresses typed into them: change those there. The audit log records `user_email_changed` with the old and new address
- **Portal** badge — the account owns or belongs to a machine in the [self-service portal](#self-service-portal). Giving it its first role asks you to confirm
- **More > Reset 2FA** (offered for a user with 2FA on) — remove a user's TOTP enrollment if they lose access to their authenticator. It also signs the user out everywhere: every session ends, and a sign-in waiting for its code has to start again. The user's API keys are left as they are
- **More > Delete user** — removes the account; what it did [stays under its name](#tasks--audit-log). The alert rules, channels, maintenance windows, reports, rolling updates and imports it created stay and keep working, but no longer name who made them. A report schedule it was the last to save starts no run until someone saves it again
- Deleting the owner of a [portal](#self-service-portal) machine lists the machines it owns and offers **Detach and delete**: the machines are detached with the account (everyone on them loses portal access, the guests are not touched, and their history stays). It needs portal management, and view on the guest's kind, at each machine's cluster; when the account owns a machine you cannot manage, someone who can must detach it first. To keep a machine in the portal, change its owner first
- Deleting any account also takes it off the portal machines it is a member of, as **Remove** on the guest's **Portal** tab would; each machine's history records it
- Your own row has no **More** menu: the server refuses its resets and **Delete user** on your own account. Turn your own 2FA off with **Disable 2FA** instead

There is no way to reset someone's password from the UI or API: the server's `reset-password` command does it, see [Recovering a forgotten password](#recovering-a-forgotten-password).

**Failed sign-ins lock the address for a while.** Ten failed password sign-ins with one email address within 15 minutes, from any number of client addresses, lock signing in with that email address for 15 minutes: the sign-in page says *Too many failed sign-in attempts* and how long is left, even for the right password, and the lock ends by itself. Local and LDAP accounts count alike, and an email address that matches no account is locked the same way. Spaces, case and fullwidth forms of an address count as one. A directory entry has a count of its own too, whichever of its names was typed — a uid, a mail address, a `sAMAccountName` or a UPN — so ten failures spread over its names lock it the same way, and a failure typed as any of them is audited under its account. A successful sign-in clears the count it was counted in; single sign-on is not affected. A browser that has signed in with an address before, within the last 90 days, keeps a count of its own for it, so a lock set off from elsewhere does not keep that browser out, and ten failures from it lock only it. A password change, **Sign out everywhere** or deactivating the account makes every browser start again, and so does rotating `JWT_SECRET`; a password changed in the directory does not, so use **Sign out everywhere** after one. The audit log records `login_locked` (with `"budget": "device"` when only one such browser is locked, and `authenticator` or `recovery_code` for [wrong 2FA codes](#login-with-2fa)) and, at the first sign-in attempt after a password lock ends, `login_lock_released`; a lock you did not expect is worth a look at the audit log's addresses. When Nexara cannot reach Redis the lock is not enforced, and its log says so.

Each failed password sign-in of an account is in the audit log as `login_failed`, under the account, with the client address and a reason: `wrong_password`, `account_disabled`, `sso_only_account` or `directory_rejected`. One with an email address that matches no account names no account and nothing that was typed, since a password typed into the wrong box would otherwise land in a log every Viewer can read: it is `login_failed_unknown_account`, at most one a minute per client address, with the number of such failures that address made in its previous minute of them. While Redis is unreachable these are not written.

### Auth Sources

Each user has an auth source:
- **local** — email + password stored in Nexara
- **ldap** — authenticated against LDAP/Active Directory
- **oidc** — authenticated via OIDC/SSO provider
- **service** — a [service user](#service-users), which has API keys and never signs in

LDAP and OIDC users are provisioned automatically (JIT) on first login. **Create user** always makes a local account, so a single-sign-on account cannot be created ahead of its first sign-in: turn on **Auto-provision users** in the OIDC configuration before people first sign in, or an identity with no account is refused. An existing local account with the same address is never taken over, with one exception: an account a portal invite created that has not set its password yet, and that holds no role, becomes the directory or SSO account at that first sign-in (for SSO, only when the provider marks the address verified), keeping its portal machines; its set-password link stops working, and the audit log records `pending_account_adopted` under it.

The local sign-in form cannot be turned off, whatever providers are configured. Keep at least one local Admin account with [two-factor authentication](#two-factor-authentication-totp) on, to sign in when the directory or the provider is down or misconfigured.

### Recovering a forgotten password

A local account whose password is forgotten, even every administrator's at once, gets a new one from the `reset-password` command in the Nexara container:

```bash
docker exec -it nexara /nexara reset-password admin@example.com
```

It asks for the new password twice without showing it, or reads one line when the password is piped in (`docker exec -i`). The password must meet the rules of **Change password** ([Your Account](#your-account)). The reset ends every session of the account, lifts its [sign-in lock](#managing-users) and is recorded in the audit log as `password_reset_cli`, by the system account, and forwarded to [syslog](#forwarding-to-a-siem) when forwarding is on. It ends by saying what it did, and how many of the account's API keys still work: they survive a reset. When the container is not running, `docker compose run --rm nexara reset-password admin@example.com` does the same.

- `--disable-2fa` also removes the account's two-factor authentication and recovery codes, for an account whose authenticator is lost too (recorded as `totp_admin_reset`).
- `--activate` also reactivates a deactivated account (recorded as `user_updated`). Without it, a deactivated account is refused. Reactivating it makes its API keys work again, so add `--revoke-api-keys` unless you trust every one of them.
- `--revoke-api-keys` also revokes every API key of the account (recorded as `api_keys_revoked_all`). Use it when the account may have been taken over.

LDAP and single sign-on accounts are refused: their password is reset in the directory or at the identity provider. So is a service user, which has none. To set a password by hand in the database instead, see [Reset admin password](installation.md#reset-admin-password). Do not delete rows from `users` to bring back the first-run setup, because other records reference them.

---

## RBAC Setup

Nexara uses role-based access control with granular permissions. Navigate to **Admin > Roles**.

### Built-in Roles

| Role | Description |
|------|-------------|
| **Admin** | Every permission |
| **Operator** | Everything except users and roles (which it cannot even read), SSH credentials, settings and Proxmox access writes. On alerts, notification channels, maintenance windows, reports, CVE scans, certificates and guest tools it can read but not manage, though it can acknowledge alerts, generate reports and delete clusters |
| **Viewer** | Every `view:*` permission, the user list and role list included, plus `manage:api_key` |

Built-in roles cannot be edited or deleted.

### Custom Roles

1. Click **Create role**
2. Enter a role name and description
3. Tick permissions in the matrix
4. Click **Create role** (**Save changes** when editing)

A change takes effect at each holder's next request: saving or deleting a role, and assigning or revoking one, clear the cached permissions of the users it touches. Nexara caches each user's permissions for 5 minutes, so if that clearing fails (Redis is unreachable; the log says so), a revoked grant can keep working until the cached entry expires.

### Permission Format

Permissions follow the pattern `action:resource`. Examples:

| Permission | Description |
|------------|-------------|
| `view:cluster` | View clusters |
| `manage:cluster` | Create, update clusters; create, change and delete the resource mappings used for [device passthrough](#device-passthrough) — a PCI mapping can name any device of a node, its own disk and network controllers included |
| `delete:cluster` | Delete clusters |
| `manage:vm` | Create, update VM configuration |
| `execute:vm` | Start, stop, snapshot VMs |
| `manage:migration` | Create, execute, and cancel migration jobs, which is what the **Migrate** button does |
| `console:vm` | Open VM consoles |
| `console:container` | Open container consoles |
| `console:node` | Open node shell consoles (a login prompt on the Proxmox host) |
| `console:pbs` | Open a PBS server's shell (a login prompt on the PBS host), see [PBS Shell](#pbs-shell) |
| `view:audit` | View audit log |
| `manage:alert` | Create and manage alert rules |
| `manage:user` | Create, update, delete users |
| `manage:role` | Create, update, delete roles and assignments |
| `manage:access` | Change Proxmox users, groups, roles, permissions, tokens and realms ([Proxmox Access Control](#proxmox-access-control)). Admin-equivalent: it can mint a Proxmox VE token with the Administrator role and, with `manage:pbs`, a PBS token with `Sys.Audit` on `/access/domains`, which reads an OpenID realm's client key from PBS directly |

Note that acting on a guest and configuring it are separate: starting, stopping
and snapshotting a VM is `execute:vm`, while editing its hardware or creating it is
`manage:vm`. Importing one creates it, so an import needs `manage:vm` too, besides
`manage:vm_import`. The **Migrate** button creates a migration job, so it needs
`manage:migration`; `execute:vm` covers only the API's direct migrate route.

The complete catalog is whatever **Admin > Roles** lists — it is seeded from the database, so the role editor is always the authoritative list.

> **Console access is not implied by `view:*`.** Opening a shell or console
> requires the dedicated `console:*` permissions, which the built-in Admin
> and Operator roles hold. The built-in Viewer role deliberately does not —
> a read-only account cannot open a node shell or a guest console.
> To build a "viewer plus consoles" role, grant `console:vm` /
> `console:container` (and `console:node` only if node shells are intended)
> alongside the view permissions. A node shell opens at the host's login
> prompt: Proxmox logs a shell straight in as root only for `root@pam` itself,
> and Nexara connects with an API token, whose identity is
> `user@realm!token` — never `root@pam`, even for a token `root@pam` owns.

### Assigning Roles

1. Go to **Admin > Users**
2. Click **Manage roles** on a user's row
3. Choose from **Select a role...** and click **Assign**, once for each role
4. Permissions are the union of all assigned roles

Every assignment carries a **scope**: `global` (all clusters) or `cluster` (one cluster); nothing narrower exists, so a node, pool, folder or guest cannot be granted on its own. Permissions only add up: there are no deny rules, so one role cannot take away what another grants. A global grant covers everything; a cluster-scoped grant covers only that cluster, and list views follow it — alert rules, migration jobs, report schedules and runs, task history and audit entries are all filtered to the clusters the caller can reach, so a scoped user sees a smaller, complete list rather than a full one with holes in it.

The role dialog assigns global scope only. To scope a grant to one cluster, use the API:

```bash
curl -X POST https://nexara.example.com/api/v1/rbac/users/$USER_ID/roles \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"role_id":"'$ROLE_ID'","scope_type":"cluster","scope_id":"'$CLUSTER_ID'"}'
```

The assignment's scope shows next to the role name in the user's role dialog; it says `cluster`, not which one. A route that belongs to no one cluster never accepts a cluster-scoped grant, and an account that signs in through LDAP or OIDC loses cluster-scoped and hand-assigned roles at its next sign-in ([see below](#how-ldap-login-works)).

**What a role is offered.** The interface shows an action only to a role that holds the permission its route takes, at the scope the route checks: a button, menu item or tab a role cannot use is not shown, and a settings form it cannot change is shown read-only. Where the edit dialog is the only place an object's settings are shown (a store's configuration, a PBS server, an SDN zone, VNet, subnet, controller, IPAM or DNS, a network interface, a firewall template's rules), such a role gets **View** or **Configuration** in place of **Edit**, opening the same dialog with every field disabled and no Save. A grant on one cluster counts for an action on that kind of object anywhere in the interface, which is as close as the browser can tell; an action that belongs to no cluster, such as the admin pages, API keys, notification channels and the dead-letter queue, Add cluster, a standalone PBS server, or an alert, rule or Veeam job with no cluster, is offered only to a holder of the permission across the whole install. An instruction that asks for a step the role cannot take, such as an empty state saying to add a cluster, is shown only to a role that can.

---

## Proxmox Access Control

A cluster's **Configure** → **Access control** manages its **own** Proxmox users, API tokens,
groups, roles and ACL entries, so you do not have to leave for the Proxmox UI.

This is not Nexara's RBAC. The two are separate systems:

| | Nexara RBAC | Proxmox access control |
|--|--|--|
| Governs | who can do what **in Nexara** | who can do what **on the cluster** |
| Subjects | Nexara users (local, LDAP, OIDC) | PVE users and API tokens |
| Where | Nexara's database | `/etc/pve/user.cfg` on the cluster |
| See | [RBAC Setup](#rbac-setup) | this section |

### Permissions

Reads need `view:access` (Admin, Operator and Viewer by default). Writes need
`manage:access`, granted to **Admin only**.

That asymmetry is deliberate: `manage:access` can mint a PVE token holding the
**Administrator** role, which is full control of the cluster *and* a way out of
Nexara's own RBAC — the holder could take the token and drive Proxmox directly,
with no Nexara permission check in the path. Granting it to Operator by default
would make Operator silently equivalent to Admin.

What Nexara can actually do is bounded by what the cluster's stored credential is
permitted to do. `GET /api/v1/clusters/{cluster_id}/access/permissions` (`view:access`) reports
exactly that, and **Access control** uses it to mark what it cannot change as read-only; check it first when
an action fails with a Proxmox-side error rather than a Nexara 403.

### What You Can Manage

- **Users** — `name@realm`. **Create user** follows Proxmox's Add User dialog: a user name and a **Realm**, a password (with confirmation) for the `pve` realm only, from Proxmox VE 8.3 of 8 characters at least, **Groups**, **Expire** (empty never expires), **Account enabled**, first and last name, e-mail and comment. **Edit** changes the same fields except the name and password; it sends only what you change, groups as the whole membership. The list shows each account's realm, expiry, name and TFA, and an account past its expiry as **Expired**. Deleting a user takes **every API token it owns** with it; that is Proxmox behaviour, not Nexara's
- **API tokens** — **Create token** and **Edit** follow Proxmox's token dialog: Token ID, **Privilege separation** (ticked), **Expire** (empty never expires) and comment; Edit sends only what you change, and an emptied comment is kept by Proxmox VE before 9.1. **Regenerate** needs pve-manager 9.1.10 or later on every node and is disabled otherwise; delete the token and create it again instead, then grant its permissions again. From pve-access-control 9.2.1, regenerating a token, or creating or saving one without privilege separation, needs `Permissions.Modify` on `/` and `Realm.AllocateUser` on the owner's realm for Nexara's token, its own user's tokens included; the dialogs warn when it lacks them. Under a datacenter token policy (Proxmox VE 9.2.31; set under **Options** → **General** → **API token policy**, see [Pools, Replication and Cluster Options](#pools-replication-and-cluster-options)), read each time the dialog opens, it follows the policy as Proxmox's does: a required expiry is asked for; a maximum lifetime caps the expiry and starts it on the day the maximum ends, by Nexara's clock (with *default to maximum lifetime* it may be left empty), and under a day it is asked in seconds, starting ten minutes inside it; required privilege separation is locked on; and where expiries may not be extended an Edit cannot move one later or remove it, unless the policy allows it with **Regenerate secret**, which then also issues a new secret. Revoke deletes the token. The **API tokens** view lists every user's tokens in one table, as Proxmox's does, with the same actions, and its Create picks the user
- **Permissions** — a user's or a token's button shows what it may do, path by path, as Proxmox's Permissions window does. Proxmox answers it only when Nexara's token holds `Sys.Audit` on `/access`, except for that token itself, so without it the button is disabled
- **Two factor** — a list of the second factors Proxmox shows Nexara's token (from Proxmox VE 8.0): user, enabled (**Locked** where Proxmox shows it), type, created and description, never a key or a code. Proxmox refuses a token any change to a second factor, so there are no buttons; use Proxmox's own GUI for that. Any Nexara role with `view:access` (Viewer and Operator by default) sees which second-factor types each user has, as Proxmox's auditor role does; with neither `User.Modify` nor `Sys.Audit` on `/access/groups` Nexara's token sees only the users of the groups it holds one on, and the view says so. A user's TOTP or second factors locked after failed codes show as locked in **Users**, where **Unlock TFA** (with `manage:access` and `User.Modify` for Nexara's token) asks Proxmox's question first, then clears the lock and is audited.
- **Groups** — so an ACL can name a set of users rather than one
- **Roles** — the table lists every role's privileges, built-in ones too, as Proxmox's Roles view does (the count is the cell's tooltip). Built-in roles are read-only; custom ones can be created and edited
- **ACL entries** — grant a role to a user, token or group on a path (`/vms/101`, `/storage/local`, `/` for the whole cluster), with optional propagation. The path and token fields suggest what the cluster has, as Proxmox's picker does (the fixed paths, each node and its certificates from 9.2.26, guest, storage, pool and SDN zone, `/sdn/fabrics` from 9.0), and still take a typed path. A guest's and a store's **Permissions** tab, and a **Permissions** button on each row of Configure → Resource pools and of the SDN zones (`view:access`), show the entries on exactly that path, with Grant fixed to it (no Path or Propagate). Grant is offered without `Permissions.Modify` too: Proxmox lets `VM.Allocate`, `Datastore.Allocate`, `Pool.Allocate` or `SDN.Allocate` on a path change that path's ACL, for roles the token holds itself, and refuses the rest in its own words.
- **Realms** — **Add** (Active Directory, LDAP or OpenID Connect Server), **Edit** and **Remove** follow Proxmox's realm dialogs and need `manage:access` and, for Nexara's token, `Realm.Allocate`, which no bundled Proxmox role except `Administrator` carries; without it the list is read-only. **Edit** also opens `pam` and `pve` (Default, TFA, Comment); those two are never removed. The TFA of a realm is none, OATH/TOTP or Yubico. An edit sends only what changed. The bind password, an OpenID client key and a Yubico API key are write-only: Proxmox keeps them, no screen, log or History row shows them, and an edit that leaves one empty keeps the stored one (an OpenID realm's **Remove the stored client key** removes its key). A stored credential only goes to the address it was saved for, so moving an LDAP or Active Directory realm's server, fallback, port, mode, certificate check or bind user asks for the bind password again (or removes it when no bind user is left), a new OpenID issuer for the client key (or its removal), and a new Yubico URL for its API key; the server refuses it otherwise and records the refusal. Proxmox never says whether a bind password is stored, so one is assumed. **Check connection** (Proxmox VE 8.1) binds to the directory on save, so a wrong server or password is refused with Proxmox's own words. Moving to plain LDAP, or turning certificate verification off, asks for an acknowledgement first. A save after the realms file changed meanwhile is refused with a note to reload. **Remove** asks you to type the realm's name (Proxmox keeps the realm's users, who can no longer sign in), and removing the realm of the user Nexara's own token belongs to asks for the override first. OpenID groups and the userinfo query need Proxmox VE 8.4, **Audiences** 9.2. **Sync** (on an LDAP or Active Directory row, `manage:access`; Nexara's token needs `Realm.AllocateUser` on the realm and `User.Modify` on `/access/groups`) starts Proxmox's realm sync as a task: **Preview** only reports what would change, **Sync** does it. A preview's log lists the directory's users, so reading it needs `manage:access` too, not only the permission to read tasks. **Scope**, **Enable new** and **Remove vanished** start from the realm's own defaults, and what is shown is what is sent, so a sync never applies defaults you did not see. A sync that removes anything asks first. Any real sync of the realm of the user Nexara's own token belongs to, and a groups sync of a realm whose groups hold that user, is refused until you type the realm name, whatever Remove vanished says: the sync overwrites the user's enable and expiry and replaces group members, so the token could stop working. A realm Nexara cannot read refuses the sync, and so does one with no scope set. **Details** shows a realm's settings under the labels of Proxmox's realm editor for its type, to every holder of `view:access`; its bind password, client key and Yubico API key are kept by Proxmox and never shown
- **Realm sync jobs** (under the Realms, Proxmox VE 8.0) — a scheduled sync of an LDAP or Active Directory realm, with Proxmox's columns (**Enabled**, **Name**, **Realm**, **Schedule**, **Next Run**, **Comment**; a disabled job is dimmed) and **Add**, **Edit**, **Remove** and **Run Now** (`manage:access`; Nexara's token needs `Realm.AllocateUser` on the realm and `User.Modify` on `/access/groups` to add or change one). The schedule is built as a backup's is, with the same simulator. A new job starts from the realm's own sync defaults; the realm is fixed once the job exists. **Run Now** sends the job's own scope, **Enable new** and **Remove vanished** to the realm's sync, as a task. A job that removes anything asks first, as a sync does. A job that is enabled runs on its own, so one for the realm of the user Nexara's own token belongs to, or a groups sync of a realm whose groups hold that user, asks you to type the realm name before it is saved, as a sync does: it could stop the token working. So does a sync, or a job, that removes what vanished and would reach another realm: Proxmox takes a realm's users and groups by the `@<realm>` and `-<realm>` endings of their names, and before libpve-access-control 9.2.4 reads a `.` in the realm name as any character, so a sync of users can reach another realm's users (`p.m` reaches `pam`, `root@pam` among them) and a sync of groups another realm's groups (`ldap` reaches `test-ldap`'s); Nexara reads the cluster's realms and groups to tell.

### Token Secrets Are Shown Once

Minting a token returns its secret exactly once. Proxmox has no read-back
endpoint, so there is nothing for Nexara to re-fetch. The secret is **never**
written to the audit log and **never** persisted — note that `view:audit` is held
by every built-in Viewer, which makes an audit row exactly the wrong place for a
credential.

If you lose a secret, regenerate it rather than looking for it anywhere.

### Nexara Will Not Quietly Cut Its Own Connection

Deleting or regenerating the token Nexara authenticates with — or deleting the
user that owns it, which takes its tokens along — returns **409** with an
explanation rather than proceeding. So does editing that user so as to
**disable** it, give it an **expiry**, or **change its groups**: Proxmox checks
the owning user whenever it verifies a token, and a token's permissions can come
through that user's groups. So does editing that token to give it an
**expiry** (any value but 0, which means never) or to turn its **privilege
separation on**: an expired token is refused,
and a separated token holds only the permissions granted to the token itself, and
never more than its user holds, so turning separation on can only take
permissions away.

`root@pam` is the exception: it has no Delete button, and a `DELETE` for it is refused with 409 whatever `force` says. Proxmox's own console offers no Remove for it either, and deleting it erases its second factors, API tokens, group memberships and ACL entries. Edit is still offered.

It warns rather than blocking outright: an operator rotating credentials by hand
has a legitimate reason to do exactly this, and a hard block would just send them
to the Proxmox UI to do it less safely. Append `?force=true` to proceed. A
delete, a regenerate or a disable cuts Nexara off at once, and an expiry does
when it arrives; a group change, or privilege separation turned on, can take away
permissions the token relies on. The cluster then shows as unreachable, or fails
some actions with permission errors (403), until you update its credentials in
Nexara or, for an edit, undo it in Proxmox. The audit log's `forced` is true for
a delete, a regenerate or a guarded edit sent with `force=true`, on any account,
so it alone does not mean the account was Nexara's own; a forced edit the guard
does not cover (a comment-only edit, a token expiry of 0, privilege separation
turned off) records `forced: false`. A user edit's entry also shows which of
enable, expiry and groups it set, and a token update's shows the expiry and
privilege separation it set.

When Nexara cannot read the cluster's own record to check whether the credential
is its own, it refuses the guarded change without sending anything to Proxmox, so
nothing changes: **500** (try again), or **404** if the cluster no longer exists.
A request with `?force=true` skips the check. Neither is a **409**, so the UI
reports an ordinary failure and does not offer the override.

The UI puts each override behind a type-the-name confirmation whose title says
what it confirms — "Deleting this user can cut off Nexara's access" (button
**Delete user**), "Revoking this token can cut off Nexara's access" (**Revoke
token**), "Regenerating this token can cut off Nexara's access" (**Regenerate
token**) and, for an edit, "Saving this edit can cut off Nexara's access"
or, of a token, "Saving this token can cut off Nexara's access" (**Save
anyway**). Type the user id — the full `user@realm!token` id for a
token, or for a realm sync the realm name — to enable the button. An edit sends only the fields you changed, and
**Save anyway** re-sends exactly the edit that was refused, with
`?force=true`; Cancel or Escape on that dialog goes back to the form with the
edit intact. While a delete, revoke, regenerate, token save or forced save is
being sent, its dialog stays open and cannot be dismissed until the request
settles.

The guard is narrow on purpose — it fires only for the specific credential this
cluster authenticates with, and only for changes that could actually break it.
Edits that cannot affect an API token (comment, e-mail, names, the two-factor keys
field) are not guarded, because making every edit to `nexara@pve` demand a force
flag would train operators to pass it reflexively. The same goes for a token's
comment, an expiry of 0 and privilege separation turned off.

### Nor Quietly Narrow What Its Token May Do

Four more changes leave the token in place but can take away what it may do,
and get the same **409**, override and `forced` audit flag:

- a **permission grant or revoke** for the token, its user or a group the user
  is in. A grant counts as well as a revoke: a deeper entry replaces what is
  inherited, and NoAccess cancels every other role;
- **deleting a group** the token's user is in (Proxmox deletes the group's
  permission entries with it);
- **editing a role** granted to the token, its user or one of the user's groups,
  when the edit removes a privilege the role has. Adding privileges is not asked
  about;
- **deleting such a role**.

This follows how Proxmox works out a token's permissions: a token without
privilege separation holds its user's, which come from the user's own entries
and its groups'; a separated token holds only what both it and its user hold.
For a token of `root@pam`, which holds everything, only entries for the token
itself count. The check is broader than exact in a few ways, so it can ask when
nothing would in fact change: it does not compare paths, it does not read
whether the token is separated, and a role edit that removes any privilege
counts, needed or not. A change that names none of these is never asked about, a change to a resource pool's members included, though a pool's entries apply to its members: a guest added to a pool where Nexara's token, its user or one of the user's groups holds NoAccess is cut off from the token without a question. A pool's other roles only add to what the token holds.

If Nexara cannot read the permission list, the group or the user it needs to
check (for example because its token may not see them), it asks too, with a
**409** that says it could not check, rather than letting the change through
or refusing it outright. The override dialogs are titled "Granting this can cut
off Nexara's access" (**Grant anyway**), "Revoking this can cut off Nexara's
access" (**Revoke**), "Deleting this group can cut off Nexara's access"
(**Delete group**), "Saving this role can cut off Nexara's access" (**Save
anyway**) and "Deleting this role can cut off Nexara's access" (**Delete
role**); type the subject, group or role named to enable the button.

---

## Authentication Providers

### LDAP / Active Directory

Navigate to **Admin > LDAP** to configure LDAP/AD authentication. Only one enabled configuration is used: with several enabled, sign-in uses the oldest (the first created).

#### Setup

1. Click **Add configuration**
2. Choose a **Directory type** preset, name it, and turn on **Enabled** (off by default)
3. Configure connection:
   - **Server URL** — `ldaps://ad.example.com:636`, or `ldap://ad.example.com:389` with **StartTLS**. The two do not mix: port 389 closes an `ldaps://` connection, and the form warns of it. A plain `ldap://` URL sends passwords in the clear, so saving it asks for confirmation (**Save without encryption**)
   - **Skip TLS verify** — accepts any certificate. For a directory whose certificate your own CA issued, or a self-signed one, [import it](#trusted-ca-certificates) instead
   - **Bind DN** — service account DN (e.g., `cn=nexara,ou=services,dc=example,dc=com`)
   - **Bind password** — service account password (encrypted at rest)
   - **Test connection** — tries the settings on the page, before or after they are saved; see below
4. Configure user search:
   - **Search base DN** — search base (e.g., `dc=example,dc=com`)
   - **User filter** — filter template, where `{{username}}` is what the user typed at sign-in: an address, or an account name such as a `sAMAccountName` or `uid` when the filter matches on one, as the Active Directory preset's `(|(sAMAccountName={{username}})(userPrincipalName={{username}})(mail={{username}}))` does. A sync searches each account with the name it last signed in with, and accepts the entry it finds only when the entry's address is the account's: a name the directory has since given to someone else counts as missing (an entry with no address leaves the account as it is). An account that has not signed in since this release is searched by its stored address only when the filter matches the **Email attribute** against `{{username}}` (such as `(mail={{username}})`); with any other filter it is left as it is, counted as *not signed in since upgrade*, until its next sign-in
   - **Email attribute** and **Display name attribute** (e.g., `mail`, `displayName`)
5. Configure group mapping (optional):
   - **Group search base DN** — where to search for groups; left empty, no groups are read
   - **Group filter** — filter for group membership (e.g., `(member={{userDN}})`)
   - **Group-to-role mapping** — map a group's **full DN**, as the directory returns it, to a Nexara role
   - **Default role** — what a user gets when no group matches. Left at no default, a new user has no permissions at all. A role that an LDAP or OIDC config names as its default cannot be deleted until the config names another; a mapping whose role was deleted assigns nothing (the log says so), so its users get the default role
6. Click **Create**

Changing the **Server URL** of a saved configuration requires entering the **Bind password** again. The stored password is only ever sent to the address it was saved for, so a save that changes the URL and leaves the password blank is refused (*Changing the server URL requires re-entering the bind password*), audited as `ldap_credential_redirect_refused`, and changes nothing. Any other edit may leave the password blank to keep the stored one, and a configuration with no stored password (an anonymous bind) can change its URL freely. Any difference in the URL counts, a trailing slash included.

**Test** connects and binds with the settings on the page as they are, saved or not, and with a test username also searches for that person. It stores nothing. Left blank, the **Bind password** is the stored one, which goes only to the address it was saved for, so testing another **Server URL** needs it typed; a test that uses it is audited as `ldap_config_tested`. A test without encryption or certificate checking asks first, as a save does. **Sync now**, in the **Sync** section, appears once the config is saved, and uses the saved values. When a sync stops, the audit log says what kind of failure it was and the server log (**Admin > Logs**) the exact error.

> **StartTLS and `ldaps://` both check the certificate** against the host in the Server URL, unless **Skip TLS verify** is on. Use the name the certificate was issued for, not an IP address it does not list.
>
> **Sync.** The config sign-in uses (the oldest enabled one) is synced every **Sync interval** minutes, 60 by default; 0 turns the scheduled sync off. **Sync now** syncs any saved config at once. One sync of a config runs at a time: Sync now answers that one is already running, and a scheduled sync waits for the next minute. A sync disables a user only when the directory answered the search and did not return them, and ends their sessions — but when every account whose search answered is missing, or more than half of them and at least three, it changes nothing at all. A mass miss is a wrong user filter, search base DN or bind account read access far more often than people leaving, so the sync is recorded as failed (`too_many_missing`, with the counts) and **Sync now** says what to check. When the people really have left, **Sync now** offers to deactivate them anyway: confirm the prompt that names how many accounts, and the sync runs again and deactivates them, so they can no longer sign in (if a different number is missing by then, it stops and asks again with the new count). The audit row of that sync records `mass_miss_acknowledged` and the count you confirmed. No sync ever deactivates the account of the administrator running it, or the last active account that holds `manage:user` globally: those stay active, are counted as *kept active* (and skipped) in the result and as `kept_active` in the audit row, and are yours to deactivate by hand. The scheduled sync never deactivates past the rule; a search that fails leaves the user as they are (counted as skipped), and a directory that cannot be reached or bound to stops the sync with nobody disabled. A later sync re-enables a user a sync disabled once the directory has them again, but never someone you deactivated by hand, which includes every LDAP user that was inactive before the upgrade to this release. Scheduled syncs are audited as `ldap_sync` by the system account. The [Activity panel](#the-activity-panel) shows one only when it disabled or re-enabled someone, or when it failed: a failing sync shows once, again if it fails another way, and once more when it works again.
>
> **Test** with a test username also says whether the directory gives entries a stable identifier (`entryUUID` on OpenLDAP and 389, `objectGUID` on Active Directory). A directory that has neither works as before, by sign-in name and address only.

#### How LDAP Login Works

1. User enters their email and password on the login page
2. Nexara looks the address up locally first, ignoring case (an exact spelling wins; two accounts that differ only by case are kept apart, each signing in with its own spelling). A directory user is not provisioned when another account has their address in another case:
   - **no local user** — and LDAP is enabled: the credentials go to LDAP, and a successful bind provisions the account (JIT)
   - **local user with `auth_source=ldap`** — the credentials go to LDAP
   - **local user with `auth_source=local`** — the password is checked against the stored hash and LDAP is never contacted, so a local account shadows a directory account with the same address. A portal invite's account that has not set its password yet counts as no local user

   The password is only ever sent to the directory on the first two paths — a local account's password never leaves Nexara.
3. If no local account existed, one is JIT-provisioned with `auth_source=ldap`; a portal invite's account that has not set its password yet, and holds no role, becomes this directory account instead
4. LDAP group memberships are mapped to Nexara roles
5. Every login and sync **replaces** the user's roles: all of them are removed, hand-assigned and cluster-scoped ones included, and only the mapped global roles or the default role are added back. When the group search fails (a timeout, a size limit, no read access to the groups), nothing is replaced: the sign-in keeps the roles the user has, and the sync counts the user as skipped

A wrong password is only the directory's own *invalid credentials* answer. An entry the directory has locked or inactivated by its own policy (it answers *constraint violation* or *unwilling to perform*, as 389 Directory Server and OpenLDAP with a password policy do) is a refused sign-in, *Invalid email or password*, recorded as `login_failed` with reason `directory_refused`, and does not count toward Nexara's lockout, since the directory is already limiting it. When the directory cannot be reached, or does not answer the search or the bind in time, or answers the bind with anything else, the password has not been checked: the sign-in page says *The directory did not answer, so your password could not be checked*, and nothing counts toward the sign-in lockout. The same holds for the directory password asked for when setting up two-factor authentication, which also checks a bound account's entry is its own.

#### Which directory entry an account is

When the directory gives its entries a stable identifier (`entryUUID`, or `objectGUID`, which Nexara stores in one text form), a directory account is bound to its entry under the configuration it signs in through:

- the account bound to the entry is the account, whatever address the entry has now. When the entry's address has changed, the account takes the new one (audited as `ldap_entry_address_changed`, with both addresses), so a person whose mail changed keeps their one account: the sync no longer deactivates it, and a sign-in with the new address no longer creates a second. When another account already has the new address, in any case, the account keeps its own address and the audit row says `kept`, without the other address, at most once a day per account;
- otherwise, the directory account the entry's address names is bound to the entry and signed in, as sign-in worked before. Nothing about the entry — the binding, a new address, the name typed to find it, and for an account with two-factor authentication its display name and its group roles too — is written before the sign-in is complete: for an account with two-factor authentication, only once its code has passed (if by then the account is bound to another entry, the sign-in is refused), and for a deactivated account never. A binding written at sign-in is audited as `ldap_entry_linked` under the account;
- an account bound to **another** entry is refused: a new person given a departed person's name and address cannot sign in to the departed person's account. Nothing is created or bound; the sign-in page says *This sign-in does not match the directory entry your account is linked to. Contact an administrator.*, and the audit log records `login_failed` under that account with reason `identity_mismatch`, carrying the account's own address and nothing typed. An account bound while the directory now gives its entry no identifier is refused the same way.

A sync searches a bound account by the name it signs in with and accepts only its own entry; when the name finds nobody, or someone else, it looks the entry up by its identifier and accepts it if the user filter still finds it by its current name or address, and from then on searches with that name.

**After the upgrade that added bindings**, no account is bound. Each is bound at its next sign-in or sync by today's rule, its address, so until then it is as exposed as before the upgrade, and no sync deactivates anyone for having no identifier stored. A binding belongs to one configuration. The sync of another configuration does not touch an account bound under one that still exists, and a sign-in through another configuration signs it in by its address, as before bindings, without binding it again. Deleting a configuration unbinds its accounts without asking; each is bound again by its address at its next sign-in or sync.

**Resetting a link.** On **Admin > Users**, **More > Reset directory link** (offered for a bound directory account) clears the account's binding after a confirmation: its next sign-in or sync binds it again by address. It ends every session of the account and is recorded as `user_directory_link_reset`. You cannot reset your own. Use it when a person's directory entry was deleted and re-created, or after the directory stopped giving entries an identifier.

### OIDC / SSO

Navigate to **Admin > OIDC / SSO** to configure single sign-on. Only one enabled configuration is used: with several enabled, sign-in uses the oldest (the first created).

#### Setup

1. Click **Add configuration**
2. Choose a **Provider preset** (Keycloak, Authentik, Azure AD, Google, Okta or Custom), name it, and turn on **Enabled** (off by default). The name is what the sign-in button says
3. Configure the client:
   - **Issuer URL** — OIDC issuer (e.g., `https://accounts.google.com`). It must be `https`, with no query or fragment. An issuer that resolves to a private address (RFC 1918, IPv6 unique-local or site-local, or carrier-grade NAT), as a provider on your LAN does, is saved only once you confirm it: the form says which address it found and offers **Continue with private address**. The confirmation is stored with the configuration and recorded in the audit log (`allow_private_address`), kept while the issuer stays the same, and asked again for a new one. A configuration saved before v1.18.0 whose issuer is in carrier-grade NAT, which v1.17.2 took for public, keeps reaching it without the confirmation until the issuer changes. Every contact with the provider checks the address again. A loopback, link-local, unspecified, multicast, broadcast, reserved, cloud metadata or zoned address is refused, confirmed or not (the same classes as for a notification channel; an IPv6 address that carries an IPv4 one, through NAT64 or as an IPv4-compatible or IPv4-translated address, is judged by that IPv4 address). If your own CA issued the provider's certificate, [import the CA](#trusted-ca-certificates) first
   - **Client ID** — from your identity provider
   - **Client secret** — from your identity provider (encrypted at rest)
   - **Redirect URI** — `https://your-nexara-domain/api/v1/auth/oidc/callback`. Users must open Nexara at this
     same address to sign in with SSO: the sign-in is bound to the browser that starts it, and one finished at
     another address is refused — on the sign-in page at this address, where starting again works
4. Configure claims mapping, all read from the ID token:
   - **Email claim**, **Display name claim** and **Groups claim**
   - **Scopes** — comma-separated
5. Configure who gets in:
   - **Auto-provision users** — create an account on first sign-in (on by default in the form, off through the API)
   - **Allowed email domains** — comma-separated; empty allows all
   - **Group-to-role mapping** — exact group names to Nexara roles
   - **Default role**
6. Click **Create**

Changing the **Issuer URL** of a saved configuration requires entering the **Client secret** again. The stored secret is only ever sent to the issuer it was saved for, so a save that changes the URL and leaves the secret blank is refused (*Changing the issuer URL requires re-entering the client secret*), audited as `oidc_credential_redirect_refused`, and changes nothing. Any other edit may leave the secret blank to keep the stored one.

**Claims.** Nexara reads the claims from the ID token only and never calls the provider's userinfo endpoint, so a claim the provider offers only there is not seen: have the provider put it in the ID token. A claim is found by its top-level name; a nested name or a dotted path such as `realm_access.roles` is not followed. The email claim must be a string, and a token without it refuses the sign-in. The groups claim must be an array of strings: anything else, a single string included, counts as no groups, so the user gets the default role.

**Test discovery endpoint**, under the **Issuer URL**, tests the issuer on the page, saved or not. It reads the provider's public discovery document, sends no secret and stores nothing. An issuer on a private address the configuration was not confirmed for asks to be confirmed for the test, and again when you save. The test fails when the discovery document cannot be read, when it names an issuer other than the configured **Issuer URL** (spelled exactly, trailing slash included, as a sign-in compares them), or when its authorization endpoint is not an http or https URL (a sign-in would refuse either). On a pass it says whether the provider lists `auth_time` among its supported claims: "the provider says it sends auth_time" means the strict 2FA confirmation (below) can work, though only a sign-in proves it; "does not say" means it may not, and you may need the relaxed confirmation.

#### How OIDC Login Works

1. User clicks **Sign in with** the provider's name on the login page
2. Browser redirects to the identity provider with PKCE challenge
3. After authentication, the provider redirects back with an authorization code
4. Nexara exchanges the code for tokens, verifies the ID token (signature, nonce, audience). An ID token whose `email_verified` claim is false (the boolean, the number `0`, or the string `"false"`, `"0"` or `"no"`) is refused, for a new account and an existing one alike: the sign-in page asks the user to verify the address with their provider, and the audit log records `login_failed` with reason `email_not_verified` under the account, or, when no SSO account has that address, `login_failed_unknown_account` with no address, at most one a minute per client address, as for password sign-ins. A token without the claim is accepted
5. Nexara finds the account by who the person is at the provider, not by the address alone (see **Which account a sign-in reaches** below). With **Auto-provision users** on, an identity with no account gets a new one (JIT provisioning) with `auth_source=oidc`. A local or LDAP account with the same email is not taken over: the sign-in fails with *User provisioning failed*. The exception is a portal invite's account that has not set its password yet and holds no role, which becomes this SSO account, with **Auto-provision users** on, when the ID token's `email_verified` is true and the address comes from the `email` claim
6. Group claims are mapped to Nexara roles, and as with LDAP this replaces the user's roles at every sign-in

A refused sign-in is shown on the sign-in page in Nexara's own words, chosen from a fixed set of reasons. When the provider itself refuses or cancels it, the page says only that the provider did not complete the sign-in; the provider's `error` and `error_description` are in Nexara's log (`oidc callback: the identity provider came back without a code`).

#### Which account a sign-in reaches

An SSO account is bound to one identity at the provider: the ID token's issuer (`iss`) and subject (`sub`), stored on the account when it is created or first linked. At every sign-in:

- the account bound to this issuer and subject is the account, whatever address the token carries now. Its address is not rewritten from the token. Its roles and name are synced from the provider at the callback, before any second-factor code;
- otherwise, the SSO account whose address the token carries (exact spelling first, else the one account that differs only by case) is linked to this identity, if it has no link yet and the provider verified the address (`email_verified`), and signed in. An account with two-factor authentication is linked, and has its roles and name updated from the provider, only once its second-factor code passes; if by then another identity has taken the account, the sign-in is refused and nothing is issued. A deactivated account is not linked. Writing a link is recorded in the audit log as `oidc_identity_linked` under the account, without the subject or issuer. The configuration must be unchanged while the code is typed: an edit to it in between refuses the sign-in, which is started again;
- otherwise, with **Auto-provision users** on, a new account is created, bound to this identity;
- an SSO account with that address that is already bound to **another** identity — another subject, or another issuer — is refused. Nothing is created or linked; the sign-in page says *This sign-in does not match the single sign-on identity your account is linked to. Contact an administrator.*, and the audit log records `login_failed` under that account with reason `identity_mismatch`. The record carries the account's own address, never the subject, issuer or address the provider sent.

For an account with two-factor authentication, bound or not, the sign-in's audit entry (`oidc_login` and `oidc_callback`) appears only once the code has passed and the session exists; a sign-in that stops at the code prompt leaves none.

The unverified-address and allowed-domain refusals above happen before any of this, so neither can link an account. A local or LDAP account is never linked, except a portal invite's account that has not set its password yet and holds no role, which a new identity with its address takes over when **Auto-provision users** is on and the ID token's `email_verified` is true of the `email` claim's address.

**After the upgrade that added links**, every existing SSO account has no link and links itself at its next sign-in, by its address, when the provider verifies that address. Until then only an identity whose provider vouches for the address can take the link. Where your provider sends no `email_verified` (Microsoft Entra ID, for one), an account marked **Not linked yet** on **Admin > Users** cannot link by its address: delete it, and its next sign-in creates a new, linked account.

**Resetting a link.** On **Admin > Users**, **More > Reset SSO link** (offered for a linked SSO account) clears the account's link after a confirmation: its next SSO sign-in links again by address, if the provider says it verified that address (see [Known Limits](#known-limits)). It ends every session of the account, since the identity behind them is in question, and is recorded in the audit log as `user_sso_link_reset`. You cannot reset your own. Before resetting, make sure the account's address in Nexara is the one the provider sends now: after a reset the account is found only by that address, and if it differs the next sign-in finds no account, and with **Auto-provision users** on creates a second one. Use it when a person's account at the provider was replaced, or when a link may have been taken by the wrong identity.

**Changing the issuer.** Accounts stay bound to the issuer they linked under, so after the issuer of a configuration changes, every one of them is refused at sign-in. That is the safe default: a new issuer's subjects are not the old one's. Saving a new **Issuer URL** while accounts are linked to the current one warns first and asks you to confirm. Afterwards, **Reset all SSO links** in the configuration's **Accounts** section clears every SSO account's link at once, after a confirmation, and ends every SSO session (yours too, if you signed in with SSO). Each account then links again by its address at its next sign-in if the provider verifies the address, with the same caution about addresses as a single reset; with a provider that does not (Microsoft Entra ID, for one), no account can link again, yours included, so do not reset every link while you sign in by SSO alone. It is recorded as `oidc_links_reset` with the number of accounts.

Changing which configuration signs people in has the same effect, **without a prompt**: enabling another configuration (sign-in uses the oldest enabled one), or deleting one and creating another with a different issuer, leaves every account linked under the old issuer refused. Afterwards use **Reset all SSO links** in the same way.

The sign-in is bound to the browser that started it, with a cookie set at step 1 and another once steps 4–6 are done. A
link from someone else's sign-in — the provider's redirect back, or the `/oidc-callback` page it leads to —
opened in another browser signs nobody in, so an attacker cannot sign a victim's browser in as themselves. Each cookie
holds a random secret that Nexara stores only as a hash, so a sign-in link that ends up in a log is no use on its own.
When the cookies are `Secure` — `SECURE_COOKIES=always`, or the default `auto` with an `https` Redirect URI — they
are named `__Host-nexara_oidc_…`, which no other site on the domain and no plain-http page can set, and Nexara then
reads no other name. A sign-in that was in flight while Nexara was upgraded to this release is
refused once; start it again.

#### Confirming a 2FA setup through the provider

An SSO account has no password, so before it sets up 2FA it signs in at the provider again (see
[Two-Factor Authentication](#two-factor-authentication-totp)). By default Nexara asks for a strict confirmation, which
the provider must support:

- it must honour `prompt=login` or `max_age=0`, so that it really asks the user to sign in again, and
- it must put `auth_time` in the ID token. **Entra ID (Azure AD)** sends it only when the app registration adds
  `auth_time` as an optional ID-token claim (**Token configuration > Add optional claim**). Keycloak and Authentik
  send it.

A provider that sends no `auth_time` (Dex, for one, which also ignores `prompt=login`), or that refuses `prompt=login`,
cannot give the strict confirmation, and its users cannot turn 2FA on. For such a provider you can choose the
relaxed confirmation, per configuration, with **Allow relaxed 2FA confirmation for a provider that cannot report a fresh sign-in** in the configuration's **Accounts** section (`relaxed_step_up`; off for every existing and new
one; audited when it changes). Nexara then asks for neither `prompt` nor `max_age`, and accepts the completed round
trip through the provider as the confirmation, still bound to the same browser, the same Nexara sign-in and the same
account. It keeps out someone who has only a stolen Nexara session token. It does not keep out someone at the
owner's unlocked browser whose session at the provider is still open: they can complete the round trip without
typing anything. It is your choice; the audit log records which rule each confirmation passed under
(`totp_step_up_confirmed`, `rule` `strict` or `relaxed`).

### Two-Factor Authentication (TOTP)

#### User Self-Service

1. Open **Security** from the user menu (your name, top right)
2. Click **Enable 2FA**
3. Enter your current password. Five wrong passwords within an hour, here and at **Change password** together, lock
   both for 30 minutes on that sign-in. An LDAP account enters its **Directory password** instead: Nexara checks it with the
   directory, and wrong ones count toward the account's sign-in lockout, so ten of them lock signing in for 15 minutes.
   An account that signs in through single sign-on has no password to enter: click **Confirm with your identity
   provider**, sign in there again, and you come back to this page with the setup continuing. Nexara accepts the
   confirmation only if the provider says you signed in within the last 5 minutes, only in the browser and for the
   sign-in that asked for it, only for the provider identity the account is linked to, and only once. An account
   not linked yet (signed in before the upgrade that added links) is asked to sign out and sign in again once
4. Scan the QR code with an authenticator app (Google Authenticator, Authy, etc.)
5. Enter the 6-digit code to verify
6. Save the recovery codes in a secure location: 10 single-use `XXXX-XXXX` codes, shown once. **Regenerate recovery codes** needs a code from your authenticator

#### Admin Management

- Admins can see 2FA status for all users on the **Admin > Users** page
- Admins can **reset** a user's 2FA if they lose access (the user will need to re-enroll)
- Admins cannot reset their own 2FA (security measure)

#### Login with 2FA

When 2FA is enabled, login becomes a two-step process:
1. Enter email and password (for LDAP too, since the sign-in page asks for an email address), or complete SSO
2. Enter the 6-digit TOTP code from your authenticator app
3. If you lose your device, use a recovery code instead. It signs you in, but **Disable 2FA** and **Regenerate** in the UI take only an authenticator code, so you then need an admin's **Reset 2FA** (or `DELETE /api/v1/auth/totp` with `recovery_code`)

Five wrong codes in 10 minutes block further tries for 5 minutes: at sign-in for the account, and at **Disable 2FA** and **Regenerate** together for that sign-in only, so codes sent from one session never block signing in. At sign-in, recovery codes are counted apart, by the same rule: wrong authenticator codes no longer block recovery codes, and wrong recovery codes no longer block authenticator codes. This does not stop someone who has the password and keeps trying both from keeping both blocked; the remedy is still an admin's **Reset 2FA**. When Nexara cannot reach Redis to count a code, it does not check it: the request fails and can be retried.

Each code works once. After you sign in with a code, the same code is refused everywhere until it runs out, so to use **Disable 2FA** or **Regenerate** right after signing in, wait for your app to show the next one.

A wrong code at sign-in is in the audit log as `login_failed`, with `method` `second_factor` and a reason (`wrong_code`, `code_reused` or `wrong_recovery_code`), and the lock as `login_locked`, with `budget` `authenticator` or `recovery_code`. The password before it was right, so one you cannot explain means somebody else may have it: change the password. A sign-in that stops at the code prompt without sending a code leaves no entry. Five wrong codes at **Disable 2FA** or **Regenerate** are a `totp_locked` entry.

---

## Self-service portal

The portal lets a customer run their own machines, VMs and containers, without seeing anything of the backend: no cluster, node, VMID, storage or task id ever reaches their screen. You hand a guest to a person by email. They sign in, see **My machines**, and can start, stop, snapshot and open a console to the guests you gave them, within limits you set.

There is one kind of account. A staff member is an account with an [RBAC](#rbac-setup) role; a customer is an account with none. Anyone, staff included, can own machines. An account that holds no role at all lands in the portal at sign-in, and a staff member who owns a machine finds **My machines** in the user menu.

Each machine has one **owner**, who holds every portal permission you leave on for it (see **What the customer can do** under [Handing a Machine Over](#handing-a-machine-over)), and up to a set number of **people** (5 by default) whom the owner or staff add, each with the permissions picked for them. This is the model of a game-server panel: the owner shares the machine, and nobody can pass on more than they hold.

### Turning It On

Open **Admin > Portal**. It needs `manage:portal` installation-wide, which the built-in Admin role holds by default.

- **Portal enabled** — while off, nobody can use the portal and customers see *The portal is not available.* Accounts and handovers are kept.
- **Portal address** — the public address of this install. Invite links start with it. Use `https`; a plain `http` address asks you to confirm, because the set-password links and the new passwords would then travel unencrypted.
- **Mail channel** — the enabled [email channel](#alert-configuration) invites go through. **Send a test email** sends a fixed message to your own address through the saved one, and says which address that is.
- **Tell staff through** — the enabled [notification channel](#alert-configuration), of any kind, told when a customer's machine needs you: a restore that did not finish, or a machine in review. With **None**, nobody is told. **Send a test notice** sends a fixed one through the saved channel. Each is told once, and a later restore that fails is told again. Notices go out one at a time, about 15 seconds apart, the oldest first, so several machines at once take that long each. A send that fails appears under [dead letters](#alert-configuration) and is tried again after 10 minutes, then every hour, so a channel that stays broken adds an entry each time; choosing another channel, or editing this one, tries at once. A disabled channel is not tried. Once a notice goes out, whether Nexara sends it or you retry its entry, the entry's earlier failures are closed. The message names the machine, says what happened and what to do; it has no link. Changing or deleting this channel, like the mail channel, also needs `manage:portal`. A dead letter's content is shown only to someone who may see that machine here.
- **Defaults for new handovers** — what each handed-over machine starts with: **What the customer can do** (everything), **Snapshots allowed** (3), **People per machine** (5, 0 to 20), **Allow memory snapshots** (off), **Minimum free space** (15 percent) and **Invite lifetime** (7 days, 1 to 30). What the customer can do, the snapshot limit, restore limit, people limit and memory setting are copied onto a machine at handover, so changing them leaves machines already handed over as they are. The free-space floor is read at every snapshot or restore request, so a change applies to every machine at once. The invite lifetime applies to links sent from then on. The section **Backups customers can restore** below these chooses the backup storages; see [Backups and Restores](#backups-and-restores).
- **Restore defaults** — **Restores a day** (3, 0 to 10, copied onto a machine at handover), **Restores at once per cluster** (2, 1 to 10) and **Restore bandwidth limit** (KiB/s; 0 sends none, so Proxmox's own restore limit applies). It slows restores from a file storage only: Proxmox does not rate-limit a restore from Proxmox Backup Server. The cluster cap and the bandwidth limit are read at every restore. Setting a new limit above 0 also needs `manage:storage` installation-wide, since one sent with a restore can lift the limits configured on the clusters; without it the field is read-only.
- **Backup defaults** — **Backups kept per machine** (3, 0 to 20, copied onto a machine at handover; 0 turns customer-made backups off) and **Customer backups at once per cluster** (2, 1 to 10, read at every backup). See [Customer-made backups](#customer-made-backups).

New people can be invited only when both the address and a mail channel are set; the page says which is missing. 
The page also lists **Handed-over guests**: guest, cluster, owner, status, people and state, for the clusters where you hold `manage:portal`, showing only the kinds of guest you may view there. A guest's name opens its page, and **Detach** ends its handover from the list, after you confirm.

### Handing a Machine Over

Open a guest and choose its **Portal** tab. Handing over, adding a person, changing the owner and confirming a machine's identity need `manage:portal` on the cluster and also view, execute, console, manage and delete on that kind of guest there: nobody hands over what they could not do themselves. Suspend, Resume, Detach, Remove, Resend invite and Send a password reset link need `manage:portal` and view on that kind of guest, so nobody acts on a machine they cannot see.

1. Enter the **Owner's email**, turn off what the customer should not do, set the limits, and click **Hand over**.
2. An address Nexara has not seen gets a new account and an email with a set-password link. An address that already has an account is added to the machine and notified. A template cannot be handed over: its **Portal** tab shows only while a handover is still on it, so you can detach it.
3. A container that is privileged, mounts a folder of the host, passes a device through or has raw LXC settings is flagged on the tab. The raw lines Proxmox writes itself for a container made from an OCI image (`lxc.init.uid`, `lxc.init.gid`, `lxc.init.groups`, `lxc.init.cwd` and `lxc.signal.halt`) do not count: its raw LXC settings count only for a line beyond those. Handing it over, changing its owner, confirming it or giving someone its console asks first: click **Hand over anyway** (or **Add anyway**) to acknowledge it, and the audit entry records which risks you acknowledged.
4. Staff see how the mail went: sent, failed (the person is added; use **Resend invite**), or skipped (the address already has a password and mail is not set up). A customer inviting someone is told the same thing whether or not the address had an account.

On the same tab:

- **What the customer can do** — a switch for each area: **Console and power**, **Snapshots**, **Backups**, **Reset passwords** (VMs only), **People** and **Activity**, and under an area that is on, a box for each action in it. It holds for the owner and everyone on the machine, whoever added them. To hand over a machine without backups or snapshots, turn those two off. What is off goes from their portal, tab included, is refused by the server, and can't be given to a person, by the owner or by you.
  - It applies as soon as you save. An open console closes within seconds when the console is turned off, and a backup schedule stops running when making backups is; a snapshot, backup or restore already running finishes.
  - Nothing is deleted. Snapshots and backups stay where they are, the schedule and each person's permissions are kept, and all of it works again when you turn the area back on. The one exception is a person whose permissions someone edits meanwhile: they are left with exactly what was ticked.
  - It stays with the machine when you change the owner or it moves to another cluster. Handing a detached guest over again starts from the defaults.
- **Limits** — **Snapshots allowed** (0 to 100), **Restores a day** (0 to 10; 0 turns restores off for this machine), **Backups kept** (0 to 20; 0 turns customer-made backups off for this machine, and the customer's schedule is shown beside it), **People allowed** (0 to 20; 0 means the owner alone) and **Allow memory snapshots**. The limit on something the customer can't do is held.
- **Suspend** and **Resume** — a suspended machine can still be looked at by its people, but nobody can change anything or open a console until you resume it. People can still be removed, and can still leave.
- **Change owner** — the new owner is invited, and every person the old owner added loses access. The old owner's activity and usage stay out of the new owner's sight (see [Activity](#activity-and-what-a-new-owner-sees)).
- **People** — each person with a status, **Invited** until they set a password, then **Active**, and what they may do. **Add person** adds someone with the permissions you tick and emails them as an owner's invite does; they count toward **People allowed**, so raise it first when the guest is full. **Remove** takes a person away at once and closes any console they have open; the owner is changed rather than removed. Deleting a person's account takes them off every machine the same way. **Resend invite** sends a fresh link and the earlier one stops working. **Send a password reset link** emails an **Active** owner or person a link to choose a new password (see [A Customer's Own Password](#a-customers-own-password)). A set-password link works only while its person is on a machine that is not detached, as owner or person: a removal, an owner change or a detach that takes their last place ends it, and a person still on another machine keeps theirs.
- **Detach** — every person's access ends. The record and its history stay, and you can hand the guest over again. Deleting the owner's account detaches all of its machines the same way, after you confirm the list.

The **Users** page marks accounts that own or belong to a portal machine with a **Portal** badge. Giving such an account its first role asks you to confirm, because the role also opens the admin side to a customer.

### Same Machine, Different Guest

A handover names the guest by its cluster and VMID, and Nexara also remembers the guest's Proxmox identity. Proxmox reuses VMIDs, so each time a customer touches the machine Nexara checks that the guest on the VMID is still the one handed over.

- A different kind of guest (a container where a VM was), or a different Proxmox identity, **detaches** the handover. The customer's access ends, the audit log says why, and you hand over again.
- A guest that staff or Proxmox restored over, or whose record cannot be matched, goes into **review**. The customer sees the machine as *being checked* and can do nothing but look. The Portal tab shows what was handed over and what is on the VMID now: if it is the same machine, click **Confirm it's the same machine**.
- When a destroy, a conversion to a template or a restore finishes, whoever started it, the handover ends (destroy, conversion) or goes to review (restore) as soon as Nexara records the task. The exception is a restore started from the portal: Nexara checked the backup is the machine's own, so it leaves the record alone, and the machine's History and **Activity** run on across it. A staff restore still counts as a new guest, because it may be another machine's backup.
- A machine that goes into review is reported to the channel chosen as **Tell staff through** (see [Turning It On](#turning-it-on)). A container you restore after a customer's restore removed it is not: it waits for **Resolve**, which you were told of.
- A guest that cannot be read right now (a cluster that is down), or that Proxmox is still restoring to the VMID, is **Unavailable**: reads work, changes are refused until it is back.
- A migration **to another cluster** takes the handover along when whoever starts it can see the handed over machine (`manage:portal` and view on the guest's kind on the source cluster), has `manage:portal` on the target and could hand the guest over there; the pre-flight check says whether it will. The people, limits, backup schedule and notes stay, and the machine moves shortly after Nexara sees the guest on the target, also when the job ends **Failed** although the guest moved. The customer's **Activity** and usage graphs start again at the move, and backups made in the portal stay on the old cluster as ordinary backups. Choose the new cluster's backup storage under **Customer backups go here** first, or customer backups, scheduled ones included, stop there. While a machine is moving, staff cannot change its owner or add people; they can still remove people, and the customer can still add people while the migration runs. Only another migration of the guest to another cluster is refused until the move is done. An open restore finishes first. It does not move if the guest has no identity to follow or no owner, or the target already has a guest with the same one. A move not made within an hour of the job's end (up to a day while Proxmox still shows the migration going on), or to a VMID another handover holds, is recorded in the audit log as not moved and puts the machine in review. When a machine is in review and its old guest is gone, open it with **Manage** on **Admin > Portal**, detach it, and hand the guest over again on its new cluster.
- A container that a customer's restore removed keeps its handover. It goes back to the customer once you have restored it and selected **Resolve**: see **When a container is gone** under [Backups and Restores](#backups-and-restores).

### What the Customer Sees

**My machines** lists each machine with its kind, state and latest CPU and memory. Machines shared by an owner are marked **Shared with you**. Opening one shows the tabs **Overview**, **Snapshots**, **Backups**, **People**, **Activity** and **Settings**. Every tab past Overview needs its permission, and **Settings** shows on VMs only. On a computer the overview puts the console on the left with usage, details and addresses beside it, and the power actions sit in the page header: the usual one on its button (**Shut down**, or **Start** when stopped) and the rest in its menu. On a phone it is one column: the console, a **Power** panel, then the rest. The overview holds:

- **Usage** — usage now (CPU, memory, disk and network rates) and CPU over the last hour, the machine's size and uptime, and its **Addresses**. A VM's addresses come from the guest agent; without it the page says to install it. A container's come from the container.
- **Power** — **Start** (a paused machine resumes, and so does a container paused with the guest's own **Suspend**), **Start afresh** (such a container only, for when it will not resume: it boots, and the state it was paused in is lost), **Shut down**, **Force off**, **Restart** and **Reset** (VMs only). Each asks for a confirmation except Start. Shut down and Restart ask the guest to act cleanly; Force off and Reset are like pulling the plug. Force off overrules a shutdown that is still pending where the node's Proxmox allows it. On a guest managed by [high availability](#high-availability) it does not, and is refused as *busy* until the shutdown ends. A paused machine answers only Start and Force off.
- **Console** — a graphical console in the browser (noVNC) for VMs and containers. On a computer it connects by itself while the machine runs, stays connected while the person looks at the other tabs, and reconnects after the machine starts. **Open in new tab** moves it to a browser tab of its own. On a phone it waits for a tap and opens full screen. Once it is up, its bar has **Keys** (Ctrl+Alt+Del, Ctrl+Alt+F1–F12, Alt+Tab, Alt+F4, Print Screen, SysRq), **Paste** (typed on a US layout, reporting any character it cannot type), **Screenshot** and **Scale** or **Resize**, as the staff console has, and on a phone or tablet **Keyboard**, which brings up the device's own keyboard. See [The Portal Console](#the-portal-console).

- **Leave this machine** — a person who was added can leave; the owner cannot.

A customer who has forgotten their password clicks **Forgot your password?** on the sign-in page, or asks you for a reset link (see [A Customer's Own Password](#a-customers-own-password)): the email's link opens a page where they choose a new one, and then they sign in with it.

While a restore runs, the overview says *Restoring the backup from …* and power, console, snapshots and the guest password reset are refused. The other tabs are described below; **Settings** is the guest password reset.

A suspended, unavailable or under-review machine says so in a banner, and the controls are disabled.

The list and the machine pages update live: Nexara pushes each change over the portal's own socket as soon as it collects it, a power action or a state change within a few seconds and usage at every collection. While the socket cannot connect, a page asks again every few seconds instead.

### Customer Snapshots

A person holding the snapshot read permission sees the machine's snapshots, who took each, and how many of the limit are used.

- The limit counts the current owner's portal snapshots. Snapshots you take in Nexara or Proxmox show as the provider's: they can be rolled back but not deleted in the portal. Any from before the current owner's tenure can be neither.
- A memory snapshot is offered only for a VM, and only when you allowed it for the machine.
- A snapshot is refused when any storage the guest's disks sit on has less than the **Minimum free space** free. For a memory snapshot the storage that holds the memory state is checked too. A storage Nexara cannot read the size of counts as unknown and the request is refused as unavailable.
- **Roll back** asks the customer to type the snapshot's name. It is refused when you changed the machine's settings after the snapshot was taken (*config changed*), since a rollback would undo your change (a CD-ROM drive does not count), and for a snapshot from before the current owner's tenure began. Where a disk's storage can roll back only to the newest snapshot, any other is refused. Proxmox keeps the machine's description through a rollback; its tags and CD-ROM drives would be the snapshot's, so Nexara puts yours back once the rollback has finished. Until then, a few seconds, the snapshot's disc is in the drive. If Nexara can't put them back, the audit log and the guest's History have a warning.
- Snapshot names starting with `portal-` belong to the portal, which uses the prefix to tell its snapshots from yours. Creating one in the admin pages is refused, and a [schedule](#scheduled-tasks) whose name prefix starts with it takes `auto` instead.
- A machine takes 10 snapshot requests a minute, whoever asks.

### Backups and Restores

A customer can restore their machine, a VM or a container, from your own backups of it, over the machine, once you choose which backup storages each cluster offers. Until then every owner (and any member with backup.read) sees a **Backups** tab that says *No backups yet*, and nothing else changes.

**What staff choose.** On **Admin > Portal**, the section **Backups customers can restore** lists each cluster's backup-capable storages as checkboxes. Choosing needs `manage:portal`, `manage:backup`, `delete:vm` and `delete:container` on the cluster, which is what a staff restore over a guest needs; seeing the section also needs `view:storage` there. The choice is the gate: a machine only offers backups on a chosen storage. The restore defaults are under [Turning It On](#turning-it-on); a machine's own **Restores a day** is on its **Portal** tab.

**What the customer sees.** A person holding portal backup.read sees the **Backups** tab, newest first: date and time, size, and an *Unavailable* badge on a backup whose last PBS verification failed. *N backups are being checked.* counts backups Nexara has not read yet. With portal backup.restore each row has **Restore**, and the tab says how many restores are left today.

- Only backups of this very machine are shown. Nexara matches the guest's Proxmox identity (its `uid`), the guest type and the time: a backup older than the current owner's tenure is not shown, nor is one of a template or of another guest that held the VMID. Nothing about the storage, node or notes of a backup reaches the customer.
- **Restore** opens **Restore the backup from {time}?** and runs the checks first. A refused check says why in a sentence. When the machine is running and the person holds portal control.stop, the dialog offers **Shut down** and **Force off** (each confirmed) and checks again once the machine has stopped.
- The dialog then says what is lost: everything on the machine since the backup, and its snapshots (the portal's own are deleted by a restore). The customer types the machine's name (the word `restore` when the machine has no name), then confirms **Restore**.
- Nexara never starts the machine afterwards. The overview says *Restoring the backup from …*, then *The backup from {time} was restored. Start the machine when you're ready.*, and **Start** is there. While it runs the machine's notice reads *A restore is running on this machine. You can look, but not change it.*

**What is refused.** The customer gets one of a few generic answers; the precise reason of every refused restore is in the audit log (`portal_restore_refused`: `details.reason`, and `details.phase`). A Check, the dialog's first step, is audited only when it sends the customer to their provider (the *Your provider changed…*, *Your provider has a snapshot…* and *Ask your provider to restore this backup.* answers); its other refusals are logged on the server, not audited. Nexara's refusals are not in the customer's Activity; a restore Proxmox refused shows there as a failed restore.

| The customer reads | When |
|---|---|
| *This backup isn't offered for this machine now.* | The backup is gone, or not this machine's now |
| *Shut the machine down first.* | The machine runs |
| *The machine is busy. Try again in a minute.* | It holds a Proxmox lock, or changed while the checks ran |
| *Your provider changed the machine since this backup. Ask them to restore it.* | A setting, disk, size or cloud-init drive differs from the backup. CD-ROM drives do not count |
| *Your provider has a snapshot of this machine. Ask them before restoring.* | A snapshot you or Proxmox took exists; a restore would delete it |
| *Ask your provider to restore this backup.* | Pending changes (other than to CD-ROM drives), protection, hibernation, a restore flagged **Needs attention**, an HA resource that is not requested stopped, a passthrough disk or host CD drive, disks spread over several storages, or **Restores a day** set to 0. For a container also anything **What a container needs** (below) rules out |
| *Restores are unavailable right now.* | A target storage would fall under **Minimum free space**, or Proxmox refused the call |
| *This backup can't be restored.* | The backup changed since it was read |
| *Something could not be read. Try again later.* | A check could not answer, or the backup has gone: Nexara refuses rather than guess |

**What a container needs.** A restore makes every volume of a container anew on one storage and deletes the old ones, so the portal restores one only when nothing gets lost on the way:

- Every mount point is in the backup. Proxmox leaves a mount point out unless its **Backup** option is on, and the restore would bring it back empty.
- All volumes are on one storage, none is unused, and none belongs to another guest (Proxmox names a volume for its owner). A linked clone's volumes are its own.
- It has no bind or device mount and no raw LXC setting. Here the lines Proxmox writes itself for a container made from an OCI image count too, since a restore through an API token drops them.

You can restore such a container yourself, but it loses the same things then: copy what you need first.

**Caps.**

- One restore may be open per machine (*A restore is already running.*) and one per owner across all that owner's machines (*Too many restores are running right now. Try again in a while.*).
- **Restores a day** (3 by default) counts restores in the last 24 hours that started; a refused request does not count. Past it the answer is *You've used today's restores. Try again tomorrow.*
- **Restores at once per cluster** (2) caps open restores on a cluster, with the same answer as the owner's cap, *Too many restores are running right now. Try again in a while.*
- **Restore bandwidth limit** is sent with each restore when above 0. It slows restores from a file storage only; Proxmox ignores it for Proxmox Backup Server, so the per-machine and per-cluster caps are what bound those.
- Check and Restore share one budget of 10 requests a minute per person.

**What Nexara puts back.** A backup carries the settings of its day, and Nexara keeps the provider's. After the restore it writes the machine's firewall (options, rules, aliases and IP sets), description, tags and a VM's CD-ROM drives back as they were before, so a disc you took out does not return. It then compares the restored settings with the earlier ones and sets **Needs attention** on any difference, which holds the machine's power, Check and Restore until staff **Resolve**.

**A restore that failed.** The customer reads one of four fixed sentences:

- *The restore failed. Nothing on the machine changed.* No flag is set.
- *The restore failed and the machine has no disks now. Try again or pick another backup. Your provider has been told.* The VM can be retried from the portal.
- *The restore did not finish. Your provider has been told and will look at the machine.*
- *The restore failed and the machine is gone for now. Your provider has been told and will look at the machine.* Only a container: Proxmox removes it when its restore fails after the old volumes were deleted. The customer cannot retry it.

The last three, and a firewall Nexara could not put back, set **Needs attention** on the machine: a badge in the **Admin > Portal** machines list and a box on the guest's **Portal** tab, which also lists the last **Restores**.

The channel chosen as **Tell staff through** (see [Turning It On](#turning-it-on)) is told of each machine flagged **Needs attention**, and of each machine that goes into review. The customer reads *Your provider has been told* only once such a notice has been sent; until then, and always with no channel chosen, they read *Contact your provider*.

Staff clear the flag from the **Portal** tab:

1. Read the box: the outcome and the backup.
2. If the machine needs it, restore a backup from the guest's **Backups** tab. A staff restore puts the record in review, so click **Confirm it's the same machine** next.
3. Click **Resolve**. Nexara re-reads the firewall; if it equals the one from before the restore, the flag clears. If not, it says so and offers **Put the firewall back**, which writes the earlier one and clears the flag; it also needs `manage:network` on the cluster and a guest confirmed as the handed-over machine (not in review).

A container whose failed restore left it locked needs `pct unlock` on its node before step 2. Restore over it rather than delete it: deleting it ends the handover.

**When a container is gone.** Its handover stays, with its people, its limits and the date its owner got it; the Activity the customer sees starts again with your restore. Nexara keeps the VMID for it: creating, cloning, importing or migrating another guest to that VMID is refused, and so is restoring a VM there, and it is never suggested as the next free one. Proxmox does not know that, so give the VMID to no new guest there either. The container has no page while it is gone: open its handover with **Manage** in the **Admin > Portal** machines list.

1. On the **Backup** page, restore one of the container's own backups to the same VMID with **Unique** off. Use one taken after the date the box gives, when the current owner got the machine: an older one can hold an earlier owner's files. The box also names the backup the customer chose and the storage the container was on.
2. The container has its page again: click **Resolve** on its **Portal** tab. Nexara checks that the container now on the VMID is the one handed over, names the settings that are not as they were before the failed restore, with the warnings a handover gives about a container that reaches its node, for you to accept, compares the firewall as in step 3 above, and gives the customer the machine back. Until then nobody can use it through the portal. This needs what a handover needs, because it hands the customer the container you restored.

Right after your restore, **Resolve** can still answer that the container is being restored: try again after half a minute. It is also refused while no container is on the VMID, and when Proxmox takes the container for another one: it was restored with **Unique** on, from another container's backup, or from one made before Proxmox VE 9.2.33. The same happens when you restored a copy under another VMID first, as only one guest in a cluster can have the identity: delete the copy. Then delete the container on the VMID and restore it again; the handover stays until you **Resolve** or **Detach**. If the container is not coming back, **Detach** ends the handover and frees the VMID.

The same holds when Nexara could not learn how a container's restore ended (*Failed, outcome unknown*), except that the container may still be there: look at it first, and restore it only if it needs it.

While **Needs attention** is set, the customer's power actions and snapshot rollback are refused with *Ask your provider: the last restore needs their attention.*, and Check and Restore with *Ask your provider to restore this backup.*, until staff **Resolve**; taking and deleting snapshots are not held. The customer's overview says the provider will look at the machine first and offers neither power nor **Restore**; a restored machine whose settings differ reads *The backup from … was restored. Your provider will look at the machine before you can start it.* The one exception to the hold is a restore that left the machine without disks once Nexara has verified your firewall is back: the customer may retry it. Resolving is audited.

**How it differs from a staff restore.** A portal restore skips the review a staff restore causes (see [Same Machine, Different Guest](#same-machine-different-guest)). It is audited with the customer as actor and appears in **Activity** as *Restored the backup from …*. While one runs, staff cannot change the machine's owner; they can detach it, and Nexara still finishes the restore's clean-up.

### People and Permissions

The owner, a member allowed to, or staff on the guest's **Portal** tab, adds people by email and chooses their permissions. Everyone on a machine can read it; the rest are boxes:

| Group | Permissions |
|---|---|
| Control | portal control.console, control.start, control.stop (shut down and force off), control.restart (restart and reset) |
| Snapshots | portal snapshot.read, snapshot.create, snapshot.rollback, snapshot.delete |
| Backups | portal backup.read, backup.create, backup.restore (replaces everything on the machine), backup.delete (backups made in the portal only) |
| Settings | portal settings.password |
| Users | portal user.read, user.create, user.update, user.delete |
| Activity | portal activity.read |

Choosing a create, rollback, delete, restore, update or user-delete permission also turns on its read permission (for backups, backup.create, backup.restore and backup.delete each turn on backup.read). The rules:

- Your provider can turn permissions off for the whole machine: then nobody on it holds them, the owner included, whatever was ticked for them.
- Nobody grants a permission they do not hold, edits their own permissions, or edits someone who holds more than they do. Nobody edits the owner.
- An invited address, staff's included, is plain ASCII: a lookalike of another address (a Cyrillic "а" for a Latin "a") would read the same in a people list. An account whose address is not plain ASCII (from a directory or SSO, or invited before) cannot be invited or sent a new invite; an internationalized domain typed in its `xn--` form is another address, with an account of its own.
- A machine holds at most as many people besides its owner as its people limit says (set by your provider; 5 by default), whoever added them. Lowering the limit keeps everyone already there and refuses new invites. Each inviter may send 20 invites an hour and 50 a day, and so may each machine's people together (invites staff send do not count toward these); one address is mailed at most 3 invites a day across the whole install (mails staff send count toward those 3, but staff are not held to that cap); staff have a higher hourly allowance and no daily cap of their own. Past any limit the answer is the same "too many invites".
- A person can **Leave this machine**.
- The console permission on a container can be a **root shell with no login**: that is so when the container's console mode is `shell`; the default `tty` shows a login prompt. The dialog warns on every container, and an owner should grant it with that in mind.
- The console permission is a keyboard on the machine. Its **Keys** menu sends Ctrl+Alt+Del, which restarts many Linux guests from their login prompt, so a person with the console can restart such a machine without the restart permission. Proxmox's own console works the same way, and Windows often asks for Ctrl+Alt+Del at sign-in.

### Customer-made backups

A customer can also make backups of their machine from the portal: **Back up now**, a schedule, and deleting the backups they made. It is off for a machine until you choose a target storage for its cluster and its **Backups kept** is above 0.

**What staff choose.**

- On **Admin > Portal**, in **Backups customers can restore**, each cluster has **Customer backups go here**: one of the ticked storages, or **None**. Customer backups go to that storage and to no other, and a target must be one of the ticked storages. A storage marked *No longer a backup storage of this cluster* (removed, no longer set to hold backups, or disabled on every node) can't be made the target. While the target is marked so, customers are offered neither **Back up now** nor a schedule, and a schedule already on waits like any run that cannot start (see **The schedule** below). A storage that Proxmox restricts to some nodes (its **Nodes** setting) serves only the machines on those nodes: the others are offered neither, as a run writes to the storage from the guest's node. A schedule already on for a guest that has moved off them stays on, each run skipped, until the customer turns it off, which the tab still lets them do.
- Use a storage, or a PBS namespace, that nothing else writes to. Nexara tells Proxmox never to prune (`prune-backups keep-all=1`), but Proxmox counts every backup of the machine toward the retention of a storage or a PBS group that also holds your own backups, and a backup job's own pruning can then remove one of yours to make room for one of theirs. With *keep-daily*, Proxmox's prune can keep the customer's later backup of a day instead of yours, and the portal's rotation later deletes that customer backup, which leaves the day with none.
- **Backups kept per machine** (3 by default, 0 to 20, copied onto a machine at handover) and **Customer backups at once per cluster** (2, 1 to 10) are in the defaults under [Turning It On](#turning-it-on). A machine's own **Backups kept** is on its **Portal** tab with its other limits, beside the customer's schedule, which you can read there and not change. 0 turns customer backups off for the machine, as turning **Make backups** off under **What the customer can do** does: the tab then offers neither **Back up now** nor a schedule.

**What the customer can do.** With portal backup.create, the **Backups** tab has **Back up now** (confirmed first: it says whether the machine keeps running, and at the limit that the oldest backup made there is replaced) and a **Schedule**: off, daily, or weekly on a day, at an hour. The customer chooses in their browser's time zone; Nexara stores UTC (weekday 0 is Sunday). The tab says *N of M backups made here*. Each row says who made it: *Made by you*, *Made by a member*, *Scheduled* or *Your provider's*. With portal backup.delete, **Delete** is on every row that is not *Your provider's*, after a confirmation; a row being deleted reads *Being deleted* and offers neither **Restore** nor **Delete**.

**Limits.**

- One customer backup runs at a time per machine (*A backup of this machine is already running.*) and **Customer backups at once per cluster** cap the cluster (*Too many backups are running. Try again later.*).
- **Back up now** may be used 3 times in 24 hours per machine, scheduled runs not counted (*This machine has had today's backups.*).
- A backup does not start while a restore of the machine is open (*A restore is already running.*), while something else in Proxmox holds the machine's lock (*The machine is busy. Try again in a minute.*), or when the target's free space is under **Minimum free space** (*Backups are unavailable right now. Try again later.*). After a restore that **Needs attention**, backups wait too (*Your provider is looking at this machine. Try again later.*) until you **Resolve** it.
- A running container is backed up from a snapshot, so all its volumes must be on storages that can take one, mount points left out of backups too. Without that, Proxmox would copy the whole container into a folder on the node first. Nexara refuses instead: **Back up now** asks the customer to stop the machine (*This machine can only be backed up while it is stopped. Stop it first, or ask your provider.*), and a schedule cannot be turned on (*This machine can't be backed up while it runs, so a schedule won't work. Ask your provider.*).
- A stopped container is backed up as it is. If the customer starts it while its backup waits for its turn on the node, it is backed up from a snapshot like a running one. Where Proxmox can't take one, or Nexara couldn't read whether it can, Proxmox shuts the container down instead, backs it up and starts it again: **Back up now** says so and asks again before such a backup; a scheduled run asks nobody.
- A container's backup may run for an hour, plus 3 minutes for each GB of the volumes in it, and 12 hours at most. Nexara stops one that takes longer (`backup_stopped` in the audit log), because every other backup on the node waits for it. The time it waits for the others does not count. Should the container stay locked after that, `pct unlock <vmid>` and `pct delsnapshot <vmid> vzdump` on its node free it.
- One owner can have at most one container backup fewer running than **Customer backups at once per cluster** allows, and always one (*Too many backups are running. Try again later.*). A scheduled run waits instead.

**Rotation.** When a new backup finishes and the machine holds more than **Backups kept**, Nexara deletes the oldest backups the portal made until it is at the limit, skipping any you protected. It never deletes a backup the portal did not make: a backup counts as the portal's only while Nexara's record of it holds, for the machine and the current owner, and anything uncertain is left alone. A backup you protect cannot be deleted by the customer (*Your provider protected this backup.*), and only a backup made in the portal can be (*Only backups made in the portal can be deleted.*).

**The schedule.** The minute is chosen by Nexara per machine, so runs spread over the hour. At most one scheduled run a day: a slot less than 20 hours (daily) or 156 hours (weekly) after the last one counts as done, so moving the hour cannot add runs. A run that cannot start (a backup or a restore running, the cluster busy) is tried again each minute; one more than 6 hours late is skipped and appears in the customer's Activity as *A scheduled backup due at … was skipped*. The skip's audit entry gives the reason (`details.reason`). Turning a schedule on needs backups to be on for the machine and, for a container, storages that take snapshots: when you later add a mount point on a storage that cannot, its scheduled runs are skipped while it runs. An owner change turns the schedule off.

**A backup that failed.** When the machine's newest backup failed, the customer's **Backups** tab says so above the list, with the date: for a scheduled one also when the next runs, for one made by hand *Try again, or contact your provider*. The line goes once a later backup runs. A skipped run makes no line. Staff are not told of a failed backup.

**No notification.** Customer backups send no Proxmox notification to you: on a node of a known version that supports it Nexara asks for none, so your mail channels are not filled by customers' backups. A node of an unknown or older version gets no such parameter (Nexara never sends one a node may not know) and notifies as it is set to.

**Audit and Activity.** Each is audited on the machine (`backup_created`, `backup_deleted`, `backup_skipped`, `backup_stopped`, the refusals as `portal_backup_refused` with the precise `details.reason`) with `details.via = "portal"`, by the customer or, for a scheduled run and a rotation, by the system. The customer's Activity reads *Made a backup*, *Deleted the backup from …* and *A scheduled backup due at … was skipped*; for the system's own it says *Scheduled* (a run or a skip) or *Automatic* (a rotation).

### The Portal Console

The console opens through a single-use token that expires after 60 seconds and names the machine and the console type, never a cluster, node or VMID: the server finds the guest when the socket opens, through the same identity check as every other portal request.

- Access is re-checked every 5 seconds. Removing a person, suspending the machine, switching the portal off, detaching the machine, or ending the person's sign-in closes the console within about 5 seconds.
- A person may have 2 consoles open on a machine and 4 in all. A machine may have 4 open at once, for all its people, and takes 120 opens a minute, no more than 30 of them by one person, so no member can spend the owner's. Past a cap the page says *too many consoles are open*.
- Each connection counts as one console open, the automatic ones included: in Activity, in the guest's History and against these caps. A console that moves to a tab of its own closes on the machine's page first, so it holds one place, not two.
- Each open is audited.
- The desktop's name, which for a VM with no name carries its VMID, is blanked before it reaches the browser. A console whose handshake differs from the portal viewer's is closed, and the server's log says why.

### Activity and What a New Owner Sees

**Activity** lists what was done to the machine, newest first: power actions (also ones done from Proxmox itself), console opens, snapshots, restores (*Restored the backup from …*; a staff restore reads *Restored a backup*, by **Your provider**), password resets and changes to people, each with an outcome of done, failed or running. The actor reads **You**, a member's email address, **Your provider** for anything staff or Proxmox did, or **System** for a change of run state that nothing explains.

It leaves out everything else the audit log holds about the guest: migrations, configuration, disks, HA, node and task names, and which staff member acted.

Usage and activity start at the beginning of the **current owner's tenure**. A new owner sees nothing of what happened under the previous one, nor of a previous guest that held the VMID, and snapshots from before it can be neither rolled back nor deleted.

### A Customer's Own Password

A customer who forgets the password they sign in with gets a link to choose a new one in either of two ways. They click **Forgot your password?** on the sign-in page and enter their address; or they ask you, and on the machine's **Portal** tab **Send a password reset link** beside an **Active** owner or person emails it. The link works once, for 24 hours, and a newer one replaces it. Their current password keeps working until the link is used, and using it signs them out everywhere. The link also stops working when the account's credentials change meanwhile (a new password, a sign-out of all devices, a deactivation, an administrator's reset of its second factor) or when it is no longer a customer account.

It is only for customer accounts: a local account that holds no role and is an owner or a person on a machine that is not detached. An account that holds a role, or signs in through a directory or single sign-on, is refused, so nobody takes over a staff account through the portal. An **Invited** person has no password yet: **Resend invite** is their link. The email needs the portal address and the mail channel, as invites do. An account is sent at most 5 links an hour by staff, and apart from those it takes 5 requests of its own an hour and 10 a day, so a stranger requesting links for it cannot stop you from sending one.

**Forgot your password?** answers the same for every address, whether or not it belongs to an account, and says nothing about what was sent; a link goes only to a customer account the address names, while the portal is on. Requests count toward the sign-in limit of 15 a minute per client address. The audit log records `portal_password_reset_sent` (who sent it, for which account), `password_reset_requested` under the account a request named (the client's address and whether a link was issued; a request for an address with no account writes nothing) and `password_reset` when a link is used, with the address it was used from.

### Password Reset

**Settings** on a VM sets a guest user's password through the **QEMU guest agent**, on Linux and Windows guests alike. It needs the agent installed and running in the guest (on Windows, the QEMU Guest Agent service from the VirtIO drivers) and the VM's guest agent option on; otherwise the tab says what is missing, or that the machine must be started first. The user name starts as `Administrator` on a Windows guest and `root` on any other, from the OS the agent reported or else the VM's Proxmox OS type. On Windows it sets a local account (on a domain controller, the domain's), and the password must meet Windows' password rules; on Windows 10 and 11 the built-in Administrator is off unless someone turned it on, so a customer there enters their own account. When the guest itself refuses, for an unknown user or a password its rules reject, the customer is told so rather than asked to try again. There is no cloud-init fallback in this build, and a container has no password reset.

- The user name is 1 to 32 letters, digits, dots, dashes or underscores, so an account whose name has a space or a letter outside ASCII cannot be reset here; the password is 5 to 1024 characters.
- A machine takes 5 resets an hour.
- Nexara never logs or stores the password. The audit row records that a reset happened, for which user, and by whom.

### Known Limits

- A member refused at the address cap while their own and the machine's budgets are unused learns that the address had 3 or more invite mails in 24 hours from elsewhere; 3 invites from any customer block non-staff invites of that address for a day.
- A directory user takes over an invite's account of their address at their first sign-in, trusting the directory's mail attribute as account creation does: in a directory where people may change their own address, someone could take a place they were not invited to.
- An SSO sign-in takes over an invite's account only when the ID token's `email_verified` is true of its `email` claim. With a provider that leaves the claim out (Microsoft Entra ID does by default), or an address taken from another claim, inviting the address of someone who has not yet signed in through SSO creates a local account their first SSO sign-in cannot take over: it fails with *User provisioning failed* until you delete that account. Invite such people after they have signed in once. An invite's account an administrator gave a role is never taken over, by SSO or a directory. The same rule holds when an SSO account is linked again by its address after its link was reset (one account's, or every account's after an issuer change): with such a provider the account's sign-in fails the same way, so it can sign in by SSO again only once you delete it and its next sign-in creates a new account.
- A staff member who may hand machines over on one cluster can learn whether an address has a Nexara account, and its name and state, by adding it as a person on a machine and removing it again. A try that adds the person is audited, and mails them when invites are set up; one refused for a deactivated or system account leaves neither.
- Portal routes and the portal's live socket take interactive sign-in sessions only: an [API key](#api-keys) is refused. A customer's socket carries their own machines only; the staff event stream stays closed to them.
- Portal customers hold no staff permission, so the admin side answers them with *forbidden* or empty lists.
- A privileged container, a host bind mount, a passed-through device or raw LXC settings give the customer a path to the node: hand such a container over only to someone you trust as you trust staff.
- A machine whose guest has no Proxmox identity yet shows no backups (*Ask your provider about this machine's backups.*). Any change to its settings on a Proxmox VE 9.2.33 or later node gives it one.
- A customer backup that is queued holds its cluster's slot of **Customer backups at once per cluster** while vzdump waits for the node's lock.
- A customer backup on a target that also holds your backups counts toward the retention of the storage or PBS group, so a customer's backup can push one of yours out. Give customers a storage or PBS namespace of their own.
- A cloud-init password you changed after the backup comes back with the restore.
- Folders your backup job leaves out of a container (its `exclude-path`, or the one in a node's `/etc/vzdump.conf`) come back empty from a restore, and the backup does not say that they are missing. Do not offer a storage that holds such backups.
- A scheduled backup of a machine that is restoring fails for that machine, and the next replication after a restore is a full one.
- Console, snapshot, power and invite limits are fixed in this build. The restore limits are not: see **Restores a day** above.

### Troubleshooting

- **Invites do not arrive** — check **Admin > Portal**: both the portal address and a mail channel must be set, and **Send a test email** must reach you. A failed send leaves the person added; use **Resend invite**. The invite link expires after the **Invite lifetime**.
- **The customer sees *This machine can't be reached right now*** — the guest or its cluster is not readable. If the customer sees *being checked*, the identity check is waiting for you: open the guest's **Portal** tab and confirm it.
- **A customer cannot roll back** — the snapshot is from before you changed the machine's settings (*config changed*), or from before the current owner's tenure. They can take a new snapshot and roll back to that.
- **A customer cannot delete a snapshot** — it was taken by you or by Proxmox, or before the current owner's tenure. Delete it in Nexara.
- **A customer cannot back up** — the cluster has no **Customer backups go here** target (or its target is no longer a backup storage of the cluster, or is a storage of another node than the guest's), the machine's **Backups kept** is 0, its guest has no Proxmox identity yet, or the customer lacks portal backup.create. The customer's refusal is a fixed sentence; the precise reason is in `portal_backup_refused`.
- **A customer sees no backups** — no storage is chosen for the machine's cluster, the machine's guest has no Proxmox identity yet (change a setting of it, or restore), the backup is older than the current owner's tenure or not of this guest, it is node-local on another node than the machine's, Nexara could not read it (it is not counted), or Nexara has not read it yet (*being checked*; the pass runs with the backup inventory, every few minutes). The person may also lack portal backup.read.
- **A restore is refused** — find the `portal_restore_refused` entry in the audit log for the precise reason (`details.reason`; a Check that is not a provider referral is only in the server log), and fix the cause (a provider snapshot, pending changes, a setting changed since the backup) or restore it yourself from the guest's **Backups** tab.
- **A restore needs attention** — see **A restore that failed** under [Backups and Restores](#backups-and-restores): restore if needed, confirm identity, then **Resolve**.
- **Nexara refuses a VMID as *kept for a customer's container*** (*reserved*, for someone who may not see the portal's containers) — a customer's restore of it failed and the container is gone: see **When a container is gone** under [Backups and Restores](#backups-and-restores).
- **A customer cannot see the machine at all** — it was detached, the portal is off, or they were removed. The portal does not say which.
- **Portal pages are slow to show changes** — their live socket, `/ws/portal`, is not connecting, so they fall back to asking every few seconds. A reverse proxy must pass WebSocket upgrades on it as on `/ws` and the consoles, and `WS_ALLOWED_ORIGINS`, when set, must list the portal's address.

---

## DRS Configuration

The Distributed Resource Scheduler automatically balances VM workloads across cluster nodes.

### Enable DRS

1. Navigate to a cluster's detail page
2. Open **Configure** → **DRS**
3. Choose a **Mode**:
   - **Advisory: recommend only** — DRS generates migration recommendations for you to review; carry out the ones you agree with using **Migrate**
   - **Automatic: migrate VMs** — DRS executes the migrations itself
   - **Disabled: do nothing** — turns evaluation off
4. Configure:
   - **CPU weight** and **Memory weight** — how heavily CPU vs. memory pressure counts toward a node's load score. Through the API each weight must be a number from 0 to 100; anything else is refused with a 400 that names the weight
   - **Imbalance threshold** — the cluster imbalance percentage that triggers migration planning (5–100%, in 5% steps)
   - **Evaluation interval** — how often DRS evaluates balance, in seconds, at least 60
   - **Hold-off after a node boots** — for this many minutes after a node boots, DRS moves no guest onto it or off it (10 by default, up to 1440; 0 turns it off). See [Guests DRS Leaves in Place](#guests-drs-leaves-in-place)
   - **Include containers in balancing** — balance CTs alongside VMs
5. Click **Save configuration**

### DRS Rules

On the **Rules** sub-tab, **Add rule** controls VM placement:

- **Affinity** — keep guests together on the same node; needs at least two
- **Anti-affinity** — keep guests on different nodes (e.g., HA pairs); needs at least two
- **Pin** — lock a guest to one or more nodes

Its **Target** is **Nexara only**, which only DRS honours, or **Proxmox HA**, which writes a rule to Proxmox under the **Rule name** you give it. Clearing **Enabled** creates the rule disabled, for either target. A Proxmox HA rule needs Proxmox VE 9 or later, which introduced HA rules: on an older cluster, or one whose version Nexara has not read yet, the dialog has no **Target** and creates a Nexara rule.

DRS also reads the HA rules Proxmox already has the way Proxmox applies them: it moves a guest only to the nodes Proxmox would keep it on, so an "avoid these nodes" rule excludes its nodes, and with failback on (the default) only the highest-priority nodes qualify. Node Evacuate and the rolling update pre-flight use the same reading, treat resource-affinity rules as always hard, and report a guest they cannot place instead of starting a migration Proxmox would refuse.

### Manual Evaluation

Click **Run evaluation** to trigger an immediate DRS evaluation. In Advisory mode, this lists migration recommendations for you to review; they cannot be applied from the list. With **Mode** on Disabled, or a configuration that was never saved, it reports **Cluster balanced** at 0.0%: nothing was evaluated.

### How DRS Scores and Plans

DRS looks only at running VMs and containers on online nodes; templates and stopped guests are ignored. A node is also left out, as both source and target, while Proxmox's HA manager reports its LRM in any state other than `active` or `idle` (maintenance, for one). If the HA status cannot be read, the evaluation stops instead of going on without that filter. A node whose guests cannot be listed is left out of that evaluation, and with fewer than two nodes left to compare it fails instead of reporting a balanced cluster.

- **Node score** — `CPU weight × CPU load + Memory weight × memory load`. CPU load is the node's guests' CPU use times their vCPUs, divided by the node's logical CPUs. Memory load is the memory its guests use, divided by the node's RAM. Each load is capped at 100%. The defaults are 0.3 for CPU and 0.7 for memory (30% and 70% in the UI), and only the ratio between the two matters.
- **Cluster imbalance** — the standard deviation of the node scores divided by their mean. A cluster whose nodes all score alike reads 0%. DRS plans moves only when this is above the **Imbalance threshold**, 25% by default. The default **Evaluation interval** is 300 seconds, and 60 is the least the API accepts.
- **Planning** — greedy: DRS compares every move of a guest from a more loaded node to a less loaded one, leaves out those that break a rule, and takes the one that lowers the imbalance most. It repeats this until the imbalance is within the threshold or no move lowers it. A plan that would lower it by less than one percentage point in all is dropped, so a cluster with too few guests to even out, or one less than a point over the threshold, may be left as it is. One evaluation plans at most 20 such steps; a guest moved twice in them is recommended as a single move. A container moves in restart mode: it is shut down, moved and started again.
- **No hysteresis** — an evaluation plans from the loads it reads then and keeps no memory of earlier moves (only of failed ones, see [Guests DRS Leaves in Place](#guests-drs-leaves-in-place)), so a guest moved in one evaluation can be moved back in a later one when the loads swing. A higher **Imbalance threshold** makes that rarer.
- **Counted but never moved** — a VM with PCI passthrough (`hostpci`) or a USB device (a `spice` USB redirection does not count), and every container while **Include containers in balancing** is off. They still add to their node's load and still count for rules.

### DRS Migrations and History

The **Migrations** sub-tab of DRS shows the moves DRS proposed or carried out. An evaluation that found the cluster balanced leaves no row. Its **History** sub-tab is the audit trail: who changed the DRS configuration, triggered an evaluation, created or deleted a rule, and what was done to Proxmox's HA rules from this page.

### Guests DRS Leaves in Place

DRS does not pick a guest Proxmox cannot migrate right now: one with a config lock (a backup or a snapshot, say) or with a task running on it, such as a disk move. An open console does not count. If a node's tasks cannot be read, its guests stay put until the next evaluation. Nor does it pick a running VM with local disks outside HA, as it does not copy disks to balance load; **Run evaluation** names those VMs. HA's own migration copies them, so an HA-managed VM still moves, unless HA is disarmed in ignore mode, when Proxmox manages none through HA. In a cluster partly upgraded to Proxmox VE 9.3 it moves no guest from a node at 9.2.33 or later onto an older node, which would refuse a guest with an identity, and **Run evaluation** names such nodes. In Automatic mode it does not move a guest whose HA resource has **Auto-Rebalance** off (Proxmox VE 9.2), as Proxmox's own rebalancing does not, and **Run evaluation** names those guests; Advisory mode still recommends it, and a manual migration is not affected. All of these still count toward their node's load and toward rules.

DRS also leaves a whole node alone for the **Hold-off after a node boots** (10 minutes by default) after it boots, so a cluster started from cold is not rebalanced while its guests are still starting. It moves no guest onto that node or off it; the node still counts in the scores and the variance, and its guests still count toward rules. It goes by the uptime Proxmox reports for the node, and a node with no uptime reading is not held. **Run evaluation** names each node it left alone and when it booted. A manual migrate is not affected.

After a failed migration DRS leaves that guest alone for 15 minutes, doubling with each failure in a row up to 6 hours, and balances with other guests meanwhile. A completed DRS migration resets the count, and failures older than 7 days stop counting. The wait comes from the DRS history, so restarting Nexara does not clear it, and **Run evaluation** does not skip it. To move the guest sooner, migrate it by hand; that does not reset the count.

The audit entry for a failed migration carries the reason from the task's log in its details, such as `migration aborted (duration 00:00:10): can't lock file '/var/lock/qemu-server/lock-101.conf' - got timeout`. If the log names no reason or cannot be read, it carries Proxmox's exit text instead.

For an HA-managed guest, Proxmox's migrate call only queues the request. DRS follows it to the migration the HA manager starts and records how that ended, and it waits for each migration before starting the next. If the HA manager starts none within two minutes, the attempt counts as failed.

If Nexara shuts down while following a migration, the attempt is recorded as `interrupted` in the DRS history, with a `drs_migrate_interrupted` audit entry. Proxmox carries on with the migration regardless, so this is not a failure and starts no wait, and the migration's task shows how it ended. If that task then fails, the failure does not count toward the wait, so DRS may try the guest again sooner. If the scheduler role moves to another replica without a shutdown, the old leader keeps following the migration and records its result as usual. A process killed outright records nothing, and its attempt stays `pending` until a scheduler start at least an hour later marks it `cancelled`.

### Native CRS Coexistence (Proxmox VE 9.2+)

Proxmox VE 9.2 added a native dynamic load balancer to its Cluster Resource Scheduler (CRS). When a cluster has it enabled (`crs: ha=dynamic, ha-auto-rebalance=1` in the datacenter options), Nexara detects it and **disables its own automatic migrations** so the two balancers don't fight — Advisory mode still works as a read-only second opinion, and a banner on **Configure** → **DRS** explains the state. You can manage the native CRS options from the cluster's **Configure** → **Options**, under **General** → **Resource scheduling (CRS)**: choose the scheduler **Dynamic: live load balancing** (or **Static**, which offers it too), turn on **Automatic rebalancing**, and set the threshold, hold rounds, margin and method.

---

## High Availability

Nexara manages Proxmox HA from each cluster's **Configure** → **High availability**.

On its **Status** sub-tab, the strip counts the nodes with maintenance requested, and a node whose maintenance request the HA manager has not taken yet reads *pending* (Proxmox VE 9.3). The **HA manager** stat names the master node and, as Proxmox's status line does, the load-based CRS mode with the load imbalance.

On its **Resources** sub-tab, each resource shows its live **State** and **Node** as Proxmox's HA status reports them, with the HA manager's own state beside the State when the two differ. Its **Request state** sets the HA request state. `started` and `ignored` apply at once; `stopped` and `disabled`, which shut the guest down, ask first. HA still moves a `stopped` resource to another node when its node fails, and not a `disabled` one.

From Proxmox VE 9.2 a resource has **Auto-Rebalance**, on by default: turned off in the resource's editor, the HA manager's automatic rebalancing leaves the guest where it is, and the grid's **Auto-rebalance** column says which resources are opted out. Deleting a resource asks first and, as Proxmox's does, offers **Purge resource from referenced HA rules**, ticked: it also takes the guest out of its HA rules and deletes a rule left with no other resource. Untick it to keep the rules as they are. The box is offered once every node runs Proxmox VE 9.0.13 or later.

A resource's row has **Migrate** and **Relocate**, which ask the HA manager to move it to another online node. A VM migrates online; HA always stops a container, moves it and starts it again, so for a container Migrate does that too, and Relocate stops, moves and starts either kind. They need `manage:ha` and `execute` on the guest's kind (`vm` or `container`), and on the kind of every guest that goes along: Proxmox moves each resource in an enabled positive resource-affinity rule with it, which the dialog lists. A caller holding neither `execute:vm` nor `execute:container` is refused before anything is looked up. Setting a resource's requested state needs the same `execute` on its guest's kind as well as `manage:ha`, because HA starts, stops or moves the guest to reach it: the grid's **Request state** and the editor's State, and also a new resource, which starts `started` unless you pick `ignored`, the one state that asks for no action. Rules and groups need `manage:ha` alone, though they can move HA guests too.

Proxmox only queues a move: the HA manager acts on it on a later round, so the dialog says it was *requested*, not that the guest moved. When a node-affinity or resource-affinity rule blocks the target, Proxmox queues nothing, and the dialog says it will not move the resource there and names the blockers. A resource requested stopped is not moved by a migrate. Proxmox's own GUI has neither action.

A guest's **More** menu has **Manage HA** (`manage:ha`), as Proxmox's does: it adds a guest HA does not manage, or edits its HA resource. Without `execute` on the guest's kind its **Requested state** offers only `ignored` (in the resource editor and in a rule's **Add to HA management**; the grid shows a badge instead of the select), since any other state makes HA start, stop or move the guest. Take a guest out of HA on this tab.

Editing a resource, or a group on Proxmox VE 8, reads it again as the dialog opens, and a **Request state** picked in the grid, like a rule's switch, reads the list again just before it writes. A save refused because the HA configuration changed meanwhile says so; the editor offers **Reload**, and the grid reads the list again.

### HA Rules

On Proxmox VE 9 and later, create rules from the **Groups / Rules** sub-tab of **High availability**: **HA rules** → **Add rule**. Proxmox VE 8 has **Add group** there instead, whose editor, as Proxmox's, picks the group's nodes with their priorities and sets **Restricted** (its guests run only on those nodes) and **No failback**. Rule names must start with a letter, be at least 2 characters, and contain only letters, numbers, hyphens, and underscores — the form validates this up front instead of letting Proxmox reject the rule later.

While picking resources for a rule, the search also lists guests that are not yet HA-managed. When you select one, the form offers to add it to HA management with the settings below, ticked by default, and Nexara enrolls it as part of creating the rule — no need to leave the form and add the resource separately.

A rule can be created with **Enable** off, so it is kept but does not affect placement. A node affinity rule's **Affinity** is **Prefer Nodes (positive)** or, once every node runs Proxmox VE 9.2.6, **Avoid Nodes (negative)**: switching it inverts the checked nodes, and an avoid rule's nodes take no priorities. The rules grid's **State** column marks a rule Proxmox's HA stack drops because it conflicts with another rule or cannot be met; its warning opens the errors. DRS and the rolling-update pre-flight do not apply such a rule either. An edit reads the rule again as it opens, and a save refused because the rules changed meanwhile says so and offers **Reload**.

A rule's **Type** is **Node affinity** or **Resource affinity**, and an existing rule's type cannot be changed. For a node affinity rule, **Strict** off makes the listed nodes the preferred ones (the highest priority first), with the guests free to run elsewhere when none of them can; **Strict** on limits them to the listed nodes, with no failover beyond. On an **Avoid Nodes (negative)** rule, **Strict** on means the guests never run on the listed nodes, and off means they avoid them where they can. A resource affinity rule ties the guests it names to each other, with **Affinity** **Positive (keep together)** on one node or **Negative (keep apart)** on different nodes. It has no **Strict** setting: Proxmox always enforces it, and so do DRS, node evacuation and the rolling-update pre-flight.

### Node Maintenance

To service a node without fighting HA (you need `manage:node`, and to enter maintenance also `execute:vm` and `execute:container` for the kinds of guest running on the node, as HA migrates them away like an Evacuate, and to leave it both, as HA may move guests back onto the node; from Proxmox VE 9.2.33 Nexara sets maintenance through Proxmox's API, while an older cluster needs its [SSH credentials](#prerequisites), and without them a disabled **Maintenance** button says so. The page asks only whether the cluster has them, which `manage:node` is enough for, so a built-in Operator sees it too):

1. Open the node's detail page
2. Click **Enter maintenance** — HA-managed guests are migrated away, and the node shows a maintenance indicator in the tree and node views
3. When you're done, click **Exit maintenance**

### Cluster-Wide HA Arm/Disarm (PVE 9.2+)

On Proxmox VE 9.2+, the **Maintenance** panel on the **Status** sub-tab of **High availability** (`manage:ha`) can take HA offline cluster-wide for major maintenance:

- **Disarm HA…** — choose what happens to HA resources while disarmed:
  - **Freeze: lock services in place**
  - **Ignore: suspend HA tracking (manage manually)**
- **Re-arm HA** — restore normal HA operation when maintenance is finished

The panel says whether HA is **Armed**, on **Standby**, **Disarming** or **Disarmed**, with the resource mode, as Proxmox's fencing status reports it. As in Proxmox, **Re-arm HA** is offered only while HA is disarmed and **Disarm HA…** otherwise; after either, the panel reads *Waiting for the HA manager…* until the state changes.

---

## Storage Management

Open a cluster's **Storage** tab, switch the inventory tree to its **Storage** view
and click a cluster, or search for "Storage" with Ctrl+K. The **Storage** page lists
every cluster's stores under one capacity strip, a panel per cluster; pick a
cluster in its header, or click one in the tree, to see it alone. The search above
the panels narrows every panel at once ([Searching Lists](#searching-lists)). The list shows each
storage once, as Proxmox's Datacenter > Storage does, shared storage first. A local
store on several nodes, such as `local`, stands for its fullest node and the worst
state of its nodes, and opens to a row per node, each leading to that node's store.

### Adding Storage

**Add storage** on the Storage page or a cluster's Storage tab, or right-click a
cluster in the Storage view (`manage:storage`; that menu opens only with it). Give it an **ID** (letters, digits, `.`, `-` and `_`), a **Type**,
that type's fields, its **Content types**, optionally the **Nodes** it is on, and
**Enable** it. The types are Directory, BTRFS, NFS, CIFS/SMB, GlusterFS (while a node runs Proxmox VE 8), LVM, LVM-Thin,
ZFS, ZFS over iSCSI, iSCSI, NVMe over Fabrics, iSCSI Direct, RBD (Ceph), CephFS and Proxmox Backup Server.

Each type offers the content types Proxmox lets it hold, and preselects what Proxmox's own editor does:
**Disk images** for Directory, NFS, CIFS/SMB and RBD; disk images and **Container volumes** for BTRFS, LVM,
LVM-Thin and ZFS; **Backups** for CephFS (which holds no guest volumes) and Proxmox Backup Server.
**Import** (OVA and disk images for the import wizard) is offered on Directory, BTRFS, NFS, CIFS/SMB and
CephFS from Proxmox VE 8.3, with a warning when some node is older. Tick **Volume types** (every node on
9.2.29 or later, or a store that uses one already) to pick **VM disk**, **VM state** or **Container volume**
in place of the generic type that holds them.

- **Directory and LVM** have a **Shared** box, for a file system or LUN already shared between
  nodes; picking an LVM base volume ticks it. **Preallocation** is offered on Directory, BTRFS, NFS
  and CIFS, and **Allow Snapshots as Volume-Chain** on Directory, NFS, CIFS and LVM: on the first
  three it can only be chosen when the storage is created. LVM also has **Discard removed volumes**
  (nodes 9.2.29 or later), iSCSI **Multipath** (9.2.34 or later) and CIFS a **Subdirectory**. A
  setting no node supports is hidden; when only some nodes support it the form warns, because an older
  node drops it the next time it rewrites the storage configuration.
- **Backup Retention** tab (Directory, BTRFS, NFS, CIFS, CephFS and PBS, while the storage holds
  backups): Keep all backups or the six keep counts, and the maximum of protected backups (-1 is
  unlimited). A new storage keeps all backups; Edit sends only what changed.
- **ZFS over iSCSI** takes the **Portal**, **Pool**, **Block size**, **Target** and an **iSCSI provider**
  (COMSTAR, istgt, IET or LIO); COMSTAR adds **Target group** and **Host group**, LIO requires a **Target
  portal group**, and **Write cache** is offered for COMSTAR and istgt. Proxmox logs in to the portal as
  root with an SSH key under `/etc/pve/priv/zfs`, which Nexara cannot place for you.
- **NVMe over Fabrics** (every node 9.2.38 or later, which Proxmox requires) takes a **Subsystem** NQN and
  its **Portals** (IPv4 or bracketed IPv6, an optional port, comma separated), and **Use namespaces
  directly** attaches the namespaces to guests as disks. **Fail I/O After (s)** is under advanced options in
  Proxmox; leave it empty for 120. Nexara does not discover subsystems: type the NQN.
- **Third-party storage plugins** (Proxmox VE 9.2.29 or later) are listed under **Type** after the built-in ones,
  marked **(plugin)**, by the name the plugin gives. Their form is drawn from the schema Proxmox describes the
  plugin with: a setting the plugin marks sensitive is a password field, sent once with the create and never
  returned, audited or kept by Nexara. Because a plugin's schema is only as honest as the plugin, Nexara also
  scrubs every value of a third-party plugin's create or update, except its content, nodes and enable, from
  the error text it shows. Editing such a storage changes only its nodes and whether it is enabled in Proxmox;
  Nexara does not edit its other settings.
- **iSCSI and iSCSI Direct.** Shortly after you type the **Portal (IP or host)** a node
  scans it and preselects the first target. **Rescan portal** repeats that, and you can
  type an IQN yourself; a failed scan warns and does not block the form.
- **NFS, CIFS, LVM, LVM-Thin and ZFS** list what a node can see: an NFS server's **Export path**s, a
  CIFS server's **Share name**s, a node's volume groups, a volume group's thin pools and its ZFS
  pools. NFS lists the exports shortly after you type the server; CIFS only when you press **Scan**, with
  the login you typed (the password goes in the request body; Nexara neither returns nor logs it, but the node's `pveproxy` access log records it, as with Proxmox's own GUI). The LVM, LVM-Thin
  and ZFS scans run on a **Scan node**: the first of **Nodes**, else the first online node. What you type
  is always accepted, so a server that refuses a scan still works.
- **RBD and CephFS.** Filling **Monitor hosts** makes the storage external, so
  **Keyring** or **Secret key** becomes required. Left empty, the storage is on this
  cluster's own Ceph: **Ceph pool** lists its pools for RBD (those with the `rbd`
  application, or none) and **FS name** its CephFS file systems, the first one chosen,
  as Proxmox's windows do. Without `view:ceph`, or when the list cannot be read, they
  are text.
- **Proxmox Backup Server.** A generated encryption key is shown once and Nexara keeps
  no copy. **PBS server** offers the servers registered under [Backup](#pbs-server-setup)
  that you can see (`view:pbs`): pick one and Proxmox connects to its address, port and
  certificate, and the **Datastore** list is that server's. **Token** is either
  **This server's token** or **Another token** you type, such as one with only the
  `DatastoreBackup` role on that datastore. The server's own token needs `manage:pbs` on
  it and is offered only on the cluster the server is attached to. It works only while that
  cluster's API URL is the one it had when the token was entered: after moving the server
  to another cluster or changing the cluster's URL, Create refuses it until you enter the
  token secret again on the server under Backup. Proxmox keeps its own copy and backs up with every right the token
  holds on the PBS, and a token replaced in Nexara later is not replaced in Proxmox. A
  guest with backups already on that datastore under another owner fails its next backup
  with `backup owner check failed` until its group is given to the storage's token (see
  [Managing Datastores](#managing-datastores)). **Port** is needed only for a PBS that does not
  listen on 8007. **Namespace** sends the backups to that namespace of the datastore
  (empty for its root), and the storage reads that namespace alone: a restore of a snapshot
  in it goes through this storage. With a registered server picked, it offers the datastore's
  namespaces, and is typed when Nexara cannot list them. Until you type an ID, it follows the datastore: coverage
  ties a PBS storage to its datastore by ID.

**Edit**, on a store's page, cannot change the ID, the Type or the settings that identify the backend
(path, server, export, share, volume group, base volume, thin pool, ZFS pool, datastore, iSCSI portal and
target), which show read-only. It sends only fields you changed. Blanking an optional field, or putting a
select back to Default, clears the setting in Proxmox; a blank password keeps the stored one. If the storage
was changed by someone else after you opened the dialog, Save is refused and **Reload** reads it again.
A storage type Nexara has no form for (such as NVMe over Fabrics, or a plugin) opens read-only, except Nodes and Enable.
Settings Proxmox holds that the form has no field for (a bandwidth limit, `create-subdirs`, a plugin's own) are
listed read-only under **Set outside Nexara**. Nothing that looks like a credential is shown.

**Delete**, under **More actions** (**⋯**) on the store's page (`delete:storage`), asks you to type the name. It removes the definition for
every node; the data stays where it is.

### Content

On a store's **Content** tab (`manage:storage` to add anything, `delete:storage` to delete a volume), in the title row of its list, the last two under the list's **⋯** menu:

- **Upload** — an ISO (`.iso`, `.img`) or a container template (`.tar`, `.tar.gz`, `.tar.xz`,
  `.tar.zst`, `.tar.bz2`). Nexara streams it to Proxmox and sets no size limit of its own, so the
  limit that matters is a [reverse proxy's](installation.md#reverse-proxy). With a **Hash algorithm**
  and **Checksum**, Proxmox checks the file once it has arrived and fails the task on a mismatch
- **Download from URL** — `http(s)`, with a filename, an optional checksum (MD5 or SHA-1 to SHA-512),
  decompression for an ISO and **Verify TLS certificates**. The node does the fetching. **Query URL** asks
  that node for the file's name, size and MIME type and fills the name in; an ISO named `.gz`, `.lzo`,
  `.zst` or `.bz2` gets that decompression
- **Pull OCI image** — a container image as a template: Proxmox VE 9.1 or later, with `skopeo` on
  the node. Proxmox calls this a technology preview. **Query tags** asks the node for the repository's
  tags, which the **Tag** box then offers; a typed `repo:tag` is split into the two.
- **Browse appliances** — Proxmox's own appliance list, as the store's node has it (each node keeps its
  own, and the download runs there); reading it needs `view:storage`

A failed upload, download or pull stays on its banner in the dialog, which gives Proxmox's reason, and the dialog can send it again or be closed.

### Pool Detail

Click a store to open its page. There is no Summary tab: the header gives its state,
type, node (or shared) and what it holds, with **Edit** and a **More actions** (**⋯**) menu, and a
strip below shows used, free and total space and its item count. Its tabs are
**Content** (the default), **Guests**, **Permissions** (`view:access`) and **History**:

- **Content** — the store's volumes. A store that holds more than one kind has a
  filter in the list's title row: **All**, then one per kind, such as **ISO images**,
  **CT templates** or **Backups**. A backup shows its notes (their first line) and a shield when it is
  protected, and on a Proxmox Backup Server store whether it is **Encrypted** (hover for the key's fingerprint) and its **Verify state** (hover for when the
  last verify task started). A PBS store's page names the registered PBS
  server it is, from Proxmox VE 9.2 with Proxmox Backup Server 4.1.10.
  A size Proxmox can only estimate (an inactive qcow2 volume on LVM) reads `~` before it, and a VM's
  saved state (from a snapshot with RAM or a hibernation) reads **VM state**.
- **Guests** — on a store that holds `images` or `rootdir`: a guest-grouped view of
  every VM disk (`images`) and container volume (`rootdir`) currently consuming this pool. A VM's
  saved state is not one of its disks, so it is not counted or moved here.

### Migrating Guests Off a Pool

The **Guests** tab shows one row per guest with name, VMID, kind, disk
count, and total bytes consumed. Two ways to move:

- **Per-guest migrate** — click the migrate icon at the end of a row
  (or right-click and pick *Migrate \<N> disks*). The dialog walks every
  disk that guest owns on this pool and dispatches them sequentially to
  the chosen target storage. A tick beside a volume means its move finished,
  and the next move starts only then. Most
  users want this — they don't need to know whether the volume key is
  `scsi0` or `mp0`; Nexara resolves it from the guest config.
- **Bulk migrate** — tick the checkbox on multiple guests, then use
  *Migrate selected* in the toolbar that appears above the table.
  Same sequential runner, longer job list.

The migrate target dropdown is filtered to other active pools in the
same cluster that accept `images` or `rootdir` content. The "Delete
original after move completes" checkbox is on by default — uncheck it
if you want to keep both copies for a rollback window.

> This dialog moves disks as they are: target storage and whether the
> source is deleted, nothing else. To convert a disk's format on the way
> across, or to throttle the copy, start the move from the guest instead —
> the Hardware tab's per-disk **Move** dialog and the guest **Migrate**
> dialog both add **Format** (*QEMU image format (qcow2)*, *Raw disk image
> (raw)*, *VMware image format (vmdk)*, or *Storage default*) and
> **Bandwidth limit (KiB/s)**, blank leaving the cluster's limit in place;
> one above the lowest move limit the cluster configures needs
> `manage:storage`. Format is offered
> only where Proxmox accepts a choice — a QEMU guest landing on file-based
> storage (directory, NFS, CIFS, GlusterFS). Block-backed targets read *Set
> by target storage*, because they store images as raw only, and containers
> never get a format choice. The per-disk **Move** asks the VM's node which
> formats each store takes, as Proxmox's own does, so an LVM store with
> snapshots as volume chains offers qcow2 there.

### Bulk Delete

Multi-select with the checkbox column works on the **Content** tab, under any kind filter. Once
anything is selected, a toolbar appears with **Delete selected**.
Useful for ISO / template cleanup. Each delete is a separate Proxmox
task; failures are reported individually so a single broken volume
doesn't block the rest of the batch.

A disk image of a guest that still exists is not deletable here, as in Proxmox's own GUI: its row has no checkbox or Delete, and says to remove the disk from the guest's Hardware (VM) or Resources (container) tab. On a local store that holds only for a guest on the same node. Deleting any other disk image asks for its VMID to be typed.

### Evacuating a Pool Entirely

**Evacuate**, under **More actions** (**⋯**) at the top of a store's page, kicks off a
bulk move of every VM disk on the pool to a target storage —
equivalent to selecting all guests in the **Guests** tab and migrating,
but with a dedicated dialog tuned for "I'm decommissioning this
pool" workflows. It covers every disk of a VM, its EFI disk, TPM state and unused
volumes too; only the TPM state of a running VM fails, with *TPM state cannot
move while the VM runs: shut it down first*. Container volumes
are not yet covered by Evacuate; use the per-guest migrate or bulk-migrate flow
for those.

---

## Ceph

A cluster's **Ceph** tab needs `view:ceph` to read and `manage:ceph` to change anything. A cluster that says it has no Ceph has no **Ceph** tab, and one whose Ceph status cannot be read shows **Ceph is not available**. Above the tab's views is a strip of health, capacity used, OSDs up, monitors and placement groups, with any health checks raised under it; the placement-group count reads *All active+clean*, or else each PG state with its count, the states that stop I/O first, and while objects are being recovered a *Recovery* line with Proxmox's percentage, speed and time left. A check muted in Ceph is listed faded as *Muted*, and, as in Ceph's own status, is not counted as raised nor shown in the dashboard's health issues. With `manage:ceph`, and once every node runs Proxmox VE 9.2.12 or later, each check has **Mute** (for how long, such as `2h` or `1d12h`, or no expiry, and whether to **keep the mute** when the check gets worse) and a muted one **Unmute**, which asks first. Its views:

- **Overview** — IOPS, throughput, capacity and OSD charts from an hour to 7 days, and the CRUSH topology. **Services** lists each node's monitors (in or out of quorum), managers (active or standby), metadata servers (rank and state) and OSD count, with the Ceph version each runs; one behind the newest installed version is marked, saying whether to restart it (its host already has the newer version) or upgrade its host first
- **OSDs** — each OSD's class, type, version, CRUSH weight, reweight, usage, size, apply/commit latency and placement groups, as Proxmox's OSD view has them, with its Bluestore, DB and WAL devices under its arrow; an OSD running an older Ceph version than the newest listed is marked, saying whether to restart it or upgrade its host. **Details**, under the arrow, opens Proxmox's OSD details read from the OSD's own host: General, Network and Devices, with **Volume details** for a device's logical volume; **Encrypted** shows only where Proxmox says it. Each OSD's menu has **Mark out** / **Mark in**, which take effect immediately, and **Stop daemon** / **Start daemon** / **Restart daemon**, which run as a task on the OSD's host. **Scrub** and **Deep scrub** ask first (a deep scrub warns that it can reduce performance while it runs) and start at once; Proxmox returns no task. **Global flags** lists Proxmox's cluster-wide OSD flags, read as the dialog opens; with `manage:ceph` it sets or clears the ones you tick, sending only those, as a task. Setting `pause` (stops all client I/O), `norecover`, `nobackfill`, `norebalance`, `noout`, `nodown`, `noup` or `noin`, or clearing `noout` while a rolling update is running, asks first. `noautoscale` is listed from Proxmox VE 9.2.23
- **Pools** — each pool's size and min size, placement groups, autoscaler mode and CRUSH rule, with *erasure* beside an erasure-coded pool. **Edit** (`manage:ceph`) reads the pool's settings as it opens and sends only what you change, as a task: **Size**, **Min. size**, the autoscaler mode, **CRUSH rule**, **# of PGs**, **Min. # of PGs**, **Target ratio** and **Target size** (GiB). A new size moves Min. size to half of it, a min. size above the size is refused, as Ceph refuses it, and emptying a target clears it. An erasure-coded pool's size and rule are its profile's and cannot be changed. **Create pool** has the same fields and a **Name**, and starts as Proxmox's does: Size and Min. size from the cluster's defaults (3 and 2 when it has none, or they cannot be read, which it says), the autoscaler **on**, the first CRUSH rule, 128 PGs, and **Add as Storage** ticked, which also adds an RBD storage of the pool's name, so the name must then be a storage ID. That needs `Datastore.Allocate` on `/storage` for the API token: without it Proxmox refuses, and the dialog says to untick the box or grant it. A min. size of 1 asks first. A **Placement group calculator** suggests a PG count. **Delete pool** asks you to type the pool's name, and with **Also remove the storages that use this pool**, ticked as Proxmox always has it, also removes the RBD storages Proxmox manages for the pool (an external one is kept; the API token needs `Datastore.Allocate` on `/storage`). The task fails while such a storage still holds disks
- **Monitors** — each monitor's host, status (*Running, in quorum*, *Stopped* or *Unknown*), address, version and rank, and under it the **Managers** (host, status *Active* or *Standby*, address, version). **CephFS** — the **Metadata servers** (host, status, the file system and rank each serves, address, version) and the file systems with their metadata pool and every data pool. **Create CephFS** (`manage:ceph`) asks for a name (*cephfs*), the placement groups of the data pool (128) and whether to **Add as storage** (ticked), and says so when no metadata server is on standby, which Proxmox needs; it makes the pools `<name>_data` and `<name>_metadata` as a task needing `Sys.Modify` on `/`. Destroying a CephFS is API-only, as in Proxmox's GUI (`DELETE /clusters/{id}/ceph/fs/{name}`, Proxmox VE 9.1.18 or later, with optional `remove-storages` and `remove-pools`). A monitor, manager or metadata server has a menu with **Start** (while stopped or unknown), **Stop**, **Restart** (`manage:ceph`) and **Syslog** (`manage:node`), each acting on that one daemon on its own node and asking you first. **Create**, in the header of each of the three panels (`manage:ceph`), makes a monitor, manager or metadata server on the host you pick (a metadata server also takes an ID, the host's name until changed, so a host can run several), and **Destroy** in the menu removes one on its host and asks first; for a monitor it also asks Ceph whether that is safe, and goes ahead only with **Destroy anyway** and the box ticked (Proxmox refuses the last monitor itself). Both run as tasks and need `Sys.Modify` on `/`. Stopping or restarting a monitor or metadata server also asks Ceph whether it is safe (Proxmox's console asks before a stop only), and stopping or restarting the active manager is refused while no manager is on standby, as Proxmox's rolling restart refuses it: when the answer is no, such as for the last monitor or the last active metadata server, the reason is shown and the action goes ahead only with **Stop anyway** or **Restart anyway** and the box ticked. Starting or stopping a whole node or type is not offered. **Restart all**, in the header of the OSDs, Monitors, Managers and Metadata servers panels (`manage:ceph`, once every node runs Proxmox VE 9.2.5 or later), starts Proxmox's rolling restart of every daemon of that type, each after Ceph reports the previous one back up and the next safe to stop, as a task. For OSDs it starts on the first node that hosts OSDs (each listed with its OSD count), or takes **All nodes**, and has **Only OSDs running an older version than their host has installed** (after a package upgrade without a reboot), with the count affected; allow about 2 minutes per OSD. The dialog lists the health checks Ceph says refuse the restart, muted ones included when Ceph says they still block: a warning needs **Force** (which steps past non-benign warnings, such as an OSD map flag like `noup` or `pause`, for an OSD restart), an error cannot be forced past, and **Dry run** writes the plan to the task log and restarts nothing in either case. Where Ceph's health cannot be judged (a node older than Proxmox VE 9.2.12, or an unreadable status) the dialog says so and offers no Force. It warns while a rolling update is running. The API always carries `dry_run`, required: a restart is `dry_run: false`. A dry run is audited as its own action; a real run records the HEALTH_ERR checks Ceph reported when it was sent, and a run with `resume` (which skips Proxmox's entry health check, so it needs `force`) records that. A restart started in Proxmox is filed in the Ceph History too. The API token needs `Sys.Modify` on `/`; Proxmox passes it to its calls to the other nodes
- **Configuration** — read-only views of Proxmox's Configuration panel: **File** (the cluster's `ceph.conf`), **Database** (Ceph's `config dump`: section, option, value, level, whether it changes at runtime, and its mask; filter by section or option) and the **CRUSH map** in text form. The token needs `Sys.Audit` (or `Datastore.Audit`) on `/`. The File and Database views need `manage:ceph`, not just `view:ceph`, and each read is written to the audit log, because the masking below cannot be complete; without `manage:ceph` only the CRUSH map is offered. A value is never sent to the browser when its option name holds a credential word (password, secret, token, key, pass, creds, bearer and the like; `keyring` and `keystone` are not), when it is a JSON value holding such a key at any depth (such as a remote cluster's token in the dashboard's multi-cluster setting), or when it is shaped like a cephx key, a JWT or a PEM block, whatever its name. The database lists such a value as *Hidden*; the file shows `(set)` in its place, also for commented-out lines and the lines a backslash continues. The user and password of a URL, or of a proxy written as `user:pass@host:port`, are removed the same way. A failed read shows a fixed message, not Proxmox's text
- **Log** — Proxmox's Ceph log (`/var/log/ceph/ceph.log`) of one node, newest lines first, 500 a page, with first, previous, next and last; the range shown is the log's own line numbers. The node picker defaults to a node running a monitor, the only kind that has the log; another node answers that it has none. The token needs `Sys.Syslog` on `/nodes/{node}`
- **History**

**Before a daemon stops or an OSD goes out,** Nexara shows the hosts serving data, the OSDs up and in, and each pool's redundancy, and warns *Redundancy will be reduced* or *This can stall guest I/O*, in which case the button reads "… anyway". This assumes host-level failure domains. That redundancy assessment advises and never blocks, and reads **Safety check unavailable** when it cannot be worked out. **Stop** and **Restart** of an OSD that is up also ask Ceph itself whether it is safe, as Proxmox does before a stop (the API token needs `Sys.Audit` on `/`). When Ceph says no, or cannot be asked (no active manager, say), the plain button is disabled; tick *I understand…* and use **Stop anyway** / **Restart anyway**, which is recorded in the audit log with Ceph's answer. An OSD that is already down is not asked.

**While a node is down,** the tab keeps reading through the others. A read that the cluster's API address cannot pass on to the node it asked is asked once more of each other node. When the node behind the API URL is the one down, a read that finds it gone — refused at once, or silent for 10 seconds — is repeated once through the node Nexara switches to (see [When the Node Behind the API URL Is Down](#when-the-node-behind-the-api-url-is-down)). A node without Ceph installed, such as a compute-only member, is skipped by reads and changes alike: Proxmox refuses there before doing anything, so the next node is asked. Otherwise changes are never retried: a pool or OSD action that cannot reach its node fails and says so.

Creating or destroying an OSD is not offered.

---

## Networking

### Network Interfaces

A cluster's **Configure** → **Networks** → **Interfaces**, after picking a node in the panel's node filter (it starts at **All nodes**), or a node's **Network** tab. **Create interface** offers a Linux bridge, bond or VLAN and an OVS bridge, bond or IntPort, each with Proxmox's own options for that type. An edit opens from a fresh read of the interface, as Proxmox's does. Edits stay pending until you apply them, and **Pending changes** below the interfaces shows them as Proxmox's diff of the pending configuration against the running one.

**VRF and IPv4 forwarding** (Proxmox VE 9.2.34 or later on the node; an older node shows neither). Every interface but an OVS port or bond takes a **VRF** (empty is **No override**; with `view:network` the field offers the `vrf_<zone>` of each applied simple zone with a dedicated VRF on the node, as Proxmox's picker does, and a name you type is kept) and **IPv4 forwarding**: **Default**, **Enabled** or **Disabled**. Picking a VRF while forwarding is at Default sets it to Enabled, as an uplink in a VRF needs; undoing the VRF sets it back, and forwarding you chose yourself is kept. With a gateway set, a VRF picked warns that the gateway then applies only within the VRF and that moving the management or cluster interface into one can cut the node off. An SDN fabric's interface gets its VRF from the fabric: one it has can only be removed, and one without cannot be given one. On an edit, an emptied VRF or forwarding back at Default is removed from the interface. A node's **Network** tab shows both as columns, the VRF under the interface's name on a narrow screen.

**Alternative Names** (Proxmox VE 9.0 and later) are the other names the kernel knows an interface by, such as `enp1s0` for `eno1`: a column on a node's **Network** tab when some interface has them, and a read-only field in the interface's editor. Nothing about them can be changed from here.

**Apply config** makes every pending edit live and reloads the node's network, and **Revert** discards every pending edit. Both act on edits made outside Nexara too, and both ask first; the Apply confirmation shows the diff. With nothing pending both are off. If Nexara could not read the pending changes they stay on, and the confirmation says so. A bad configuration can cut the node off from Nexara, and then needs fixing from its console. `view:network`, `manage:network` and `delete:network` gate reading, changing and deleting.

**Hosts file** (a node's **Network** tab, `view:node`; Proxmox needs `Sys.Audit` on `/`). The node's `/etc/hosts` as Proxmox's Hosts view shows it, with **Save** and **Revert** (`manage:node`; `Sys.Modify` on the node). The whole file is written back with the digest it was read with, so a file changed elsewhere since is refused with a conflict, never overwritten; reload it and apply the edit again. Keep the node's own name resolving to its cluster address, or the node stops working in the cluster. An edit that adds, removes or changes a line naming a cluster node (its name or FQDN) or a loopback address also needs `manage:cluster` (Manage cluster, which the Operator role holds; a custom role with only `manage:node` cannot), as does giving `localhost` another address, and any node Proxmox lists counts, since such a line decides where the cluster reaches that node; the editor warns, and the server answers 403 otherwise. A refused save (a stale digest) keeps your text; **Revert** takes the file as it is now. The audit log records that the file was written and how many lines it has, never its text.

### Cluster Firewall

A cluster's **Configure** → **Firewall** has **Rules**, **Templates**, **Aliases**, **IP sets**, **Security groups**, **Log**, **Options** and **History**.

- **Add rule** has Proxmox's fields: direction (**forward** from Proxmox VE 8.3), action, interface, source and destination (the cluster's aliases and IP sets are offered), macro, protocol, ports or ICMP type, log level and comment. A macro clears the protocol and ports. A new rule starts disabled, as in Proxmox: tick **Enable** to enforce it. **Insert security group** adds a rule that applies a group. Rules go in at the top, live within about 10 seconds. Each rule has **On**, **Move up** and **Move down**, **Edit**, **Copy** and delete (`delete:network`); a rule Proxmox cannot parse is marked *Proxmox skips this rule*, with the field in red and Proxmox's message on it
- **Options** has Proxmox's rows: the firewall, **ebtables**, **Log rate limit** and the **Inbound**, **Outbound** and **Forward policy** (forward from Proxmox VE 8.3). **Disable firewall** asks first, since it stops every cluster, node and guest rule being enforced at once; the other changes take effect immediately. A change made in Proxmox meanwhile makes Nexara's refused, and the options are read again. **Edit** on the log rate limit sets whether it applies, the rate per second, minute, hour or day, and the burst (0 to 10000); Proxmox refuses a limit iptables cannot apply, and its message is shown. **Reset to default** goes back to Proxmox's one a second with a burst of 5
- **IP sets** must be empty to delete. A set's **Edit** renames it or changes its comment; an entry is added and edited with its address (the cluster's aliases are offered), **nomatch** and comment, and an entry Proxmox cannot resolve is marked red. **Edit** on an alias changes its name, address and comment. Renaming an alias or an IP set does not update the rules or IP sets that name the old name, in Proxmox either. Select a **security group** to list its rules below it, with the same editor and actions; a group's rules take no interface and no other group, and a group must be empty to delete. **Edit** on a security group renames it or changes its comment, and Proxmox renames the group in every rule that uses it: the cluster's, the nodes' and the guests'
- **Log** shows a node's firewall log: **Live**, the newest lines, read again every 10 seconds, or a **Time range** between **Since** and **Until** (three days back to now at first), which reads Proxmox's rotated logs too. A log longer than 500 lines pages through them
- Adding an alias, IP set, entry or security group needs `manage:network`, and deleting one `delete:network`, as every firewall delete does. An alias or an entry changed in Proxmox since its list was read is not deleted; the list is read again

> **Renaming a security group asks first.** Proxmox renames the group in every rule that uses it. To do so it re-saves every node's and guest's firewall file, dropping comment lines and any line its version cannot read, and deletes a file left empty. A comment edit re-saves only the cluster's file and does not ask.

### Node Firewall

A node's **Firewall** tab lists the node's rules with the cluster's editor and actions (`manage:network`; deleting one `delete:network`), and its log (**Show log**), with the cluster log's **Live** and **Time range** views.

Below the rules are the node's **Options**, as Proxmox's node Options grid has them: **Firewall**, the SMURFS and TCP flags filters, NDP, **nftables** (Proxmox VE 8.2 or later on the node), `nf_conntrack_max`, `nf_conntrack_tcp_timeout_established` and the log levels, with `log_level_forward` from Proxmox VE 8.3. Each is saved as it changes (`manage:network`), with the digest of the read on screen; a change made in Proxmox meanwhile makes Nexara's refused, and the options are read again. An integer emptied is reset to Proxmox's default. Turning **Firewall** on or off asks first, and so does **nftables** either way: it switches the node to the proxmox-firewall service, a tech preview on Proxmox VE 8, and is what makes forward rules apply. A line above the rules says when the node's firewall is off. The API takes the other options too (conntrack timeouts, synflood protection and conntrack helpers), as Proxmox's own GUI does not.

> **A change that can lock the hosts out asks first.** An enabled inbound DROP or REJECT that names no address, port, protocol or macro (an interface alone still counts) drops every packet no rule ahead of it accepts: on a node, or in the cluster's rules, which Proxmox applies to every node, it can cut off access — the web UI and API, SSH, and Nexara's own connection. Adding, editing, turning on or moving such a rule up, and turning off, moving or deleting an ACCEPT or a security group rule ahead of it, asks first. A node's rules come ahead of the cluster's, so the node's tab also asks before turning off, changing or deleting one of its ACCEPTs or security group rules while the cluster's rules hold such a rule.

### Guest Firewall

A VM's or container's **Firewall** tab (`view:network`) says what keeps its rules from applying: they apply only while the cluster firewall and the guest's own firewall are on, and only on network devices with **Firewall** ticked. A switch picks what is shown, in Proxmox's order: **Rules**, with the cluster's editor and actions; **Options**, as Proxmox has them (**Firewall**, DHCP, NDP, router advertisement, MAC and IP filter, the inbound and outbound policies and log levels), each saved as it changes (`manage:network`); **Aliases** and **IP sets**, the cluster's own editors on the guest's firewall (adding and editing `manage:network`, deleting `delete:network`), whose entries may name the guest's aliases and the cluster's; and **Log**, the lines of the node's firewall log that start with the guest's VMID, with the cluster log's **Live** and **Time range** views (`view:network`). Turning the guest's firewall on or off asks first, naming an inbound policy that drops or rejects and a cluster firewall that is off. Turning on **IP filter** asks first too: a network device may then send only from the addresses in its `ipfilter-net<N>` IP set (add it under **IP sets**), and with none a VM's device keeps only its link-local IPv6 address.

### Firewall Templates

**Firewall** → **Templates** holds reusable rule sets that belong to Nexara rather than one cluster, so listing, creating and deleting them needs an instance-wide `view:network`, `manage:network` or `delete:network`. A rule has a direction, action, protocol, destination port and comment. The page cannot edit a template; `PUT /api/v1/firewall-templates/:id` can.

**Apply to cluster** (`manage:network` on the cluster) only adds rules, and never replaces what is there. The template's rules go to the top of the cluster's list, above your existing rules, in the template's order. Rules are matched from the top, so a broad `DROP` or `REJECT` in a template comes before every rule the cluster already has and can lock you out of the cluster. The dialog says how many rules it adds and where, and warns when the template has a `DROP` or `REJECT` rule. A rule Proxmox rejects is skipped, and a message then says how many of the template's rules were added.

### SDN

A cluster's **Configure** → **Networks** → **SDN** has **Zones** (simple, VLAN, QinQ, VXLAN, EVPN), **VNets** (expand one for **Add subnet**, with **Enable SNAT** and a **DHCP range**), **Controllers** (EVPN, BGP, IS-IS), **IPAM** (Proxmox, NetBox, phpIPAM) and **DNS** (PowerDNS). Changes to zones, VNets and subnets stay pending until **Apply changes**, which asks first. **Dry-run** beside it shows, for a node you pick (Proxmox VE 9.1.9 or later), what the pending configuration would change in its FRR and SDN interfaces files; passwords and keys in the diff are hidden by Nexara before it is shown. **Revert** (Proxmox VE 9.0 or later; needs `manage:network` and `delete:network`) lists the pending changes and discards every one of them, other people's too, after you type `revert`; a change to a listed object staged after the list was read, a second edit included, is refused (409) rather than discarded unseen. Pending fabrics, route maps and prefix lists are discarded too but are not listed or checked; the audit row names them as unlisted. IPAM entries made when objects were created stay. The audit row lists what was discarded. Through the API, `POST /sdn/lock` takes Proxmox's SDN lock and answers its `lock_token`; while it is held every SDN write, apply and revert must carry `lock-token` or is refused with 423, and `DELETE /sdn/lock` releases it. A write that meets a held lock without its token gets 423; Proxmox's lock never expires, so if the holder is gone, release it with `DELETE /sdn/lock` and `force: true` (the audit row names the likely holder). The token is a credential: it is never logged or audited. A guest's network device offers a node's VNets beside its bridges to a user with `view:network`, `manage:vm` or `manage:container` on the cluster, as Proxmox offers a VNet to whoever may audit or use it.

The SDN **Status** view (`view:network`) lists every node by every zone, with the zone's state on that node (available, pending or error); an offline node shows as one Offline row; a node that could not be read says so in its row. A cell opens the zone on that node: its VNets with status and message, and, on Proxmox VE 9.1 or later, **Bridges** with each port's guest, and for an EVPN zone the **IP-VRF** routing table and a VNet's **MAC-VRF**. Proxmox lists only the zones and VNets the cluster's token may audit.

A zone's editor has Proxmox's fields for its type: a VLAN zone needs a bridge, a QinQ zone a bridge and a service VLAN, an EVPN zone a primary controller and a VRF-VXLAN tag; a simple zone can run **Automatic DHCP**. A new zone's **IPAM** starts as the built-in `pve`, which Proxmox requires; the cluster's token then needs SDN.Use on `/sdn/ipams/pve`, and without it Proxmox answers that it *could not find ipam plugin pve*. IPAM, DNS, controllers and nodes are picked from the cluster's own lists. **Edit** reads the zone afresh; if someone changes the SDN configuration before you save, the save is refused and **Reload** reads it again. A simple zone has **Dedicated VRF** and **Static routes** (destination prefix, gateway, interface, distance) when every node runs Proxmox VE 9.2.34 or later; the routes need the VRF, a VRF cannot be unticked while routes remain, and changing the routes, nodes or VRF of a zone that has routes needs `Sys.Modify` on every node of the zone, which Proxmox refuses otherwise. On an older node they show here but are edited in Proxmox.

**DHCP mappings** (Proxmox VE 8.1 or later, with the built-in `pve` IPAM) lists, per VNet of a zone with DHCP, the addresses it hands out: name and VMID (linking the guest), subnet, IP address, MAC address and whether it is the gateway. **Add mapping** on a VNet reserves an IP for a MAC; **Edit** changes a mapping's IP and VMID but not its MAC, and **Delete** removes it after asking. A mapping is written to Proxmox's IPAM at once, with nothing to apply, and the gateway row cannot be changed. Needs `view:network`, `manage:network` and `delete:network` respectively; through the API the routes are `GET /sdn/ipams/pve/status` and `POST|PUT|DELETE /sdn/vnets/{vnet}/ips`, which take no `lock-token`.

A VNet's **Tag** follows its zone's type, as in Proxmox: none in a simple zone, required in a VLAN, VXLAN or EVPN zone, optional in QinQ; **VLAN Aware** is not offered in an EVPN zone. Saving a VNet whose zone no longer takes its tag or VLAN Aware removes them. Proxmox refuses to delete a VNet that still has subnets. A subnet is listed by its network (`192.0.2.0/24`), with its **DNS Prefix**, which puts its hosts under `<host>.<prefix>.<zone's DNS zone>`.

A controller's editor has Proxmox's fields for its type. A BGP controller needs a node, an ASN and peers, and an IS-IS controller a node, a domain, a network entity title and interfaces; both are named after their node (`bgp<node>`, `isis<node>`) until you type another ID. An EVPN controller has its own ID and, from Proxmox VE 9.2, a BGP mode, peer group and nodes. Route maps and fabrics are typed by name. An external IPAM or DNS plugin can pin a self-signed certificate by its SHA-256 **Fingerprint** (Proxmox VE 8.4 and later); only phpIPAM takes a **Section**, and PowerDNS takes a **TTL**. Proxmox contacts the plugin's URL when it is saved and refuses one it cannot reach.

Each SDN grid has a **State** column, as Proxmox's: *New*, *Changed* or *Deleted* for a change not yet applied, with the changed settings in its tooltip, and the grid shows the values the next **Apply changes** makes live. A deleted object stays listed, struck through and without Edit or Delete, until then.

### VNet Firewall

On Proxmox VE 8.3 and later, **Configure** → **Networks** → **SDN** has a **VNet firewall** view (`view:network`). Pick a VNet from those already applied (a VNet only just created is not listed until **Apply changes**), then **Rules**, with the cluster's editor, or **Options**: **Firewall** (off by default), **Forward Policy** (`ACCEPT` or `DROP`) and `log_level_forward`, each saved as it changes (`manage:network`). Proxmox takes only the forward direction, security groups and no interface in a VNet's rules. They are enforced only by the nftables firewall (`proxmox-firewall`), which is off by default: a node on the default iptables firewall ignores them, however they are set here. Proxmox VE 8.3 drops `log_level_forward` when it reads a VNet's options (Proxmox bug 5925, fixed in 8.4), so the setting shows its default there although it was saved. A rule list or an option set that changed since it was read is refused, and reloaded. Turning the VNet firewall on or off asks first, naming a `DROP` forward policy.

---

## Certificates (ACME)

A cluster's **Configure** → **Certificates** reads with `view:certificate` and changes with `manage:certificate`, which among the built-in roles only Admin holds.

- **Accounts** are read-only here and listed by name, as Proxmox lists them: Proxmox allows reading, adding, editing and deleting an account only for `root@pam`, and Nexara connects with an API token, so manage them in the Proxmox web UI. The API still has routes for them, and they answer 403 with that reason.
- **Plugins** — the list shows each plugin's type, API, validation delay (**Default (30 s)** when none is set), whether it is **Disabled**, and its nodes when it has any; the DNS credentials are never shown. **Add plugin** takes Standalone (HTTP) or DNS with its **Validation delay (seconds)** (30 by default). **Edit** (the pencil, on a DNS plugin) changes its validation delay, API and credentials, and sends only what you changed. The stored credentials are never shown: leave the fields empty to keep them, or fill them in (or, for a provider the form has no fields for, type the API data as KEY=VALUE lines) to replace the whole set. A new DNS API needs its credentials entered, because the stored ones are only ever sent to the provider they were saved for. If the plugins changed meanwhile, Save is refused and **Reload** starts over. A plugin can also be deleted
- **Node certificates** — pick a node. Each certificate shows its subject, issuer, names, validity, fingerprint and public key; **View certificate** opens Proxmox's fields for it with the PEM, read-only, and **Copy**. Its ACME domains are listed from both places Proxmox keeps them, the six domain slots and the standalone domain list of the node's `acme` setting, with each one's challenge, HTTP or DNS. **Add domain** (up to 6) and **Edit** set a slot. **Remove**, once confirmed, deletes a slot or takes the domain out of the list. **Change account** picks the ACME account the node orders with, and keeps its domains. Both are refused, with *changed since it was read*, when the node's configuration changed since the list was read. **Order certificate** needs a domain and restarts `pveproxy`. When the node already serves a certificate of its own, custom or ordered before, the confirmation says the order replaces it, and the order goes with Proxmox's `force`, as Proxmox's own view always sends it; the confirmation also warns when the node's ACME account is not among the cluster's. **Renew** always forces a renewal, and Proxmox then revokes the old certificate. Both ask first. If Nexara pinned the certificate of the node it connects through, a new one there breaks the pin: see [When a Node's Certificate Changes](#when-a-nodes-certificate-changes). **Upload** installs a custom certificate chain, with the private key when the node has none or should change it (an empty key keeps the one it holds, if any), and reloads `pveproxy`, as Proxmox's own window does (it always sends `force`); **From file** reads the chain or the key from a file. The key is sent to Proxmox only: never stored, logged, audited (the row says only that one was supplied) or shown again. **Delete** shows when the node serves a certificate of its own, and removes it with its key, so the node serves its self-signed certificate again. Both need `manage:certificate` and `manage:cluster`, because whoever chooses the key a member serves also chooses the fingerprint Nexara's failover then trusts. Both confirm with a warning about the pin and, afterwards, say when it applies; neither re-pins, which stays the explicit step in [When a Node's Certificate Changes](#when-a-nodes-certificate-changes). A certificate with under 30 days left reads **Expiring**. Revoking is API only

---

## Device Passthrough

Proxmox lets only the `root@pam` user pass a host device straight through to a VM — a USB device by vendor/device ID or by port (`usbN: host=…`), or a PCI device by its address (`hostpciN: 0000:01:00.0`) — and it checks for that user by name. An API token is `user@realm!tokenname`, never `root@pam`, even when root owns it. Nexara connects to every cluster with an API token, so it passes a device through the one way Proxmox allows a token: a cluster **resource mapping** (Datacenter → Resource Mappings in Proxmox), which the VM names as `usbN: mapping=<name>` or `hostpciN: mapping=<name>`.

### USB Devices

In a VM's **Hardware** tab, **Add device → USB device** offers:

- **Mapped device** — a mapping that already exists. Each one shows what Proxmox reports for the VM's node: a warning when the mapping has no entry for that node, an error when its entry names hardware the node does not have. Such a mapping can still be picked, but Proxmox will not start the VM on that node with it.
- **Host device** — this device, on whichever port it is plugged into.
- **Host USB port** — this device, on this port. Use it to tell two identical devices apart.
- **SPICE port** — a device redirected from the SPICE client.

A mapped or SPICE device's row has **Edit**, which opens the same dialog on it.

For a host device or port, Nexara reuses the mapping that already passes exactly that device on the VM's node. Otherwise it creates one, named after the device (you can change the name first), with a single entry for the VM's node, and then adds the device to the VM's pending changes. The mapping is created as soon as you confirm, and stays if you then discard the pending change; the next time you add that device, Nexara reuses it. Creating a mapping needs the Nexara permission `manage:cluster`, and the cluster's API token needs `Mapping.Modify`, which Proxmox's `Administrator` role has and `PVEAdmin` does not. Attaching an existing mapping needs `Mapping.Use`, which both roles have. Proxmox keeps mapping creation away from `PVEAdmin`, but Nexara's built-in Operator role holds `manage:cluster` and can create mappings.

Two things work differently from passing a device straight through in Proxmox:

- **A mapped device must be present when the VM starts.** Proxmox checks the mapping at start and refuses to start the VM if the device is missing or, for a port mapping, if a different device is on the port. A direct passthrough starts without the device.
- **Nexara maps the device on one node.** It creates the entry for the VM's current node. For the VM to start on another node, give the mapping an entry for that node (see [Managing mappings](#managing-mappings)).

A USB device passed through directly in Proxmox (`host=…`) is listed in the Hardware tab under its device name, and the row says that only `root@pam` can remove it: Proxmox refuses the change to anyone else. Remove it in Proxmox, then add the device again here if you want Nexara to manage it.

### PCI Devices

**Add device → PCI device** offers:

- **Mapped device** — a PCI mapping that already exists, with what Proxmox reports for the VM's node: a warning when the mapping has no entry for that node, an error when an entry names a device the node does not have or that no longer matches it. A PCI mapping may have several entries for one node; the VM then gets the first of those devices that is not in use when it starts.
- **Host device** — a PCI device of the VM's node, listed by IOMMU group. Tick **All functions** to pass the whole device through, every function as one — a graphics card with its audio function, for example.

For a host device, Nexara reuses a mapping whose only entry for the VM's node passes exactly that device, or creates one as it does for USB, with the same permissions. Nexara builds the new mapping from what the node itself reports for the device — its vendor and device IDs, its subsystem IDs, its IOMMU group, and whether it can provide mediated devices — because Proxmox refuses to start a VM whose device does not match its mapping in every one of them. If the node's device list is not available, type the device's address instead, for example `0000:01:00.0`: Nexara still reads the device from the node when it creates the mapping.

The dialog also offers **PCIe**, only when the VM uses the q35 machine type, where it is ticked by default (Proxmox refuses to start any other VM with it); **ROM-BAR**, on by default; and **Primary GPU**; and **Vendor ID**, **Device ID**, **Sub-vendor ID** and **Sub-device ID**, which override the IDs the guest sees (`0x` and four hex digits; empty keeps the device's own). For a mapping set to provide mediated devices, or a single host device that can, **MDev type** lists the types Proxmox reports for it, with how many are still free; picking another device or mapping clears it. It never sets a ROM file, which Proxmox lets only `root@pam` set. A mapped device's row has **Edit**, which opens this dialog on it and keeps what the dialog has no field for, such as `legacy-igd` and `driver`.

**A passed-through device leaves the node.** When the VM starts, Proxmox takes the device away from the node's own driver — and every other device in its IOMMU group except PCI-to-PCI bridges — whether or not the node is using it. A PCI mapping can name any device the node reports, including the controller its own disks are on or the network card its cluster network runs over, and anyone with `manage:vm` can then attach it to a VM. Passing such a device through can cut the node off its disks or its cluster, and gives the guest direct access to whatever is attached to it. So the dialog lists what it can tell — a storage, network or USB controller, and the other devices in the IOMMU group (its device list leaves out memory controllers, processors, and host and ISA bridges, which Proxmox takes too if they share the group) — and says so when it cannot tell at all, for an address you typed or a device its list does not hold; it adds the device only once you confirm the node does not need it. It weighs the VM's current node: a mapping's devices on other nodes are taken from those nodes when the VM starts there. Grant `manage:cluster`, which creates mappings, and `manage:vm` with that in mind.

A PCI device passed through directly in Proxmox, or one with a ROM file, says in its row that only `root@pam` can remove it, as a direct USB passthrough does.

As for USB, a mapping Nexara creates has an entry for the VM's current node only. The cluster's **Configure** → **Resource mappings** gives it one for the other nodes the VM may run on, and manages PCI mappings the way it manages USB ones (see [Managing mappings](#managing-mappings)).

### Managing mappings

A cluster's **Configure** → **Resource mappings** lists its USB mappings and its PCI mappings, each in a panel of its own, **USB devices** and **PCI devices**. The USB panel lists each mapping with each node entry: the node, the device's vendor:product ID, and the port, or *Any port* for a mapping that follows the device. Every entry shows what Proxmox reports when it checks the mapping **on that node**: *OK*, the problem (the device is missing, or a different device is on the port), or *Not checked* with the reason — the node is offline or not a node of this cluster, it did not answer in time, the mappings changed while they were being checked, or Nexara could not read the cluster's node list (it then checks no node rather than guess which names are real). A node that was not checked is never shown as OK. Proxmox lists only the mappings the cluster's API token may see.

With `manage:cluster` (and `Mapping.Modify` on the cluster's token, as for creating one), the USB panel offers:

- **New mapping** — a name, a description, and a first entry: a node and a device on it, by ID or by port.
- **Add node** — an entry for a node that has none, so a VM using the mapping can start there. When the node has the same device as the mapping's other entries, it is picked for you.
- **Replace device** — point an entry at different hardware on the same node, after a device was swapped or moved to another port.
- **Remove** — drop one node's entry. VMs using the mapping will not start on that node until it has an entry again. Removing a mapping's last entry deletes the mapping.
- **Edit description**, and **Delete**.

A USB mapping has at most one entry per node. Proxmox itself would store two, but it then refuses to start any VM using the mapping on that node, so the tab flags such a mapping, and until the extra entry is removed Nexara saves no other change to it. Nexara also writes device IDs in lowercase, which is how Proxmox compares them when a VM starts: a mapping made elsewhere with an uppercase ID is repaired the next time Nexara saves it — any change will do, or **Replace device** with the same device.

**PCI mappings.** The PCI panel lists each mapping with its entries grouped by node — the device's address, its vendor:device ID (and its subsystem ID), and its IOMMU group — and shows when the mapping is set to use mediated devices or to allow live migration. A node may have several entries: they are alternatives, and a VM starting there takes the first of those devices that is not in use. Proxmox checks a node's entries together, and refuses to start a VM using the mapping on that node when any one of them fails, so the panel shows the check once for each node. With `manage:cluster` it offers **Add mapping** at the top — a name, a node, one of its devices, the *mediated devices* flag (it starts as the device has it) and **Live migration capable** (Proxmox VE 8.4 or later, experimental in Proxmox) — and, on each mapping:

- **Add device** — a device of any node, including one that already has entries: the node gets one more alternative. The devices its entries already name, as a whole or as one of their functions, are not offered.
- **Replace device** — point an entry at different hardware on the same node, in the same place among the node's entries. Picking the device it already names brings the entry's IDs and IOMMU group up to date with what the node now reports.
- **Remove** — drop one entry. The node keeps its other entries; when it was the node's last, VMs using the mapping will not start there until it has one again, and removing the mapping's last entry deletes the mapping.
- **Edit** — the description and both flags. Proxmox refuses to start a VM whose device and the *mediated devices* flag disagree, so changing that flag asks you to confirm. And **Delete**.

Nexara builds every entry it adds from what the node itself reports for the device, as **Add PCI device** does, and writes back the mapping's other entries saying what they said: nothing typed ever becomes an entry. It does write every entry the same way — device IDs in lowercase and the IOMMU group as a plain number — so, as for USB, an entry Proxmox refuses for an uppercase ID or a group written as `07` is repaired by any save of the mapping, or by **Replace device** with the same device. The dialog asks before adding a device the node may need, as **Add PCI device** does. The mapping's *mediated devices* flag must match every entry's device: while the mapping has other entries, the dialog refuses a device that does not match it — change the flag with **Edit** first — and a device replacing a mapping's only entry sets the flag to match, which the dialog says before you save. An entry that Nexara cannot read the way Proxmox does — one written by hand, say — is shown with the reason and can only be removed, since Nexara cannot save the mapping while it is there; removing it removes every such entry of the mapping at once. A mapping with no entries at all can only be deleted. The order of a node's entries is changed in Proxmox.

**Directory mappings** (Proxmox VE 8.4 and later). The **Directories** panel lists each mapping with one entry per node: the node, the host directory it shares, and what Proxmox reports checking the mapping on that node. A VM shares a mapping's directory through a VirtioFS device by the mapping's name. With `manage:cluster` the panel offers **Add mapping** (a name, a node, a path and a comment), **Add entry** for a node that has none, **Edit entry** for a node's path, **Remove entry**, **Edit comment** and **Delete**, each checked against the listing as for the other kinds. A path must be absolute and clean, hold none of `; , = ( )`, and not be, or sit inside, a system directory (`/etc`, `/usr`, `/bin`, `/sbin`, `/lib`, `/lib64`, `/root`, `/boot`, `/proc`, `/sys`, `/dev`, `/run`, `/var`, `/home`): a guest is given the whole directory, so Nexara refuses what Proxmox would accept. Proxmox checks that the directory exists only on the node it answers from; the other nodes show the problem in their check. An entry already stored in such a directory stays as it is, so a comment can still be edited. Deleting a directory mapping does not list the VMs that use it.

**Delete checks which VMs use the mapping first.** Proxmox deletes a mapping without looking, and a VM that still uses it will not start until a mapping of that name exists again. So the delete confirmation lists the VMs whose configuration names the mapping (a `usbN` or `hostpciN` of `mapping=<name>`), read live from each VM, and any VM it could not read — on a node that is offline, or that did not answer in time — which may use it too. The check needs `view:vm`, and it has limits worth knowing: it reads each VM's current configuration (pending changes included) but not its snapshots, so rolling a VM back to a snapshot taken while it used the mapping brings back its reference to the mapping; and it sees only the VMs the cluster's API token can see. The delete is on offer once the check has answered, and still is when it could not be done, with a warning. Each check reads every VM in the cluster, so it is limited to 10 a minute per user, one running at once per user and two per cluster, USB and PCI checks counted together; a check over a limit fails and says so. A user's newer check replaces their older one, so two windows — or a script — signed in as the same Nexara user can cancel each other's checks.

**A save can conflict.** Every change — deletes included — is checked against the mappings as the tab showed them. If anything changed in the meantime — in Proxmox or in another Nexara window — nothing is saved or deleted: the tab reloads the mappings and you check and try again. For a delete, Nexara makes that check itself just before asking Proxmox, whose delete has no such check: a delete confirmed as removing a mapping's only entry is refused if an entry was added since the tab loaded, though not one added in the instant between that check and the delete. Proxmox keeps each kind's mappings in one file — every USB mapping in one, every PCI mapping in another — and checks the whole file, so a change to a *different* mapping of the same kind also makes a save conflict.

**Who can attach a mapping.** Nexara reaches Proxmox with one API token, which can use every mapping in the cluster, so Nexara's own permission is the only gate: anyone who can manage a VM (`manage:vm`) can attach any existing mapping to any VM in that cluster: a USB device, a PCI device, or a VirtioFS directory. Proxmox checks `Mapping.Use` on each mapping for a user signed in to it; Nexara has no per-mapping permission, just as `manage:storage` covers every storage. Bear it in mind before giving a custom role `manage:vm`.

---

## VM Imports

Open **Imports** in the navigation rail to see imports and register sources for bringing existing VMs into Proxmox from ESXi/vCenter hosts or OVA/OVF appliances. Imports run as Proxmox tasks, so they show up in the task history and audit log like any other operation.

### Registering an ESXi / vCenter Source

1. On the **Imports** page, click **Add ESXi source** in the **Import sources** panel
2. Fill in:
   - **Storage ID** — the name Proxmox will use for this source (must start with a letter; letters, digits, `-_.` only)
   - **Server** — the ESXi or vCenter address, with a port after it (`esxi.example.com:8443`, `[2001:db8::5]:8443`) when the API is not on 443
   - **Username** / **Password**
   - Optionally tick **Skip TLS certificate verification** for self-signed ESXi hosts
3. Click **Register source**

The source is registered as a special storage on the cluster, and the VMs it exposes become selectable when importing.

The bin icon on a source in **Import sources** removes it. An ESXi source, or a store that holds nothing but imports, has its storage definition removed from Proxmox. A store that holds other content as well (an ordinary directory or NFS store that the import content type was enabled on) keeps its definition and everything on it, and loses only the import content type; that also needs `manage:storage`, so a role without it is not offered the icon on such a store. A source that an import started from Nexara is still reading cannot be removed until the import finishes or is cancelled: the dialog says so, and the server refuses it. (An import started in Proxmox itself is not seen.)

### Importing a VM

1. Click **Import VM** on the Imports page or **Create** → **Import VM** in the top bar, right-click a cluster in the inventory tree, or use the Ctrl+K command palette. The wizard's steps are Source, Inspect, Target, Customize and Review
2. Pick where the guest comes from:
   - **From import storage** — a VM on a registered ESXi source, or an appliance (an OVA or OVF file) on import-enabled storage. A bare disk image there is not listed: Proxmox imports a guest only from those
   - **Download OVA from URL** — paste a link and click **Check URL** to probe it; optionally override the filename, pick the storage, click **Download to storage** and wait, then choose it under **Source guest**
   - **Upload OVA** — pick a `.ova` file from your machine and click **Upload to storage**
3. Review the guest in the customize step — settings are grouped into **OS & System**, **CPU & Memory**, **Network**, and **Identity & options**
4. Start the import and follow progress in the history table

Proxmox-side defaults that trip up manual imports are handled automatically: UEFI (OVMF) guests get an EFI vars disk created, imported disks attach on SATA so the firmware can boot them, and the CPU type defaults to `x86-64-v2-AES` (required for Windows 11 guests). SATA has six slots: from the seventh disk on, each keeps its own slot, or goes on the first free SCSI slot when its own was a SATA one. A VMware guest's pvscsi controller stays when disks remain on it, since its VMware Tools driver is what lets the guest see them.

**Live import.** The Review step's **Live import (boot while disks stream in)** starts the VM at once and copies its disks in the background, in place of **Start the VM after the import completes**. It needs `execute:vm`. If the import fails, everything the VM wrote since it started is lost, so power the source off first and try it on a throwaway VM before relying on it. Cancelling a live import stops its VM.

### Import History

The history table shows **Name**, **Target**, **Source**, **Status** (pending / running / completed / failed / cancelled), and **Created**. Cancelling a running import asks whether to **Also delete the partially created VM**; that option destroys the guest, so it is offered only to a role that also holds `delete:vm`, and not for an import whose task has not reached Proxmox yet, which has no VM of its own. A live import's VM runs while it imports and stops when the import is cancelled, so cancelling one also needs `execute:vm`.

### Permissions

Importing is gated by a dedicated VM-import permission (`manage:vm_import`). Starting an import also needs `manage:vm`, since it creates a VM, and `execute:vm` to start the VM after the import or while it imports. Four operations additionally require storage-management rights (`manage:storage`) because they exercise or change storage configuration: probing a download URL, downloading it to storage, enabling import content on an existing storage, and removing it from a store that holds other content. **Upload OVA** takes either permission.

---

## Backup Management

### PBS Server Setup

1. Open **Backup** in the navigation rail
2. Click **Add PBS server**
3. Enter:
   - **Server name** — display name
   - **API URL** — PBS API endpoint (e.g., `https://pbs.example.com:8007`)
   - **API token ID** — e.g. `root@pam!nexara`
   - **API token secret**
   - **Associated cluster** (optional) — decides who may see the server: bound to a cluster, that cluster's grants apply; standalone, instance-wide ones. It is also the one cluster whose storage may be given this server's own token (see [Adding Storage](#adding-storage)). Coverage does not read it
4. Click **Connect**, accept the certificate the same way as for a cluster, and confirm

A server's name opens its own page (**Open server page**), which holds the server's administration; **Backup** keeps its datastores, snapshots and jobs. See [Proxmox Backup Server administration](#proxmox-backup-server-administration).

Registering a server lets Nexara read it; it adds no storage to any cluster. To back
guests up to it, add one of its datastores to a cluster: the cluster's **Storage** tab,
**Add storage**, **Proxmox Backup Server**, then pick the server (see
[Adding Storage](#adding-storage)).

### Managing Datastores

After adding a PBS server, Nexara syncs its datastores. For each datastore you can:

- View **usage statistics** and storage capacity. **Free** says when PBS itself estimates the datastore will be full, from a month of its usage, as PBS's Summary does: "Not enough data" until it has seven samples, "Never" while usage is not growing. **Backup groups** counts the groups that hold snapshots in every namespace, by type (VM, CT, Host), as PBS's Backup Count does. A **Bad chunks** figure appears while the last garbage collection left chunks a verify marked bad. The Usage chart's **30d (PBS)** window draws PBS's own month of usage as a percent of capacity ("Cache usage" for an S3 datastore), as its Summary does, beside Nexara's shorter windows of its own samples. Nexara's own projection from its week of samples is the **Forecast** chart
- Browse **snapshots** on the **Snapshots** tab: every datastore and namespace at once, or one datastore and one namespace (the root, or one below it) with the **Datastore** and **Namespace** filters, as PBS's own Content view shows one at a time. Each snapshot shows its **Namespace**, its **Verification** (Verified, Failed, or Not verified) and whether it is **Encrypted** (Encrypted, Signed, Mixed or No), as PBS's Content columns do. Opening a snapshot lists its files with their sizes, read from PBS, and names the key of an encrypted or signed one by its fingerprint's first eight bytes. A delete or owner change names the namespace it acts in
- Manage a datastore's **namespaces** from the Snapshots tab, once one datastore is picked (PBS 2.2 and later): **Add namespace** (`manage:backup`) below the namespace shown or another; with a namespace picked, **Remove namespace** (`delete:backup`) asks for its name, and removes it with the namespaces below it. Left unticked, **Delete all backup groups** keeps PBS to removing namespaces that hold none, and PBS says when it left any; ticked, every backup in them goes but the protected ones. A removal PBS makes in part is in the server's History too. **Move namespace** (`manage:backup`, PBS 4.1.9) gives it a new parent or name and shows the task. Nexara's PBS token needs `Datastore.Modify` on the parent namespace (both ends for a move)
- The Snapshots tab lists each **backup group**, one guest's snapshots in one namespace, above its snapshots, with their count, the last backup and the owner; click a group to fold its snapshots away. With one datastore and one namespace picked it also shows the first line of each group's note, and the groups that hold no snapshot yet, as PBS's own list gives them. A group's menu offers **Notes** (the whole note), **Change owner**, **Prune** (the group picked already), **Move** to another namespace (PBS 4.1.9, as a task) and **Remove**, which asks for the group's name and deletes every snapshot of it in that namespace; PBS keeps the protected ones and says so. Remove needs `delete:backup`, the others `manage:backup`
- **Verify** from the Snapshots tab (`manage:backup`), as PBS's Content view does: a snapshot's or a group's Verify starts at once (a snapshot is re-checked whatever its last verification, a group's snapshots verified more than 29 days ago), and, with one datastore picked, **Verify all** checks a namespace to the depth set, skipping snapshots verified in the last 30 days unless told otherwise; from PBS 4.0.22 it also takes the read and verify thread counts. **Prune all** applies keep counts to every group of the namespace shown, and the namespaces below it unless **Recursive** (PBS 2.2.2) is unticked. A **Dry run** (`manage:backup`) only lists, in the task's log, what would go; a real one (`delete:backup`) is confirmed first. Each shows the task it starts. Nexara's PBS token needs `Datastore.Verify`, and `Datastore.Modify` or `Datastore.Prune` for a prune
- **Protect/unprotect** snapshots
- **Change the owner** of a backup group, every snapshot of one guest: open a snapshot and click **Change** beside Owner (`manage:backup`). PBS adds backups to a group only for its owner, or for the owner's user when the owner is an API token, so a storage that signs in as anyone else fails with `backup owner check failed`. The dialog fills in the server's own token, unless it already owns the group. Nexara's own PBS token needs `Datastore.Modify` on the datastore for this
- **Delete** snapshots
- Change a datastore's options from its **Configuration** card (`manage:backup`), one row at a time with the pencil beside it, as PBS's own Options do: the **Garbage collection** schedule (or none, to run it only when started), **Verify new backups**, **Notifications** (PBS's global settings, or, the legacy way, mail to a recipient for each kind of job), the **Maintenance** mode (Read only or Offline, with a description; either is confirmed first, since backups to the datastore fail while it is in force), the **Tuning** options, and, from the PBS versions that have them, **GC on unmount** for a removable datastore and the **Snapshot time skew**. An S3 datastore's backend is shown, not edited. A datastore in maintenance says so beside its name, as "Read only: \<description>", and its Maintenance row counts the tasks still running that the mode waits on (writes, and reads too for Offline and Unmounting). Each editor reads the datastore again when it opens and sends only what you changed; if the configuration changed on the PBS meanwhile, Save is refused and **Reload** starts the editor over from the new configuration. Nexara's PBS token needs `Datastore.Modify` on the datastore
- A datastore's **Comment** is its notes, shown as Markdown in a section under the chart and Configuration card (the pencil edits it, `manage:backup`). From PBS 4.2.15 it holds several lines up to 8192 characters; before that, one line of 128, though a comment already holding line breaks opens in the multi-line editor so none are lost.
- Trigger **garbage collection** (**Run GC**, `manage:backup`), which then shows the task it started. The **Garbage collection** figure shows the schedule and how the last run ended, read from PBS's own GC status rather than the recent tasks, and **GC log** opens the last run's log. The Configuration card adds the next run, what the last run removed and left pending, and the **deduplication factor** (the data the backups refer to over the space it takes on disk). A PBS before 3.2 reports no outcome and no next run; they show a dash
- Edit a snapshot's **note** (`manage:backup`): the pencil beside Comment opens the whole note, every line, read from PBS when it opens
- **Prune** one backup group by retention rules: pick the group, set the counts you want kept (empty keeps everything) and **Preview**; Remove is offered only while the preview matches what is on screen, and needs `delete:backup` (a Preview, `manage:backup`)
- A datastore PBS cannot size (an unmounted removable one, or one that is offline or unreadable) shows a dash and the reason instead of 0 B, and is left out of capacity history, the forecast and reports
- **Mount** and **Unmount** a removable datastore (`manage:backup`, PBS 3.2.12), as PBS's Summary does: each is shown only for a datastore with a backing device, Mount while it is not mounted and Unmount while it is, and each opens its task. Unmount asks first, since backups and syncs to the datastore fail until it is mounted again. Mounting also runs the datastore's **Run on mount** sync jobs, so a mount that would run a job with **Remove vanished** (or when the jobs cannot be read) needs `delete:backup` too. Nexara's PBS token needs `Sys.Modify` on `/system/disks` and `Datastore.Modify` on the datastore. While a datastore is unplugged, offline or unmounting, Nexara does not read it and keeps its snapshot rows, so Coverage still counts its guests as protected
- View **datastore metrics** over time. The **I/O** chart reads PBS's own RRD over an hour, a day, a week, a month or a year, as PBS's Summary does: transfer rate and IOPS, and the **IO delay** in milliseconds once PBS reports the time its I/O took

### Sync, Verify and Coverage

The Backup page's top tabs are **Proxmox VE** (see [Proxmox VE Backups](#proxmox-ve-backups)), **Proxmox Backup Server**, **Veeam** and **Coverage**. Under a PBS server are **Overview**, **Snapshots**, **Replication**, **Verification**, **Prune**, **Tasks** and **History**:

- The **Server** panel, as PBS's own Dashboard has it, is on the server's page (see [Proxmox Backup Server administration](#proxmox-backup-server-administration)), with the PBS version in the header here
- **Replication** — the PBS server's sync jobs, pull and push (push jobs from PBS 3.3), with PBS's own columns: direction, local datastore and namespace, remote, remote datastore and namespace, max depth, owner, backup groups, transfer last, schedule, the last sync, how long it took and how it ended, the next run and the comment; the narrower ones fold away on a small screen. Holders of `manage:backup` add a pull job, or from PBS 3.3 a push job, edit one and run one now; **Show log** and **Run now** open the run's task. Holders of `delete:backup` remove one, after a confirmation; what it synced stays. The editor is PBS's Options tab: the local datastore and namespace; the owner, Nexara's own PBS token unless you change it (synced backup groups belong to it, and left empty PBS makes root@pam the owner); the schedule, hourly for a new job, or none to run it only on demand; the rate limit; a remote or local source (a push: the target), its datastore and namespace, picked from what the remote lists, or typed when the server cannot reach it; the max depth, **Remove vanished** and the comment. **Advanced** adds, as PBS's does, the job's id (left empty, one is made as PBS makes it), **Transfer last** (the most snapshots of each group to transfer), and from the PBS versions that have them **Group workers** (4.1.8), **Re-sync corrupt** (a pull's, 3.3), **Encrypted only** and **Verified only** (3.3.7), **Run on mount** (4.0.4) and **Unmount when done** (4.0.20), which follows Run on mount. The **Group filter** tab limits the job to some backup groups: include rows, of a backup type, one group, typed or picked from what the source holds (a remote's, as the server scans it; this server's, from its collected snapshots), or a regular expression, then exclude rows taken out after them; with no include row every group is synced. From PBS 4.1.9 an **Encryption** tab picks a push job's **Active encryption key** (not an archived one) and its **Associated keys**, or a pull job's **Decryption keys**, archived keys included, from the server's [encryption keys](#pbs-encryption-keys); a pull job refuses an active key, and PBS also asks the caller for `Sys.Modify` on each key. Keys decide what a job decrypts or encrypts, so setting or clearing one needs `manage:pbs` besides `manage:backup`, and so does any edit of a job that has keys other than its comment, schedule and rate limits; the tab is read-only without it. An edit reads the job afresh and sends only what you changed; if the job changed on the PBS meanwhile, Save is refused and **Reload** starts the editor over. A job with **Remove vanished** deletes the target's backups the source no longer has when it runs, so the box, and Run now of a job that has it, need `delete:backup` as well; without it the box cannot be ticked, a job that has it cannot be saved until it is unticked, and Run now is shut, each saying why. Nexara's PBS token needs Datastore.Audit and Datastore.Backup on the datastore and Remote.Read on the remote's (a push: Remote.DatastoreBackup there), Datastore.Prune for Remove vanished, and Datastore.Modify to make anyone but itself the owner. API only: `POST /pbs-servers/:pbs_id/datastores/:store/pull` and `/push` (PBS 3.3) run a job's options once, without a job, as PBS's CLI does; they need what the matching job needs, and are tracked as a task
- **Verification** — the PBS server's verify jobs, which re-check stored chunks for corruption, with PBS's own columns: datastore, namespace, max. depth, Skip verified, Re-verify after, schedule, last verification, duration, status, next run and comment (the narrower the screen, the fewer). **Add verify job** and each job's **Edit** (`manage:backup`) are PBS's own editor: the datastore (fixed once the job exists), the namespace and how many levels below it (empty is all), a schedule or none (the job then runs only when run now; a new job starts at daily), **Skip verified** with **Re-verify after** so many days (empty is never), a comment, and, from PBS 4.0.20, the read and verify threads, whose empty value takes the datastore's own defaults. Edit reads the job again when it opens and sends only what you changed; if the job changed on the PBS meanwhile, Save is refused and **Reload** starts over from the job as it is now. **Remove** (`delete:backup`) asks first; the snapshots the job verified keep their verification. **Run now** (`manage:backup`) and **Show log** open the job's task and its log. Nexara's PBS token needs `Datastore.Verify` on the job's datastore and namespace
- **Prune** — the PBS server's prune jobs, read live from the PBS, with PBS's own columns: datastore, namespace, max. depth, schedule, what it keeps, last prune, duration, status, next run (Disabled for a disabled job) and comment. **Add prune job** and each job's **Edit** are PBS's own editor: the datastore (fixed once the job exists), the namespace and how many levels below it, the prune schedule (required; a new job starts at hourly), **Enabled** (unticked, the job prunes only when run now), the keep counts (an empty one does not apply, and with none set the job prunes nothing) and a comment, saved as a verify job's are, Reload included. **Run now** is a real prune, of a disabled job too, so it asks first, naming the datastore, namespace and depth it prunes; it and **Show log** open the job's task and its log. A prune job deletes backups, so adding, editing, running and removing one take `delete:backup`; stopping its task takes `manage:backup`. **Remove** asks first, and removes no snapshot. Nexara's PBS token needs `Datastore.Modify` on the job's datastore and namespace. The datastore's Configuration card still sums up the prune jobs that cover it
- **Tasks** — the PBS server's own task log, so a stuck garbage collection or verify is visible without leaving Nexara. PBS filters and pages it, as in its own Tasks view: pick a **Since** and **Until** day, a datastore, a task type, a user, a result (OK, Unknown, Warnings, Errors) or **Running**, and step through 50 tasks at a time with the arrows. A result PBS reports as unknown reads as Unknown, not as a failure. PBS shows a token only its own tasks and the jobs it may run unless it holds `Sys.Audit` on `/system/tasks`, so a thin list can mean the token lacks it. A task's expanded log shows its last 5,000 lines when it is longer, and says how many there are, so the final result line is never cut off. A running task's log is read again as it runs, until it ends, and a stopped task's log (here and in a task's window) offers **Download**, the whole log as a file under PBS's own name. A running task offers **Stop** in its expanded row to holders of `manage:backup`, after a confirmation; PBS lets Nexara's token stop only the tasks it started unless it holds `Sys.Modify` on `/system/tasks`, and the stop is in the audit log
- **Coverage**, at the top level — the one that matters at review time. A strip of four figures counts **Backup targets**, **Protected** (backed up in the last 24 hours), **Stale** (longer ago) and **No backup**, over a searchable per-guest table showing how long ago each guest was last backed up; click a figure to list only those guests (it sets the search's Coverage filter, [Searching Lists](#searching-lists)), and click it again to list them all. A guest that has never been backed up reads "Never"

  Coverage spans **both providers**: freshness is taken from the newest restore point either PBS or Veeam holds, so a guest protected only by Veeam is no longer reported as unprotected. PBS counts only through a `pbs` storage in the cluster, for the datastore and **Namespace** it names: the same VMID in another namespace of the datastore may be another cluster's guest. A storage Nexara has never read, or whose backups its token may not see, counts only when the datastore it names is **the storage's ID**, and before Nexara first looks at a new storage, it counts the root of the datastore of that name. Its backups count as **PBS** once Nexara reads its server's snapshots there, and as **Proxmox VE** until then. Each row also carries an **eligibility** verdict — Veeam's own worker appliances and the VBR server are not backup targets, and counting them as unprotected is how a coverage view teaches operators to ignore it. LXC containers are reported as backup targets but not Veeam-capable, since Veeam cannot back them up and PBS can.

  A viewer holding `view:backup` but not `view:veeam` sees exactly the report that existed before Veeam support: no restore-point data and no eligibility refinement, rather than a partial answer

### Proxmox VE Backups

The backups Proxmox VE keeps on a cluster's own storages that hold backups (an NFS or SMB/CIFS share, a directory, CephFS and the like, and Proxmox Backup Server storages) are listed on the Backup page's **Proxmox VE** tab and on each guest's **Backups** tab, in its **Proxmox VE storage** panel, and count toward [Coverage](#sync-verify-and-coverage). A PBS storage of a server registered in Nexara is read from the server instead, once Nexara holds the server's snapshots of that datastore and namespace (**Counted under PBS**). Seeing any of it needs `view:backup`.

The **Proxmox VE** tab has **Storages** (each listing with its cluster, type, archives, guests, size, newest backup and how the last listing went), **Archives** (every archive on the clusters you can see, with the guest that holds its VMID) and **Schedules** (the clusters' [backup jobs](#backup-jobs)). A guest's panel lists its archives on every storage, says which storages could not be read, and has **Refresh** and **Prune**.

**How the list stays current.** Nexara lists every storage whose content includes backups every `BACKUP_ARCHIVE_SYNC_INTERVAL` (5 minutes by default, at least 60 seconds, 0 turns it off; see the [Configuration Reference](installation.md#configuration-reference)), and again as soon as a backup, a prune or a volume delete finishes. A shared storage is listed once per cluster, through an online node (one where Proxmox reports it active, when there is one), and a local one once per node. **Refresh** lists the cluster's storages at once and waits up to 45 seconds for it. A storage that is disabled, on a node that is down, or silent for 30 seconds keeps the archives of its last listing and says when it was read. Its archives are **Read-only** until a listing reads it again: Nexara acts only on what it could list.

**What the token may see.** Proxmox shows a backup only to a caller holding `Datastore.Allocate` on its storage, or `Datastore.AllocateSpace` there and `VM.Backup` on its guest, and leaves the rest out without an error, so a token with `PVEAuditor` alone sees every backup storage as empty. Nexara reads the token's permissions at each listing, and a storage whose backups it cannot see, or sees for some guests only, says so (**Token can't see backups here**, **Token sees some guests' backups only**).

**Acting on an archive.** An archive's row offers what your permissions allow. Each action goes through the archive's own node for a local storage, or an online node where a shared storage is active, and changes nothing when there is none or the archive is gone:

- **Restore** (`manage:backup`; over an existing guest also `delete:vm` or `delete:container`, and to start it after `execute:vm` or `execute:container`) has the dialog and options of [Restoring from Backup](#restoring-from-backup). An archive on a node's local storage restores on that node only. The archive is read on the restoring node before any guest is stopped. An archive whose kind Nexara cannot tell has no Restore
- **Delete** (`delete:backup`) asks first, then deletes the archive as a task. A protected archive cannot be deleted: remove its protection first
- **Edit notes** (`manage:backup`) edits the whole note; the lists show its first line. A note that names another guest is flagged: Proxmox's default note is the guest's name, so the archive may be an earlier guest's with this VMID, or this guest's before a rename
- **Protect** and **Remove protection** (`manage:backup`): a protected archive is kept from pruning and deletion. Proxmox limits how many of one guest's backups a storage keeps protected: its `max-protected-backups` option, or else 5 for a token without `Datastore.Allocate` there, and no limit with it
- **Show configuration** (`view:backup`, and `view:vm` or `view:container` for the archive's kind, both for one of no known kind) reads the guest configuration the archive holds, live from Proxmox. A cloud-init password reads as `**********`, and so does a container's environment without `manage:container`
- **File restore** is offered for an archive on a Proxmox Backup Server storage: see [File Restore](#file-restore)

**Prune** (`delete:backup`) removes a guest's older backups on one storage, by the storage's retention or by counts you give. Proxmox prunes every backup of its kind under the VMID, an earlier guest's too, never a protected one, and only backups with a vzdump name. **Preview** shows what each backup would get, and the prune runs only when a preview made just before it removes exactly the backups you saw; otherwise it asks you to preview again. A storage with no retention of its own needs counts.

**What the cluster's API token needs.** These are Proxmox's own checks. "As listed" is `Datastore.Allocate` on the archive's storage, or `Datastore.AllocateSpace` there and `VM.Backup` on the guest the archive belongs to:

| Action | Privileges |
|---|---|
| Listing | `Datastore.Audit` or `Datastore.AllocateSpace` on the storage to list it, and each backup as listed |
| Notes, protection, Show configuration | As listed |
| Delete | `Datastore.AllocateSpace` on the storage and `VM.Backup` on the guest; `Datastore.Allocate` alone is not enough (it is for a backup whose name carries no VMID) |
| Prune and Preview | As listed. Before libpve-storage-perl 9.1.16, Prune needs `Datastore.AllocateSpace` on the storage and `VM.Backup` on the guest even with `Datastore.Allocate`, and Preview only `Datastore.Audit` or `Datastore.AllocateSpace` |
| Restore | To read the archive, as listed. `VM.Allocate` on the guest (on an existing guest, `VM.Backup` there is enough to overwrite it), `Datastore.AllocateSpace` on each storage the disks go to, `SDN.Use` on each bridge or VLAN the backup's network devices use, `Mapping.Use` on each mapped USB or PCI device and VirtioFS directory, and on `/mapping/hwrng` for a hardware RNG (only `root@pam` restores a VM with an unmapped USB or PCI device, so no token can), `VM.PowerMgmt` to stop a running guest it overwrites or to start it after, `VM.Config.Options` (a VM's name), `VM.Config.Network` (a container's hostname), `VM.Config.CPU` and `VM.Config.Memory` to override them, and `Sys.Modify` on `/` to restore a privileged container, unless it replaces a privileged one |

### Backup Jobs

1. Open the cluster's **Backup** tab. The jobs are Proxmox's own vzdump jobs, per cluster, and write to any storage that holds backups, so no PBS server is needed. The same list is on the **Backup** page, under **Proxmox VE** → **Schedules** (pick the cluster if you have more than one)
2. Click **Add schedule** (`manage:backup`)
3. Configure the **General** tab:
   - **Schedule** — pick **Hourly**, **Daily**, **Weekly** or **Monthly** and the time; the builder writes the Proxmox calendar event for you and shows it in plain English. Switch to **Custom** to type a calendar event directly (e.g. `mon..fri 02:00`). Note that these are systemd calendar events, *not* cron — `0 2 * * *` is not valid here
   - **Storage** — the PVE storage ID the backup writes to (`local`, or a PBS-backed storage such as `datastore01`)
   - **Node** — restrict the job to one node, or leave it on all nodes
   - **Guests** — how the job picks what to back up:
     - **All guests** — everything on the cluster (or on the selected node)
     - **Selected guests** — only the guests you pick
     - **All except selected** — everything *except* the guests you pick
     - **Resource pool** — every guest in one PVE pool
   - **Mode** — snapshot, suspend, or stop
   - **Compression** — zstd (recommended), lzo, gzip, or none; on a PBS storage it is always zstd
   - **Comment** and **Enabled**

   The other tabs hold Proxmox's own job options. A field left empty uses the storage's retention, the node's `vzdump.conf` or Proxmox's default, and an option the cluster's Proxmox VE release lacks is not shown:
   - **Notifications** — Proxmox's notification system (its targets and matchers decide who hears), email through the node's sendmail (recipients, and always or on failure only), or none (pve-manager 9.2.27 and later)
   - **Retention** — keep all backups, or the last, hourly, daily, weekly, monthly and yearly ones; this replaces the storage's retention for the job. A job that prunes, which is any job unless it keeps every backup or sets **Remove** off, is created and changed only with `delete:backup` as well as `manage:backup`, and so is **Back up now** when it prunes
   - **Note Template** — notes added to each backup, with `{{cluster}}`, `{{guestname}}`, `{{node}}`, `{{uid}}` and `{{vmid}}` filled in; a new job starts with `{{guestname}}`, as in Proxmox. `{{uid}}` is offered when every node runs pve-manager 9.2.33 or later; notes using it on a cluster with an older node warn that its backups fail there
   - **Advanced** — the job's ID (new jobs only; left blank, Nexara makes one), a bandwidth limit, zstd threads, IO workers, fleecing to a fast storage, repeating a run missed while the node was off, and PBS change detection for containers

   Proxmox lets the cluster's API token create or change a job only with `Sys.Modify` on `/` and `Datastore.Allocate` on the job's storage, and a fleecing storage also needs `Datastore.AllocateSpace`; `PVEAdmin` has no `Sys.Modify`.
4. Save. Use the **Run now** (▶) button on the job's row to fire it outside its schedule; the **Next run** column shows when it would fire on its own. **Run now** asks first, as Proxmox's own **Run now** does, then starts the job with its own settings on the node it names — or, when it names none, on every online node — and each backup task it starts appears in the task list. A node that is offline or refuses is reported beside the tasks that did start, and a node whose answer does not confirm a start is reported separately: a backup may be running there, so check the task list before running the job again. A job pinned to a node that is offline is refused outright. Each run writes an audit row per backup task it starts and, whenever it asked Proxmox anything, one more recording each node's outcome.

> A job carries exactly **one** selection. Switching an existing job from, say, a VMID list to a pool clears the old selection rather than layering the two — that is deliberate, and it matches what vzdump accepts.

**Run now** uses the cluster's API token, so the token needs `Sys.Audit` on `/` to read the job, and then what Proxmox's backup call checks: `VM.Backup` on the guests and `Datastore.AllocateSpace` on the target storage. On an **All guests** or **All except selected** job, Proxmox silently leaves out any guest the token lacks `VM.Backup` on, so **Run now** can back up fewer guests than the job's own schedule, which runs as `root@pam`; on any other job, the backup task fails instead. A job's options can need more: fleecing needs `Datastore.AllocateSpace` on the fleecing storage; retention (`prune-backups`, or `maxfiles` on Proxmox VE 8) needs `Datastore.Allocate` on the target storage; a bandwidth limit (`bwlimit`), I/O priority (`ionice`) or `performance` settings need `Sys.Modify` on `/` (and the Nexara user `manage:cluster` on the job's cluster, to set, clear or run them, as Proxmox asks of its own users); and `stop` (end any backup already running on the node first) needs `Sys.Modify` on that node. `PVEAdmin` has no `Sys.Modify`. Proxmox reserves `tmpdir`, `dumpdir` and `script` for `root@pam` itself, and no API token counts as `root@pam`, not even one of its own, so Proxmox refuses **Run now** for a job that sets any of them; its schedule still runs it.

The jobs table shows the schedule in plain English with the raw calendar event underneath, and the expanded row spells out the guest selection. **Schedule simulator**, above the table and on each job's row (`view:cluster`), lists when a schedule runs next, as Proxmox's own simulator does: type a calendar event (a row's starts with the job's), choose how many runs to list (1 to 100, 10 by default) and **Simulate**. The times are in your browser's time zone. **Job detail** on a row (`view:backup`) lists the guests the job covers, each with its disks, whether the backup takes each and Proxmox's reason, as Proxmox's Job Detail does; a search narrows it, and Proxmox needs `Sys.Audit` on `/` for the read, and leaves out a guest Nexara's token lacks `VM.Audit` on. Options Proxmox's own job editor does not show either, set from the command line or the API (such as `exclude-path`, `ionice` or `remove 0`), are listed under **Other options** by their Proxmox names. **Run now** on a job with `remove 0` says that it does not prune older backups. Creating or editing a job writes an audit row naming the schedule, storage, node, selection and mode, and the names, never the values, of the other options it changed.

### Restoring from Backup

1. Find the snapshot on the **Backup** page, on its PBS server's **Snapshots** tab
2. Click **Restore**
3. Select the target cluster and node. From a guest's **Backups** tab the guest's own cluster and node are already chosen; with several clusters and no guest to go by, the dialog waits for a choice
4. Optionally change the VMID
5. Choose the target storage. A container restore needs one (the first suitable storage is preselected; without one Proxmox would put the disks on `local`); a VM restore may leave it on Default to keep the archive's own storages
6. Optionally set Proxmox's own restore options (below)
7. Click **Restore**

The restore reads the snapshot through the Proxmox storage on the target cluster that is set up for the snapshot's PBS server and datastore (the cluster's **Storage** tab, or Datacenter > Storage > Proxmox Backup Server in Proxmox). The storage must be enabled, available on the node the guest is restored onto, and name the snapshot's datastore and namespace: a PBS storage reads exactly its own **Namespace** (none for the root namespace), so a snapshot in a namespace restores only through a storage set to that namespace. Nexara ties it to the PBS server by the certificate fingerprint when the storage carries one: the server's pinned one, or for a server that is not pinned the one it last served (two different fingerprints rule a storage out, unless an unpinned server is named by the same address). Otherwise it goes by address and port, the storage's being 8007 where none is set. When the server's API URL names a port, the storage's must be that port; when it names none, a storage on 8007 (or with no port, as one made from that server is) or on 443, where Nexara reaches an `https` URL, is the same server. The same host on any other port is another server. A PBS that Nexara reaches by an IP address and Proxmox by a name, with no fingerprint to say so, is used when its storage is the only candidate left and no other PBS server Nexara knows is tied to it; the restore's audit entry then records `matched_by: only_candidate`. If two storages are tied to the server the restore is refused, and so is one for which no storage can be used; either way the answer names the PBS storages it found, rather than reading from a PBS nobody picked. **Overwrite existing VM** stops the guest first, once that storage is found, and the stop is a task of its own in the guest's History. A restore needs permission to manage backups on the target cluster and to view backups on the PBS server (on the cluster it is attached to, or instance-wide when it is standalone); a server you may not view is reported as not found. **Overwrite existing VM** also needs `delete:vm` (`delete:container` for a container backup) on the target cluster, because it replaces the guest as deleting it would; without it the tick is disabled and the dialog names the permission. **Start after restore** needs `execute:vm` (`execute:container`), and so does overwriting a guest that is running, since it is stopped first.

**A backup of another guest.** From Proxmox VE 9.2.33 every guest has a Unique ID, and Proxmox refuses to overwrite a guest with a backup whose Unique ID is another's, as when its VMID was reused. When you overwrite a guest on such a node, from a PBS snapshot or a Proxmox VE archive alike, the dialog reads both IDs. If they differ, or cannot be read, it offers **Allow restoring a backup of another guest**, unticked, and says when they differ; tick it to overwrite the guest anyway, which then keeps its own Unique ID. Nodes before 9.2.33 have no such check, and the dialog does not offer it there.

**Restore options.** The dialog has the options of Proxmox's own Restore window, for a PBS snapshot and a Proxmox VE archive alike:

- **Bandwidth limit** in KiB/s; 0 is no limit, and left blank the storage's restore limit applies. Proxmox does not rate-limit a restore from Proxmox Backup Server. From a backup on another storage, 0 or a value above the lowest restore limit the cluster configures (on the datacenter or a storage) needs `manage:storage`, since Proxmox lets only someone who may change those limits exceed them
- **Live restore**, for a VM backup on Proxmox Backup Server, starts the VM at once and restores its disks in the background, in place of **Start after restore**. If anything goes wrong during it, new data written by the VM may be lost. It needs `execute:vm`
- **Privilege level**, for a container: from the backup, unprivileged or privileged
- **Unique (new MAC addresses)** gives the restored guest new MAC addresses on its network devices and, for a VM, a new SMBIOS UUID. It is ticked when the VMID differs from the backup's (a copy that must not clash with the original) and unticked when it is the same (the original guest coming back, which keeps its identity). It follows the VMID until you tick or untick it yourself
- **Override settings** replace the backup's name (a container's hostname), cores, memory and, for a VM, sockets. A field left blank keeps the backup's, which an archive's dialog shows as the field's placeholder

The privilege level and the overrides need `manage:vm` (`manage:container` for a container), and the fields are disabled without it. An option Proxmox cannot take for the backup is refused before any guest is stopped.

### File Restore

**File restore** browses the files inside a backup and downloads one of them, through Proxmox's own file restore. It is on the **⋯** menu of a Proxmox VE archive made on a Proxmox Backup Server storage (the Backup page and a guest's archives), and on a PBS snapshot in a guest's **Backups** tab. It needs `manage:backup` on the cluster and view on the backup's guest kind (`view:vm` or `view:container`); a snapshot also needs view of its PBS server. Only PBS storages are supported, as in Proxmox.

Directories open one at a time. A VM backup first makes Proxmox start a restore VM, which takes about a minute, and the window asks again meanwhile; each drive's partitions open at once, and a container's one archive does too. **Download** saves a file or a hardlink; a directory is **Download as** a `.zip` or a `.tar.zst`. Other entry types cannot be downloaded directly: download their parent directory.

A download is streamed: Nexara never holds the file, and neither does the page. Starting it makes a one-use ticket, good for 60 seconds, that works only in the browser that asked, only while your session is live, and only while you still hold the permissions above. Streamed downloads need Redis. A user may have four downloads running at once; a fifth is refused until one of them finishes. Each one is audited as `file_restore_download` under the backup, with the path in its details, which only a reader holding `manage:backup` on the cluster sees; a backup can hold anything the guest held.

### Backing Up a Guest Now

**Back up now** on a guest's **Backups** tab starts a vzdump backup of that guest at once, with the options of Proxmox's own window. The storages are those of the guest's node that hold backups. **Mode**, **Notification** and **Notes** start from the node's `vzdump.conf`, read for the chosen storage; the notes are otherwise `{{guestname}}`.

- **Compression** is fixed for a Proxmox Backup Server storage, which compresses with zstd itself
- **Protected** keeps the backup from pruning and deletion until it is released. A storage limits how many of a guest's backups are protected (5 for a token without `Datastore.Allocate` there, unless the storage sets its own)
- **Notification** is Proxmox's notification system, email through the node's sendmail to **Recipients**, or none (pve-manager 9.2.27 and later)
- **PBS change detection** is offered for a container going to Proxmox Backup Server
- **Notes** fill in `{{cluster}}`, `{{guestname}}`, `{{node}}`, `{{uid}}` (offered on a node running pve-manager 9.2.33 or later) and `{{vmid}}`, up to 1024 characters with a line break or backslash counting as two
- **Prune older backups** is offered when the storage's retention keeps some backups and not all, and says what it keeps. Left off, Proxmox keeps the older backups and refuses the backup once the keep limit is reached

An option the guest's node is too old for is refused before the backup starts. Reading the node's settings needs `view:backup`, and the cluster's API token needs `Datastore.Audit` or `Datastore.AllocateSpace` on the storage; recipients set in `vzdump.conf` are read only with `Sys.Audit` on the node.

---

## Proxmox Backup Server administration

Each registered Proxmox Backup Server has a page of its own, laid out as PBS's own interface is: its **Dashboard**, its configuration, its access control, its administration and its **History**. It is for the server itself; **Backup** keeps its datastores, snapshots and jobs. Every screen reads the server live through Nexara's API token for it, so what a screen shows depends on what that token may do (see [What Nexara's Token Needs](#what-nexaras-token-needs)).

### Opening the Server Page

Click a server's name on **Backup** › **Proxmox Backup Server**, or **Open server page**; the page is at `/backup/pbs/<server id>`, and its crumb returns to the same server on **Backup**. The header names the server and shows its state (**Connected**, **Unreachable** or **Status unavailable**), its address, its PBS version and its uptime, with **Edit** (or **Configuration**, read-only, without `manage:pbs` on the server) and **Delete** (`delete:pbs`). The list of tabs is grouped: on a narrow screen it becomes a select. A tab is shown only to a role that may use it, and, where a feature needs a newer PBS, only on a server that has it. The **Tasks** tab is the server's task log, as on **Backup**, and **History** is what was done to the server in Nexara, with the runs of the server's own scheduled jobs.

Adding a server, and editing one whose address or credentials changed, runs a check first: whether the address answers, whether PBS accepts the token and whether the token holds the privileges the page needs. A problem is shown with **Save anyway**; the check never blocks saving, so a PBS that is down for maintenance can still be registered. Editing without retyping the secret checks with the stored one only while the address and the certificate fingerprint are unchanged. The check stores nothing and needs `manage:pbs`.

Two registrations of one PBS (say, under two addresses) show every datastore, job and task twice. From PBS 4.1.10 the collector reads the server's instance id, which PBS derives from its machine id; two servers that report the same id each carry a **Same PBS as** badge, on the server page and on **Backup**, and the registration check names the server a new address duplicates. It only warns: remove one registration.

### What Nexara's Token Needs

PBS answers a token only what its privileges allow. The server page's header asks PBS what Nexara's token holds (every minute, and when the window gets focus again) and says so: **Connected**, **Not authenticated** (PBS refused the token, so check its secret) or **Unreachable**, and, beside it, **N privileges missing** with the list a click opens. A tab whose read PBS refuses shows PBS's own sentence and the privilege and path it needs, never an empty screen. A button whose privilege is missing stays enabled: PBS's own refusal is the answer. Reading what the token holds needs `view:pbs` on the server.

The token needs, on top of the `Datastore.*` privileges the Backup page lists:

| Privilege | On | For |
|---|---|---|
| `Sys.Audit` | `/system/status` | Server status, the server card's figures, the system report |
| `Sys.PowerManagement` | `/system/status` | Reboot and Shutdown |
| `Sys.Audit` | `/system/tasks` | every task, not only Nexara's own (the Tasks tab, the Dashboard's task cards) |
| `Sys.Audit` | `/system/services` | the Services list |
| `Sys.Modify` | `/system/services` | Start, Stop and Restart of a service |
| `Sys.Audit` | `/system/log` | Syslog and service logs |
| `Sys.Audit` | `/` | Updates, package versions and Repositories |
| `Sys.Modify` | `/` | Refresh, changelogs and repository changes |
| `Sys.Modify` | `/system` | uploading, checking and removing the subscription key |
| `Sys.Audit` | `/system/log` | Access Log, and the terminal log of an Update History transaction |
| `Sys.Audit` | `/` | Update History and its changelogs |
| `Sys.Audit` | `/system/notifications` | the Notifications targets and matchers |
| `Sys.Modify` | `/system/notifications` | adding, changing, removing and testing notification targets and matchers |
| `Sys.Modify` | `/system/certificates` | the Certificates tab, ACME accounts and plugins, even to read them |
| `Sys.Audit` | `/system` | the ACME account and domains of the node settings |
| `Sys.Modify` | `/system` | changing the ACME account and domains |
| `Sys.Audit` | `/access/users` | the Users and API Token lists (without it PBS lists only the token's own user) |
| `Permissions.Modify` | `/access/users` | adding, changing and removing users and API tokens, and unlocking Two Factor Authentication |
| `Sys.Audit` | `/access/acl` | the Permissions list (without it PBS answers an empty list) |
| `Permissions.Modify` | `/access/acl` | granting and removing permissions, and regenerating another token's secret |
| `Sys.Audit` | `/access` | Show Permissions of another user or token |
| `Sys.Audit` | `/system/disks` | the Storage / Disks tab: disks, S.M.A.R.T., directories and ZFS pools |
| `Sys.Modify` | `/system/disks` | Initialize, Wipe, and creating or removing directory storage and ZFS pools |
| `Sys.Audit` | `/system` | node options and Notes |
| `Sys.Modify` | `/system` | changing node options and Notes |
| `Sys.Audit` | `/system/network/dns` | the DNS settings |
| `Sys.Modify` | `/system/network/dns` | changing the DNS settings |
| `Sys.Modify` | `/system/time` | setting the time zone |
| `Sys.Audit` | `/system/network/interfaces` | the network interfaces |
| `Sys.Modify` | `/system/network/interfaces` | changing, applying and reverting the network interfaces |
| `Sys.Console` | `/system` | the Shell |
| `Sys.Audit` | `/` | the Metric Server list |
| `Sys.Modify` | `/` | adding, changing and removing metric servers |
| `Sys.Audit` | `/` | the Traffic Control list and its current rates |
| `Sys.Modify` | `/` | adding, changing and removing traffic control rules |
| `Sys.Audit` | `/access/domains` | a realm's settings in Realms |
| `Realm.Allocate` | `/access/domains` | the Realms lists of OpenID, LDAP and Active Directory, and adding, changing and removing realms |
| `Sys.Audit` | `/system/s3-endpoint` and below | the S3 Endpoints list (per endpoint from PBS 4.0.9) |
| `Sys.Modify` | `/system/s3-endpoint` and below | adding, changing and removing S3 endpoints (per endpoint from PBS 4.0.9) |
| `Sys.Audit` | `/` | listing an S3 endpoint's buckets |
| `Sys.Modify` | `/` | checking an S3 endpoint and resetting its counters |
| `Remote.Audit` | `/remote` and below | the Remotes list and a remote's settings |
| `Remote.Modify` | `/remote` and below | adding, changing and removing remotes |
| `Sys.Audit` | `/system/encryption-keys` and below | the Encryption Keys list |
| `Sys.Modify` | `/system/encryption-keys` and below | adding, archiving and removing sync encryption keys |
| `Datastore.Allocate` | `/datastore` | Add Datastore and Remove Datastore (a removable one also needs `Sys.Modify` on `/system/disks`) |
| `Sys.Modify` | `/system/disks` | Mount and Unmount of a removable datastore, together with `Datastore.Modify` on the datastore |

PBS's `Audit` role on `/` covers every read here, and `Admin` the writes. The version, the time and the token's own permissions need no privilege.

### Dashboard, Server Status and Subscription

The **Dashboard** opens with the **Server** card, as PBS's own Dashboard does: uptime, CPU usage, IO delay, RAM, load, root disk, swap, CPU model, kernel, boot mode and the certificate fingerprint, refreshed every 30 seconds. PBS shows the card only to a token with `Sys.Audit` on `/system/status`; without it the card says so.

**Server Status** (Administration) draws PBS's nine charts of the server itself: CPU, load, memory, swap, network and the root disk's usage, transfer rate, IOPS and IO delay. Pick Hour to Year and Average or Maximum; the choice is kept in this browser, and the charts read again every 30 seconds. It needs `Sys.Audit` on `/system/status`; without it the tab says so.

The Dashboard's **Task Summary** counts the last N days' tasks by type (backup, prune, garbage collection, sync, verify, tape backup and restore) and result, **Longest Tasks** lists the ten longest, and **Running Tasks** what is running now (read every ten seconds); **Days to show** (1 to 60, kept in this browser) sets N. A count opens the Tasks tab on that type and result, and a row opens the task. The summary reads at most 100,000 tasks and says so when the window holds more. A token without `Sys.Audit` on `/system/tasks` sees only its own tasks, as in PBS.

**Power** (the header, with `manage:pbs`) reboots or shuts the server down, after a confirm that says what follows (tasks running on it are aborted, and backups and restores through it fail until it is back), how many tasks are running now, and the Proxmox VE storages that read the server (as the last archive pass found them, on the clusters whose storage you may view). A shutdown adds that Nexara cannot start the server again. PBS needs `Sys.PowerManagement` on `/system/status`; when the token lacks it the confirm says so and PBS decides.

**Subscription** (Configuration) shows the server's status, type, last check, next due date and whether the key is an offline-signed one, with **Upload key**, **Check** and **Remove** (`manage:pbs`; PBS needs `Sys.Modify` on `/system`). The key is write-only: Nexara never shows, returns, logs or audits it, nor the server ID or the signature, and the field is emptied when the dialog closes. The Dashboard's **Subscription** card says whether the subscription is valid. **Check** forces a new check, as PBS's does.

**System report** (the header and the Subscription tab, `manage:pbs`) downloads PBS's own system report as a text file named `nexara-pbs-report-<server>-<time>.txt`. PBS builds it on the spot, which can take a minute. It holds the server's configuration, so it needs `manage:pbs`, and the audit log records that it was downloaded, never its text. PBS prints each remote's password and the subscription key, server ID and signature in clear; Nexara replaces those with `<redacted>` before sending the file, but the rest of the configuration is still in it, so share it with care. PBS needs `Sys.Audit` on `/system/status` for it.

### Services, Logs and Updates

The server page's **Administration** group holds the tabs for the server's own administration, laid out as PBS's own are.

**Services** lists PBS's services with their state, and **Start**, **Restart** and **Stop** each of them, as PBS's page does; they need `manage:pbs` on the server, and a confirmation for Restart and Stop. **Restart** sends a reload, "to avoid disruptions", which PBS falls back to a restart for a service that cannot reload. `syslog`, `proxmox-backup` and `proxmox-backup-proxy` can be restarted but never stopped. Each action is a PBS task, shown under the table while it runs and filed in the server's task log. A service's **System log** needs `manage:pbs`, as **Syslog** does.

**Syslog** is PBS's journal view: live, following the newest lines and paging back, or a span of days, filtered by minimum priority, unit, identifier or kernel messages only, each line coloured by priority. It needs `manage:pbs` on the server, not just `view:pbs`: PBS writes the error text of a failed notification test to its journal, and a webhook template can put a secret in it. PBS needs `Sys.Audit` on `/system/log`. The filters and the structured view are PBS 4.2.3's; on an older server the tab is the plain syslog reader, and a service's **System log** reads the syslog by service. A relative time (the reader's "last hour") is turned into PBS's own wall clock, which Nexara reads from the server, so a server in another time zone shows the window you asked for.

**Updates** lists the packages waiting on the server, grouped by origin, with **Package versions** (what PBS's own window prints: each important package's installed version, and the running kernel and server version beside the first two) and **Refresh** (`manage:pbs`; it runs `apt-get update` as a PBS task, followed under the table). PBS needs `Sys.Audit` on `/` for the list and `Sys.Modify` on `/` for Refresh. Upgrading is not offered: PBS's own Upgrade opens a root shell, which Nexara's token cannot.

Each package has a **Changelog**, and **All changelogs** shows the changelog entries of every pending update at once, from the release that has the call (4.2.15, provisional); a server without it says so in the window. Both need `manage:pbs` and `Sys.Modify` on `/`, because PBS downloads them from the repositories.

**Repositories** lists the server's APT repository files with each repository, the standard repositories PBS offers it (**Add** for one that is not configured) and any warnings, as PBS's panel does. A switch enables or disables an entry, and Add needs `manage:pbs` and `Sys.Modify` on `/`; the list needs `Sys.Audit` on `/`. Each change carries the digest of the list it was made from, so a change made from a stale list is refused with a conflict, never overwritten. The **Dashboard** has the **Repository Status** line beside it, in PBS's words: updates and a production-ready Enterprise repository, an Enterprise repository that needs a valid subscription, a non-production repository, or none enabled.

### PBS Access Log and Update History

Two **Administration** tabs read PBS's own logs, from PBS 4.2.15 (provisional: the release that carries them is not final); on an older server the tabs are not offered, and the routes answer 501. Both need `view:pbs`.

**Access Log** is the server's API access log, as the node's [Access log](#node-management) is: newest requests first, **Live mode**, **Filters**, **Details** and **Statistics**. PBS adds a **User agent** column and a table of user agents in the statistics; the route also takes it as a filter. It needs `Sys.Audit` on `/system/log`, and PBS redacts a request's query values for everyone but `root@pam`.

**Update History** lists the server's apt transactions with their packages, changelogs and terminal log, as the node's **Update history** does. It needs `Sys.Audit` on `/`; the **Terminal log** needs `Sys.Audit` on `/system/log` instead.

### PBS Notifications

The server page's **Configuration** group has **Notifications** (PBS 3.2 and later): the server's own targets, where it sends its datastore, sync, verify and system messages, and the matchers that route them, edited as in [a cluster's notifications](#pools-replication-and-cluster-options). This is PBS's own system, not Nexara's alerts. **Add** offers SMTP, Sendmail and Gotify, and Webhook from PBS 3.2.13; the matcher editor builds match rules as expressions from PBS 4.2.10 and edits flat rules before. **Test** sends a message through a target. Reading needs `view:pbs`; opening a target's detail, and every change and **Test**, need `manage:pbs`, and PBS needs `Sys.Audit` or `Sys.Modify` on `/system/notifications`. An SMTP password, a Gotify token and a webhook's secret values are write-only: PBS never returns them, and changing a target's address without entering them again is refused. PBS sends Gotify and webhook messages through its **HTTP proxy** (**Other**) when one is set, so the proxy sees what a plain-HTTP target is sent: use HTTPS targets. Each change is on the server's **History**, by name and the fields changed.

### PBS Certificates and ACME

The **Certificates** tab (under **Configuration**) shows the certificate PBS serves, as PBS's own panel does: subject, issuer, names, key, validity and fingerprint, with **View certificate** for the PEM. **Upload custom certificate** takes a certificate chain and, optionally, its private key (PBS keeps the one it has when none is given) and **Delete custom certificate** goes back to PBS's self-signed one. The tab, like the rest of Nexara's reads of it, needs `Sys.Modify` on `/system/certificates` for the token: PBS asks it even to read. Changing the certificate needs `manage:pbs` and `manage:certificate` on the server. Revoking an ACME certificate is not offered: it can be done only with PBS's own command line.

A server with a certificate fingerprint is **pinned**: Nexara refuses a certificate other than the one it was given, so a changed certificate stops every call to the server until it is trusted. Nexara never moves the pin by itself. When a certificate is uploaded in Nexara, the **Trust** window follows, with the fingerprint PBS reported for the certificate it now serves; after a delete or an ACME order PBS reports none, so compare the fingerprint with PBS's own **Certificates** panel. **Trust** pins the certificate the server serves at that moment. It asks for the server's **API token secret** too, since Nexara sends the stored secret only to the certificate it was saved for, unless the certificate is the one PBS reported for an upload in Nexara within the last hour. When the certificate changed some other way (PBS's own interface, an ACME renewal, a reinstall), a banner under the server's title says that the certificate changed and Nexara still pins the old one, and **Compare and trust** opens the same window: compare the fingerprint with the one in PBS's own **Certificates** panel before trusting it. The banner also warns for 30 days before the certificate expires, and after it has. A server without a fingerprint is verified through the public certificate authorities and the [ones you imported](#trusted-ca-certificates), and has nothing to trust while they vouch for its certificate. Once they no longer do (its custom certificate deleted, or one no authority signed uploaded), Nexara's calls are refused: the banner says so, and **Trust** pins the certificate it serves, as for a server added with a fingerprint. An expired certificate is not offered: renew it.

Proxmox VE storages that use this PBS server's fingerprint keep the old one after a change and stop working until you update them in Proxmox VE. That includes a storage Nexara added for a server which only a [CA you imported](#trusted-ca-certificates) vouches for: Proxmox does not know that CA, so the storage gets the certificate's fingerprint. Install the CA on the Proxmox nodes and leave the storage's fingerprint empty to be done with it.

Under the certificate, **ACME domains** lists the domains the server orders a certificate for (PBS has five slots), the account it orders with, and **Order certificate now**: **Add domain** and **Edit** pick standalone HTTP validation or a DNS plugin, and a change is refused when the server's node settings changed since they were read. An order is a task that replaces the certificate, so it asks first, shows the task, and then offers the Trust step. The **ACME accounts** view holds the accounts (**Register account** with an ACME directory and its terms of service, **View**, **Remove**, each a task PBS runs against the directory) and the **ACME plugins**. A plugin's credentials are written to PBS and never read back: an edit shows only the names of the keys it holds, and entering new data replaces all of it. ACME changes need `manage:pbs` and `manage:certificate`; the domains also need `Sys.Audit` and `Sys.Modify` on `/system` for the token.

### PBS Server Configuration

The **Notes** tab and the **Other** tab are the server's own node options (`node.cfg`), as PBS's Notes and Other tabs have them. **Notes** shows the server's notes as Markdown and **Edit notes** changes them; reading them needs `manage:pbs` on the server, because notes may hold credentials. **Other** holds the **HTTP proxy**, the **Email from address**, the **Default language**, the **Consent text** (kept base64-encoded by PBS, as PBS's own page does) and, on PBS 4.2.1 and later, the **Location**. The **Other** tab also shows PBS's **WebAuthn TFA** settings (Relying Party, Origin, ID), read-only: only `root@pam` can change them, in PBS. A user without `manage:pbs` sees the options read-only, with the proxy's credentials masked. Only what changed is sent, an emptied option clears it, and a save is refused (409) when the options changed in PBS since the page was read. The audit row names the options a change touched, never their values.

The **Network/Time** tab shows the server's **Time zone** and clock and its **DNS** settings, each with an edit button for `manage:pbs`. A DNS change sends only the settings that changed, clears an emptied resolver, and is refused (409) when `/etc/resolv.conf` changed since the page was read. Reading the time zone needs no privilege in PBS; setting it needs `Sys.Modify` on `/system/time`.

Below them, **Network interfaces** lists the server's interfaces as staged. A change to an interface is only staged on the server: **Pending changes** shows the diff, **Apply configuration** (after a confirmation) reloads the network as a task, and **Revert** drops what is staged, including changes made outside Nexara. Applying can change or cut the address Nexara reaches the server on; the task is then left running until the server answers again, and the confirmation says so. **Create** offers a Linux bridge, bond and (PBS 3.2.1 and later) VLAN; each interface's pencil edits it. The form follows PBS's own: only a changed option is sent, an emptied one is cleared, and a bond's mode is always sent with its other options. A CIDR typed beside DHCP or auto is warned about, not blocked; `auto` is offered from PBS 4.2.7. Removing an interface needs `delete:pbs`. None of these writes run until you confirm them.

### PBS Metric Servers and Traffic Control

The **Metric Server** tab (Configuration) lists the InfluxDB servers the PBS server pushes its metrics to, and **Add InfluxDB (HTTP)**, **Add InfluxDB (UDP)**, **Edit** and **Remove** change them, each needing `manage:pbs` on the server. An HTTP server takes a URL, an organization and bucket (PBS's default is `proxmox` for both), a token and a batch size; a UDP server takes a host and port and an MTU. PBS tests the connection to an **enabled** server before it saves it and refuses the change when it cannot connect, so add a server disabled to prepare it, and a write PBS does not answer in time is reported as such, because it may still have been saved: reload. The token is write-only: PBS never shows it and neither does Nexara, an edit leaves it alone unless a new one is typed or **Remove the stored token** is ticked, and no History row records it. Changing the URL or turning off certificate verification asks for the token again, so a token someone else entered is never sent to a new address. A change is refused (409) when PBS's metric server file changed since the form was opened. The tab needs `Sys.Audit` on `/` to list and `Sys.Modify` on `/` to change (see [What Nexara's Token Needs](#what-nexaras-token-needs)).

API only: `GET /pbs-servers/:pbs_id/pull-metrics` (PBS 3.2.8) reads the metrics PBS itself sends its metric servers, live (`view:pbs` and `view:backup`; Nexara's token needs `Sys.Audit` on `/system/status` for the host's and `Datastore.Audit` for a datastore's).

The **Traffic Control** tab lists the rules that limit the traffic PBS accepts: **Rate In** and **Rate Out** (with the rates in use now, refreshed while the tab is open), **Burst In** and **Out**, the **Users**, **Networks** and **Timeframes** a rule applies to, and a comment. **Add**, **Edit** and **Remove** need `manage:pbs`. An empty rate is unlimited, an empty burst is the rate, and a rule without a network applies to all of them (`0.0.0.0/0` and `::/0`). A rule's **Users** (PBS 4.0.21 and later) limit authenticated requests of those users, and override the rules that name only networks. A change is refused (409) when the rules changed since the page was read. Listing needs `Sys.Audit` on `/` and changing needs `Sys.Modify` on `/`.

### PBS Shell

**Shell**, in the server page's header, opens PBS's own shell in the floating console, and needs `console:pbs` (on the server's cluster, or instance-wide for a standalone server). `view:pbs` and `manage:pbs` do not give it: a terminal on the host is a different power from editing PBS's configuration, as `console:node` is from `manage:node`. The upgrade grants `console:pbs` to every role that held `console:node`; a new permission reaches a signed-in user within about 5 minutes.

The shell opens at PBS's **login prompt**, not a root shell, as a node shell does: PBS logs a shell straight in only for `root@pam`, and Nexara connects with an API token. **What is typed there goes to the PBS host.** The token needs `Sys.Console` on `/system` (see [What Nexara's Token Needs](#what-nexaras-token-needs)), and PBS gives a token a shell from 4.0.20, so the button is off before it. It always opens in the floating window, whatever **Open consoles in** says, and ends with the session that opened it, or when `console:pbs` is removed. Each open is audited on the server's History.

### PBS Tasks in Activity and Tasks

A PBS task that Nexara starts (a garbage collection, a verify, a prune, a sync or verify job run from Nexara, a namespace or group move) is recorded as a task, running, and followed until PBS says how it ended. The collector reads the outcome on its next pass over the server, so a short task shows its result within one sync interval. The runs of the jobs PBS starts by its own schedule (garbage collection, sync, verification and prune jobs) are recorded too, once Nexara's token may see them: with `Sys.Audit` on `/system/tasks`, or the privilege on the job itself. A run that fails reaches Activity once, as the first of a streak of failures of that job, and later failed runs stay out of Activity until it succeeds; runs that succeed are not in Activity. The server page's **Tasks** tab lists all of the server's tasks, as PBS does.

- **Activity.** The task has a row with its status and, when expanded, PBS's own log, read again every two seconds while it runs. **Stop** is offered while it runs to a user who may manage the server's backups.
- **Tasks page.** The **Tasks** tab of the **Events** page lists it with **PBS · server name** in the Cluster column, a link to the server's own **Tasks** tab, and opens its status and log in a dialog.
- **Who sees it.** A user with `view:task` on the cluster the server is attached to. A standalone server's tasks need install-wide `view:task`. Its entries in Activity follow the audit rule instead: `view:audit` on the cluster the entry was written under (install-wide for a standalone server).
- **Unknown, not Failed.** When PBS could not read how a task ended (`unknown`), or the server's certificate stopped matching Nexara's pin while the task ran (`outcome unknown, check the server`), the task reads **Unknown**: it is not an error in Activity and is not counted by the alert. Check the task on the server. A task Nexara could not read for a day, or one whose server has not answered for a day, shows **Failed** with `vanished` and is not counted by the alert either. The server's **History** reads each task's outcome the same way. The **Failed** filter leaves Unknown tasks out; the **Unknown** filter shows them.
- **Alert.** The `pbs_task_failed` metric counts failed tasks; see [Proxmox Task Alerts](#proxmox-task-alerts).

### PBS Access Control

The server page's **Access control** group holds PBS's own access screens, read and changed on the server through Nexara's token for it. Each screen needs the privileges in [What Nexara's Token Needs](#what-nexaras-token-needs); without one the screen shows PBS's sentence and the privilege it asks. Changes need `manage:pbs` (`delete:pbs` to remove something) and `manage:access` on the server's cluster, or instance-wide for a standalone server.

**User Management** lists the users PBS keeps, with their realm, expiry, name, TFA lock and comment. **Add** and **Edit** take PBS's own fields; a new user's password goes to PBS and nowhere else, and PBS saves the user before it sets the password, so a refused password leaves the user created without one. There is no Change Password: PBS refuses it for an API token. **Unlock TFA** clears a second-factor lock-out. **Show permissions** lists what PBS says the user may do. Without `Sys.Audit` on `/access/users` PBS lists only the token's own user, and the screen says so. Removing, disabling or setting an expiry on the user Nexara's token belongs to asks you to type its name first, since the server would become unreachable until the token is replaced in Nexara.

**API Token** lists every user's tokens, never a secret. **Add** shows the new token's secret once, in a dialog, and Nexara keeps it nowhere: not in the page's data, a log or the History. **Regenerate secret** (PBS 3.3.7 and later) does the same for another token and cuts off whoever used the old secret. On the token Nexara uses for this server the row offers **Rotate** instead: PBS regenerates it and Nexara stores the new secret in the same step, so nothing can edit the server between the two; the answer carries no secret. If the new secret could not be stored, the answer says the token was regenerated and a new one must be entered with **Edit server**. A PVE storage added from this server keeps the old secret and fails until it is edited. From PBS 4.2.12 regenerating needs `Permissions.Modify` on `/access/acl` as well. Regenerating, removing, disabling or setting an expiry on Nexara's own token asks you to type its id.

**Permissions** lists PBS's ACL entries (path, user or token, role, propagate), with **Add** for a user or an API token and **Remove**. Adding or removing any entry for Nexara's own token or its user asks you to type the id first, as even a grant may narrow what Nexara can do. A datastore's **Permissions** button, on Backup, shows the entries that can affect that datastore.

**Two Factor Authentication** lists each user's second factors (never their secrets). PBS asks the password of the caller's user to change one unless the caller is root@pam, and Nexara holds no password: **Edit** and **Remove** are therefore available only with a root@pam token. There is no Add, since a second factor's secret would pass through Nexara. **Unlock TFA** is in User Management. In **Change owner** on a backup group, the new owner is offered from PBS's users and their tokens.

### PBS Realms

**Realms** (under **Access control**, `view:pbs`) lists the server's authentication realms: **Realm**, **Type**, **Default** and **Comment**. **Add**, **Edit** and **Remove** need `manage:pbs` (`delete:pbs` to remove) and `manage:access`, and Nexara's token needs `Realm.Allocate` on `/access/domains`. The `pam` and `pbs` realms are edited, never removed; their settings need PBS 3.3.7.

- **OpenID Connect Server** takes PBS's own fields: **Issuer URL**, **Realm**, **Client ID**, **Client Key**, **Autocreate Users**, **Username Claim** (chosen when the realm is added), **Scopes**, **Prompt** (one of the four offered, or any value PBS takes), **ACR Values** and, from PBS 4.2.1, **Audiences**. The client key is write-only: PBS keeps it, no screen, log or History row shows it, and an edit that leaves it empty keeps the stored one; **Remove the stored client key** removes it, which also lets a moved issuer be saved without a new one.
- **Default realm** makes the login offer that realm. PBS clears the flag of a realm whose change does not send it, so every save of the default realm sends it again.
- **LDAP Server** and **Active Directory Server** (PBS 3.2.1) take PBS's own fields: **Server**, **Fallback Server**, **Port**, **Mode** (LDAP, STARTTLS, LDAPS), **Verify Certificate** (not for plain LDAP), **Bind Domain Name**, **Bind Password** and, for LDAP, **Base Domain Name** and **User Attribute Name**; **Anonymous Search** binds with neither. **Sync options** hold the attributes that fill a user's name and e-mail, the user classes, a user filter and the sync's defaults. PBS binds to the directory before it saves, so a directory that does not answer is refused after some seconds, in PBS's own words. PBS binds with the stored bind password and never says whether one is stored, so a change of the server, port, mode, certificate check or bind account asks for the password again, or removes it when no bind account is left; an OpenID realm's new issuer likewise asks for the client key again. Moving to plain LDAP, or turning certificate verification off, asks for an acknowledgement first. The bind password is write-only like the client key: an edit leaves it as it is unless one is typed, and Anonymous Search removes it.
- **Sync** (on an LDAP or Active Directory row, `manage:pbs` and `manage:access`) starts PBS's realm sync as a task: **Preview** only reports what would change, **Sync** does it. Its log lists the directory's users, so reading it needs `manage:access` too (PBS names a preview's task as a sync's). **Enable new** and **Remove vanished options** start from the realm's own defaults. With no box ticked, PBS applies the realm's own sync defaults, which can remove too. A sync that removes anything (**ACL**, **Entry** or **Properties**), by its boxes or by those defaults, asks first and also needs `delete:pbs`, as saving defaults that remove does; PBS asks `Permissions.Modify` on `/access/users` for any sync.
- An edit sends only what changed; an emptied field or an unticked box is cleared. A save after the server's realms changed meanwhile is refused with a note to reload.

### PBS Storage and Disks

The server page's **Storage / Disks** tab (under Administration, `view:pbs`) is PBS's own, with **Disks**, **Directory** and **ZFS** as sub-tabs. Nexara's token needs `Sys.Audit` on `/system/disks` to read them and `Sys.Modify` to change anything; without it the tab shows PBS's refusal and the privilege.

**Disks** lists the server's physical disks with their partitions: device, type, usage, size, GPT, model, serial, the S.M.A.R.T. verdict and the wearout used. Click a device for its S.M.A.R.T. attributes. Each row's menu offers:

- **Initialize Disk with GPT** (`manage:pbs`), for a whole disk PBS finds unused; it asks first and shows the task it starts.
- **Wipe Disk** (`delete:pbs`, PBS 3.1.0), for a disk or a partition: everything on it is lost. A disk or partition in use, and any whose use Nexara could not read, also needs `delete:backup`, since it may hold a datastore, and is confirmed by typing its device path; a free one asks once. The wipe is a task, and is recorded in the server's History.

**Directory** lists the datastore mount units under `/mnt/datastore` and the devices of removable datastores. **Create: Directory** (`manage:pbs`) formats an unused disk (ext4 or xfs), mounts it under the name you give and, ticked as in PBS, adds it as a datastore; **Removable datastore** (PBS 3.2.12) makes that datastore removable. **Remove** (`delete:pbs`, PBS 3.0.5) asks you to type the name, removes the mount unit and unmounts it; the data on the disk stays, and PBS refuses while a datastore uses the path. A create is a task, shown when it starts.

**ZFS** lists the pools with their size, free and allocated space, fragmentation, health and deduplication; **Detail** shows a pool's scan, status, errors and device tree. **Create: ZFS** (`manage:pbs`) builds a pool from unused disks with a RAID level, compression, ashift and, from PBS 4.2.11, a record size, and adds it as a datastore unless unticked. Only what differs from PBS's defaults is sent, and PBS checks the number of disks against the RAID level. ZFS does not work on disks behind a hardware RAID controller.


### PBS Remotes

The server page's **Remotes** tab (Configuration, `view:backup`) lists the remotes in PBS's `remote.cfg`, the servers its sync jobs pull from and push to: ID, host (with `:port` unless 8007), auth ID, fingerprint and comment. PBS lists only the remotes Nexara's token holds `Remote.Audit` on. **Add** and **Edit** (`manage:pbs`) take PBS's own fields: the id (fixed once made), host, auth ID, password, the certificate's SHA-256 fingerprint for a self-signed one, a comment and, from PBS 4.1.6, **Use node proxy**. **Remove** (`delete:pbs`) is refused by PBS while a sync job uses the remote.

The **password is write-only**: PBS never answers it and Nexara neither keeps, logs nor writes it to History. An edit shows "Unchanged" and sends it only when one is typed. Changing the host, the port, the fingerprint or Use node proxy asks for the password again, since the stored one would otherwise go to the new address. A change is checked against the `remote.cfg` it was read from, so one made meanwhile on PBS is refused. Changing a remote's host, port or auth ID moves its sync jobs to a new source, so it also needs `delete:backup` when one of them removes vanished groups. Nexara's token needs `Remote.Audit` or `Remote.Modify` on `/remote` and below.

### PBS Encryption Keys

The server page's **Encryption Keys** tab (Configuration, `view:pbs`, PBS 4.1.9) lists the keys PBS's sync jobs encrypt with: ID, hint, fingerprint, created and archived. Tape keys are not covered. **Add** (`manage:pbs`) has PBS make a key or take a key file you upload; PBS refuses one with a password.

**The key is shown once**, in the window that follows the Add, with **Copy key** and **Download** (`<id>.enc`). Escape and a click outside do not close it, only **Close** does. Nexara does not keep it, log it or write it to History, and PBS does not show it again: **losing it makes any backup created with it unusable**. **Toggle archived** (`manage:pbs`) stops a key encrypting new content, or restores it; PBS refuses to archive a sync job's active key. **Remove** is offered for an archived key, asks you to type its ID, and needs `delete:pbs` and `delete:backup`, since what was encrypted with it can no longer be read. PBS refuses a key a sync job uses. Nexara's token needs `Sys.Audit` or `Sys.Modify` on `/system/encryption-keys` and below.

### PBS S3 endpoints and S3 datastores

The server page's **S3 Endpoints** tab (Configuration, `view:pbs`, PBS 4.0.4) lists the endpoints in PBS's `s3.cfg`: id, endpoint, port, region and fingerprint. **Add** and **Edit** (`manage:pbs`) take PBS's own fields: the endpoint (an address or a name that may hold `{{bucket}}` and `{{region}}`, without a scheme), port, path style, region, access and secret key, the server certificate's SHA-256 fingerprint for a self-signed one, and under **Advanced** the rate and burst limits (PBS 4.0.21), the request limits and node proxy (4.2.4) and the provider quirks (4.0.10), each shown only when the server's version has it. **Remove** (`delete:pbs`) is refused by PBS while a datastore uses the endpoint.

The **keys are write-only**: PBS answers the access key and never the secret one, and Nexara passes neither on. An edit shows "Unchanged" and sends a key only when one is typed; no key is kept by Nexara, logged or written to History. Changing an endpoint's address, port, region, path style, fingerprint or node proxy asks for the secret key again, since the stored one would otherwise go to the new address, and needs `delete:backup` as well, since it points the datastores on the endpoint at another store. A change is checked against the `s3.cfg` it was read from, so one made meanwhile on PBS is refused and the tab asks you to reload. Nexara's token needs `Sys.Audit` or `Sys.Modify` on `/system/s3-endpoint` and below (per endpoint from PBS 4.0.9).

**Add Datastore** (Backup, with `manage:pbs`) is PBS's own window: a name, a type and the fields it needs. **Local** takes an absolute backing path; **Removable** (PBS 3.2.12) a partition with a filesystem, picked from the server's disks, and a path relative to it; **S3** (PBS 4.0.4) a local cache path, one of the endpoints above and a bucket, typed or picked from the endpoint's list. The GC and prune schedules start on daily as in PBS, and the **Prune Options** tab holds the keep counts PBS turns, with the prune schedule, into a prune job. Under **Advanced**, **Reuse existing datastore** (PBS 3.2.9) takes over the datastore already at the path and, for S3, **Overwrite in-use marker**. The path must be clean (no `.` or `..`), absolute or, for a removable datastore, relative to the device, and not `/`, a system directory such as `/etc`, `/usr`, `/var` or `/home` (PBS follows links and counts a directory of dotfiles as empty), or, for S3, a top-level directory: PBS would otherwise take over what is there. Reusing a datastore (or overwriting the in-use marker) wipes or takes over what another datastore holds, so it also needs `delete:backup`. PBS checks that it can reach an S3 bucket before it creates anything, so an unreachable one is refused with PBS's sentence. The create is a task, shown when it starts. PBS asks Nexara's token for `Datastore.Allocate` on `/datastore`, and for a removable datastore `Sys.Modify` on `/system/disks`.

**Remove** (`delete:pbs`, on each datastore) asks you to type the datastore's name, as PBS does. By default only the configuration goes. **Destroy all data** (for an S3 datastore, *Remove data from S3 bucket and local cache*) also deletes the contents and needs `delete:backup`; the box is off without it. Unless **Keep configured jobs and permissions** is ticked, PBS removes the datastore's verify, sync, prune and tape jobs and its permissions first, which also takes `delete:backup` (when it has jobs) and `manage:access` (when it has permissions), and the server's History counts what went, also when the removal then fails. Removing is a task.

An S3 datastore's panel on Backup says so. Its usage is labelled **Local Cache Usage**, since the data is in the bucket; beside it are the S3 endpoint and bucket and, from PBS 4.1.7, the **S3 traffic** and **S3 requests** PBS has counted since its counters were last reset. **Refresh contents from S3 bucket** (`manage:backup`) has PBS read the bucket again and rebuild the local cache. It asks first, since the datastore is in maintenance ("S3 Refresh") while the task runs and backups to it fail until it ends. PBS asks Nexara's token for `Datastore.Modify` on the datastore.

Two more rows join an S3 datastore's **Configuration** (PBS 4.1.7): **Notification thresholds**, request counts (GET, PUT, POST, HEAD, DELETE) and traffic sizes (upload, download, such as `10GiB`) above which PBS notifies, each empty for none, and the **Threshold reset schedule**, when PBS zeroes the counters those are compared with. The **I/O** chart of an S3 datastore adds PBS's three S3 charts: requests by kind, the download and upload rate, and the totals since the last reset. PBS can also zero the counters on demand; Nexara offers that only through its API (`POST /pbs-servers/{id}/s3-endpoints/{endpoint}/reset-counters`), as PBS's own interface does.

---

## Veeam Backup & Replication

Veeam is a **second backup provider alongside PBS**. Nexara reads a Veeam
Backup & Replication server's inventory, correlates its backup objects to
Proxmox guests, folds the result into backup coverage, and can start and stop
jobs.

**Requirements:** VBR **13.1 or later**, Enterprise Plus, reachable on its REST
API port (9419 by default).

### Connecting a Server

1. Open **Backup** in the navigation rail, then its **Veeam** tab
2. Click **Add Veeam server**
3. Enter:
   - **Server name** — display name
   - **REST API URL** — `https://host:9419`. This is the **REST API root, not the console URL** — getting it wrong is the most common first-time failure
   - **Username** — a VBR admin account, often `DOMAIN\user`. The backslash is significant
   - **Password** — encrypted at rest with AES-256-GCM, like every other stored credential
4. Click **Continue** to fetch the certificate, accept the fingerprint the same way as for a cluster, then click **Add server**

Nexara performs a real logon before saving, so **a failed connection is a failed create**. The product version, API revision and licence edition it negotiates are recorded on the server row and shown in the UI.

The **Test connection** action on an already-registered server, on the **Servers** tab, re-runs that logon and reports the same figures, but deliberately **persists nothing** — diagnosing a broken server should not rewrite its row. It needs `manage:veeam`, not just `view`, because it makes an outbound authenticated connection with stored admin credentials.

Registration schedules the first inventory sync rather than blocking on one. Until it finishes the server shows as **Syncing** rather than reporting an empty inventory as though it were a finished one.

Changing a server's base URL later requires re-entering the password, for the same reason it does on a cluster. So does pinning a different certificate, removing the pin, or turning certificate checks off, through the API: the stored password is only ever sent as protected as when it was saved.

### Mapping Veeam's Clusters to Nexara Clusters

One Veeam server can protect several Proxmox clusters. Nexara reads the clusters from Veeam's own inventory, where each one has an id of its own, and places each guest's backups in one: by Veeam's licence, which names the cluster a backed-up guest is on, or by the guest's SMBIOS UUID in that cluster's inventory. Each Veeam cluster is then mapped to a Nexara cluster. A Veeam cluster is listed once Veeam's inventory shows a node and a guest in it.

Nexara maps a newly found Veeam cluster itself when it is plainly the same cluster: its name equals the Nexara cluster's corosync name, every node Veeam lists is one of that cluster's nodes, by address or by host name, and either a node matched by its address or most of its guests are that cluster's by VMID and name (names alone are not enough: Proxmox's defaults, `pve` and `pve1`…, are shared by unrelated clusters). On an install with one cluster, a single Veeam cluster whose guests are mostly that cluster's is mapped to it too, which covers a standalone node, which has no corosync name. Anything else waits for you on the server's **Clusters** tab, which carries an amber count of Veeam clusters still unmapped; changing a mapping needs a global `manage:veeam`. An unmapped row shows the Nexara cluster holding most of its guests by VMID and name, with **Use** to apply it. Treat that as a hint, not proof: a standby cluster with the same VMIDs and names would match too. A mapped row whose guests match a different cluster says so.

Until a Veeam cluster is mapped, its rows are not attributable to any cluster, so they are visible only to a holder of **global** `view:veeam`, and coverage reports that cluster's guests using PBS data alone. Unmapping a row is how you revoke cluster-scoped access to its backups, and Nexara never maps it again.

A Veeam server can also protect a cluster this Nexara does not manage, such as one another Nexara install manages. Choose **Not managed here** for it. It stays unmapped, with the same global-only visibility, and the **Clusters** tab stops counting it and warning about it. Nexara never removes a Veeam cluster from the list, even after Veeam stops listing it, so this is also the choice for a cluster that has been taken out of Veeam. An **Earlier mapping** row cannot be marked this way.

A job belongs to every cluster its backups reached. It is listed to anyone who may view one of them; a run's log and result message, which can name guests, need view on all of them; and starting, stopping, enabling or disabling it needs `execute:veeam` on all of them.

**Upgrading from 1.18 or earlier.** Earlier releases mapped Veeam's `platformId`, which Veeam shares between every Proxmox cluster on a server, so a second cluster's backups were filed under the first cluster's mapping. The upgrade keeps that mapping as an **Earlier mapping** row, and each pass moves backups from it to the Veeam cluster they belong to as the evidence comes in, and a mapped one disappears once it holds nothing. Backups no evidence can place, such as those of a guest deleted long ago, stay on it, attributed as before; unmap it to make them visible to global holders only. If Nexara cannot tell which Veeam cluster the old mapping meant (a node Veeam knows by a DNS alias, say), that cluster shows unmapped on the **Clusters** tab after the first pass until you map it. If you had unmapped the old mapping, it stays, and nothing is mapped automatically.

Removing a cluster from Nexara unmaps its Veeam clusters rather than deleting the collected Veeam history — re-add the cluster and re-confirm.

### Coverage, Orphans and Manual Pins

Backup objects are correlated to guests on the **SMBIOS UUID**, which Veeam carries in its `objectId` (from Veeam 13.2 inside a longer id that also names the cluster and the VMID). That makes the match deterministic rather than a name guess — and a name match would silently report a rebuilt guest as protected by a backup of the machine it replaced. Only a guest recorded with no SMBIOS UUID falls back to its name, and coverage marks that **name match**.

- **Orphans** (the server's **Orphaned** tab) are backup objects whose Veeam cluster *is* mapped but which match no guest on it: a deleted VM, a template whose name was reused under a new UUID, a host rebuilt in place. They consume repository space for machines that no longer exist in the form that was backed up, and the Veeam console does not call them out.
- **Manual pins** are the escape hatch for what automatic resolution cannot know — a guest whose SMBIOS UUID changed, or an orphan you recognise. Pin the object to a guest (**Map to this guest** on an **Orphaned** row) and no sync overwrites it.

  A pin records the guest's SMBIOS UUID as it stood when you made it. Proxmox reuses a VMID once its guest is destroyed, so without that check a pin to VMID 105 would silently transfer to whatever new machine inherits 105. A collector churn or a rename leaves the pin alone; a genuine identity change invalidates it and the object returns to automatic resolution.

### Running Jobs

Job control needs **`execute:veeam`**, which is separate from `manage:veeam`. The built-in **Admin and Operator** roles both hold it, and on upgrade it was mirrored onto every custom role that already held `manage:backup`. Add it to any other custom role that should be able to run backups.

The server's tabs are **Jobs**, **Runs**, **Repositories**, **Clusters**, **Orphaned** and **Servers**.

From **Jobs** you can **start** and **stop** a run, and **enable** or **disable** a job's schedule. A job's **Guests** are the guests its last finished run processed, counted from that run's tasks (a run that failed or was stopped counts only while the job has no count): Veeam's own figure counts what the job includes, so a whole resource pool is one. A job with no counted run reads `-`. **Runs** lists the sessions, to the users of every cluster the job reaches now, so a job that later reaches a second cluster shows that cluster's users its earlier runs too; open one to see its per-guest **tasks**, which is what names *which* guest in a job failed rather than showing the job as a single red row. Session logs are read live from Veeam on demand rather than stored, so an empty log is the normal result for a run that was killed.

Job control has its own rate limit (30/min per IP), deliberately separate from and looser than the 10/min budget shared by add/edit/test — an afternoon of ordinary job control should not lock you out of registering a server.

A job Nexara itself stopped is excluded from the `veeam_job_failed` alert metric; stopping a run on purpose should not page anyone. A failed job that reaches several clusters counts on each of them, so a rule on each pages for it.

### Veeam's Own Guests, and DRS

A Veeam deployment puts machines on the cluster it protects — worker appliances it powers on for a job and off again afterwards, and often the VBR server itself. Nexara identifies them and shows them alongside the mapping on the **Clusters** tab, so coverage does not count them as unprotected guests. The coverage report reports them as *excluded (Veeam infrastructure)* rather than unprotected.

**DRS keeps off them by default** — the cluster's DRS settings carry a **Never migrate Veeam's own guests** switch (the `exclude_veeam_workers` field in the API), on by default including for existing installs. DRS treating a worker as ordinary load migrates it mid-backup and the job running on it fails. They are still *scored* — their load is real — but never selected for migration.

Note the limit: this pins the guests Veeam **owns**. It does not stop DRS moving a *protected* guest away from the node its worker happens to be on, which silently downgrades that guest's transport from hot-add to network mode — no error, just a slower backup. Covering that would mean pinning half the estate to wherever Veeam last placed a worker, and Veeam re-places them per job run.

### Veeam Alerts

Four metrics are backed by the Veeam inventory rather than the metric tables, and are configured like any other alert rule:

| Metric | Unit | Scopes | Meaning |
|--------|------|--------|---------|
| `veeam_rpo_hours` | hours | cluster, VM | Hours since the newest restore point. At cluster scope, reports the **worst** guest |
| `veeam_malware_status` | 0–3 | cluster, VM | Newest restore point's verdict: Clean 0, Informative 1, Suspicious 2, Infected 3 |
| `veeam_repo_used_percent` | % | **global only** | The fullest repository |
| `veeam_job_failed` | count | **cluster only** | Jobs whose latest run failed, excluding runs Nexara stopped |

`veeam_repo_used_percent` is global-scope only because one repository holds the backups of every cluster a Veeam server protects — there is no cluster to attribute it to. A global rule raises alerts with no cluster, which existing RBAC already handles: such an alert is readable only by a holder of global `view:alert`. `veeam_job_failed` is cluster-only because a job protects many guests, so there is no single VM to blame.

### Proxmox Task Alerts

Nexara collects every Proxmox task into its task history, including the terminal status Proxmox reported. Three metrics turn that into a notification:

| Metric | Unit | Scopes | Meaning |
|--------|------|--------|---------|
| `pve_backup_failed` | count | **cluster only** | `vzdump` backups that failed inside the Duration window |
| `pve_task_failed` | count | **cluster only** | Tasks of **any** type that failed inside the Duration window |
| `pbs_task_failed` | count | global, cluster | Proxmox Backup Server tasks that failed inside the Duration window, including the runs of its own scheduled jobs |

Three things to know before creating one:

- **Duration is the window being counted**, not "how long the condition must persist" as it is for the percentage metrics. The form defaults it to 24 hours for these two. Leaving it at 300 seconds creates a rule that counts only the last five minutes — a nightly backup that failed at 02:00 has aged out long before anyone reads the alert, so the rule evaluates false every tick and can never fire. These two metrics accept up to **30 days** (2592000), where every other metric is capped at 24 hours: a weekly backup needs a window longer than a week to be seen at all.
- **A task that completed with warnings is not a failure.** Proxmox reports `WARNINGS: N` for a run that finished with non-fatal warnings, and `vzdump` emits it routinely; a backup that warned still produced a backup. Nexara uses one success rule everywhere, so this agrees with what the **Tasks** tab of the **Events** page shows for the same task.
- **A cancelled task is indistinguishable from a broken one.** Proxmox records an operator who stops a migration exactly as it records one that failed, so `pve_task_failed` will count both — which is why the alert text says "failed or cancelled". Prefer `pve_backup_failed` unless you want that noise: nobody cancels backups by hand.

Both are cluster-scoped because a task's node is stored by name while an alert rule targets a node by ID. The alert names the failed tasks, so the node is one click away on the **Tasks** tab of the **Events** page.

A third metric, `pbs_task_failed`, does the same for the Proxmox Backup Server tasks Nexara started (a garbage collection, a verify, a prune, a job run from Nexara) and the runs of the server's own scheduled jobs: its scope is **global** (every PBS server) or **cluster** (the servers attached to that cluster), and a global rule needs install-wide `manage:alert`. The alert names the server and the latest failure. A task with no known outcome is never counted: neither the `unknown` PBS reports when it cannot read a task's end, nor `outcome unknown, check the server` (the server's certificate changed while the task ran), nor a `vanished` task, one whose status could not be read for a day (the Tasks tab shows that one as Failed, not Unknown). A scheduled job's runs are counted when Nexara's token may see them (see [PBS Tasks in Activity and Tasks](#pbs-tasks-in-activity-and-tasks)).

---

## Snapshots

Open **Snapshots** in the navigation rail for every guest snapshot across every cluster in one table — the page exists to find the ones somebody took "just for a minute" eight months ago.

### The Inventory

A strip of four figures summarises the fleet: **Snapshots**, **Guests with snapshots**, **Older than 7 days** (amber) and **Older than 30 days** (red). Below it, in **All snapshots**, one row per snapshot with **Age**, **Name**, **Guest**, **Cluster**, **Node** and **Created**. A **RAM** badge marks snapshots that captured guest memory. Expand a row for its description, parent snapshot, VMID, last-seen time and current guest status.

Filter by cluster, guest type (VMs / containers), age bucket (older than 7 days, older than 30 days, unknown age), or free-text search across snapshot name, guest name, VMID, description, node and cluster.

### Acting on a Snapshot

- **Open guest** — jump to the guest's detail page
- **Edit** — on a guest's own **Snapshots** tab, each snapshot has Proxmox's Edit window: its time, a **Description** you can change, and its settings as Proxmox keeps them (a container's environment is hidden without `manage:container`). Changing the description needs `execute:vm` or `execute:container`; without it the window is read-only
- **Refresh from Proxmox** — re-read that one guest's snapshots immediately instead of waiting for the next collector pass
- **Delete snapshot** — inline confirm, then the delete runs as a Proxmox task and the row clears when it succeeds. Deleting needs `delete:vm` for VMs or `delete:container` for containers; without it the button is disabled

### Naming a Snapshot

A snapshot's name starts with a letter, uses only letters, digits, `-` and `_` (no spaces), and is 2 to 40 characters long. Nexara checks this in the **Take snapshot** dialog before asking Proxmox. Proxmox reserves some names, and they differ by guest kind:

| Guest | Refused names |
|-------|---------------|
| VM | `current`, and `pending` in any capitalisation |
| Container | `current` and `vzdump`, exactly as written |

For a VM the dialog also has **Include RAM state**, unticked by default. Ticked, the snapshot saves what is in memory too, so a rollback resumes the VM where it was. A container has no such option.

### How the Inventory Stays Current

Proxmox has no bulk snapshot endpoint, so the collector walks one listing per guest on its own cadence — every **5 minutes** by default, tuned with `SNAPSHOT_SYNC_INTERVAL`. That pass is deliberately conservative about deleting rows: a guest on an offline node, a guest whose listing errored, or a listing that came back empty (which Proxmox never legitimately returns) leaves that guest's rows untouched, so a transient blip can never look like "all your snapshots vanished". Rows are only removed when the guest itself has left the inventory, or when a successful listing says the snapshot is gone.

> Snapshot age is also an alertable metric — see the `snapshot_age_days` metric under [Alert Configuration](#alert-configuration) — and **Snapshot inventory** is one of the [report](#reports) types.

---

## Power (UPS monitoring)

Open **Power** in the navigation rail to watch the UPSes your Network UPS Tools (NUT) servers report: whether each one is on mains or on battery, how much charge and runtime it has left, its load, and a history of power events. Nexara reads upsd over its network protocol. It sends a UPS command or changes a setting only when someone runs one from a UPS's page, through an account you give it (see [UPS Commands and Settings](#ups-commands-and-settings)). It never logs in as a monitor (NUT's `LOGIN`) and never asks for a forced shutdown (`FSD`), so reading cannot change what your existing `upsmon` setup does. A setting changed from Nexara can: the battery-low point is when `upsmon` shuts machines down.

### Before You Add a Server

- **upsd must be reachable from the Nexara container**, on TCP 3493 unless you changed the port. upsd listens on localhost only until told otherwise: add a `LISTEN` line for an address Nexara can reach to `upsd.conf` and restart upsd.
- **Some NAS appliances run upsd for their attached UPS and answer only an allow-list of client addresses.** Add the address Nexara connects from to that list.
- **No account is needed to read.** upsd serves status to any client that can connect, so leave the username and password empty unless you want to run UPS commands from Nexara. For that, give it a dedicated `upsd.users` entry with **no `upsmon` line**, so that account can never act as a monitor (see [UPS Commands and Settings](#ups-commands-and-settings)).

### Adding a NUT Server

**Add NUT server**, at the top of the Power page (needs `manage:ups`). Give it a name, the host (a hostname or IP address, with no scheme or port), the port, and the **Connection security**:

- **Plain TCP** — the usual case for upsd on a LAN.
- **STARTTLS (required)** — the connection is upgraded before anything else is sent. A server that does not offer STARTTLS is an error, never a silent fall-back to plain text. Verify its certificate against the public CAs and the [ones you imported](#trusted-ca-certificates), or pin its SHA-256 fingerprint.

**Test connection** connects before you save and lists the UPSes the server reports; saving tests again, so a typo in the address is a failed save rather than a server that never reads. Three things ask for confirmation instead of refusing:

- a private address (a NUT server on your LAN is the usual case);
- a password that would cross the network in plain text;
- a password sent over TLS without a verified or pinned certificate, which would reach whoever answers on that address.

Changing the host or port of a saved server requires re-entering its password: a stored password is only ever sent to the address it was saved for. So does making the connection less protected (turning TLS off, or no longer verifying the certificate), pinning a different certificate or removing the pin: a stored password is only ever sent as protected as when it was saved, since the account can run UPS commands.

### What the Power Page Shows

A strip above the tabs gives the number of UPSes on battery, the shortest runtime, the total load, and **Nodes protected**, which names each node that is not (see Shutdown Protection). While any UPS is on battery, a banner above the strip names it and the shortest runtime left.

- **Devices** — a row per UPS with its status, charge, runtime, load, power and input voltage. A power figure marked **≈** is estimated from load × the UPS's rated power, for a UPS that does not measure it.
- **NUT servers** — each server's upsd and protocol versions, when it was last read, and the last error, with a **Test connection** button that checks a saved server's connection. **Connected** means the last poll succeeded within three poll intervals (and at least two minutes); a server whose last success is older reads **Not polled lately**.
- **Power events** — outages, low battery, overloads, bypass, voltage correction, a battery that needs replacing, lost contact, stale driver data, and self-test results. Expand a row for the lowest charge and runtime and the peak load seen during it.

Click a UPS for its detail page. Its **Overview** has a strip of the latest readings and, below it, a chart over 1 hour to 7 days of the reading you pick in the strip: charge, runtime, load, or input and output voltage (the input's lowest and highest reading in each bucket show sags and surges, and shaded spans mark time on battery), then its maintenance windows. Its other tabs are **Powers**, **Variables** (every variable upsd reports, with its description), **Commands**, **Power events** (the UPS's own events) and **History** (see A UPS's History). The search palette (Ctrl+K) finds a UPS by its name, description, model or NUT server, and the Power page by "power", "ups" or "nut", for a holder of a global `view:ups`.

**A UPS Nexara cannot read shows that, never its last state.** **Unreachable** means upsd did not answer (**Rolling update** instead, when its NUT server runs on a node a rolling update is upgrading or rebooting and you may see that node; see UPS Alerts), **Driver down** that upsd answered but its driver for that UPS is not connected, and **Data stale** that the driver stopped updating. A reading older than three poll intervals (and at least two minutes), while upsd last answered, shows **No recent reading**: the poller stopped reading it. A server whose polling is turned off (**Poll this server**, in its Edit dialog) shows **Polling off**, keeps its history, and is left out of the alerts.

An event's end that Nexara did not see is marked on its duration. **≤** means contact was lost and the condition had cleared by the next reading, so it lasted at most that long. **≥** means Nexara stopped watching while it was still going: polling was turned off, or upsd stopped listing the UPS.

### What Each UPS Powers

Nexara works out which nodes a UPS powers from who is logged in to it. Every `upsmon` that watches a UPS logs in to that UPS's upsd, and upsd lists those logins by address (NUT's `LIST CLIENT`, which needs no account). Once a minute, while the UPS is on mains, Nexara reads that list and matches each address to a node's cluster address or one of its interfaces' IPv4 addresses. A match adds the node to the UPS's **Powers** tab as found from its login. Found nodes are never removed automatically: a node that stops logging in still draws power from the UPS, and that is what the check below is for.

Add by hand what Nexara cannot find, with **Add** on the UPS's **Powers** tab: a node, or a label for something that is not a node, such as a switch or a NAS. Adding a node needs `manage:ups` and `view:node` on its cluster. **Remove** takes a node off for good: its next login does not add it back, and only adding it by hand again restores it.

A NUT server that runs on a node, with the UPS on its USB port, has its own `upsmon` log in over loopback, and that login counts for the node it runs on. Nexara knows that node when the server's address is one of the node's. Otherwise set it under **Where … runs** on the Powers tab, which needs `manage:ups` and a global `view:node`, since a server's node may be in any cluster.

### Shutdown Protection

Each node a UPS powers gets a verdict on whether it would shut down before the battery runs out:

| Verdict | Meaning |
|---------|---------|
| **Protected** | A `upsmon` on the node is logged in to this UPS |
| **Not protected** | None is, so in a long outage the node loses power without shutting down |
| **Checked elsewhere** | Marked **Protected another way**: the node shuts down some way Nexara cannot see |
| **Node offline** | Nexara sees the node offline (rebooting, or still off after an outage), so there is nothing to judge |
| **Not checked yet** | Nexara has not listed this UPS's logins on mains yet, cannot tell this node's logins from another node's, or has no recent status for the node |

- A node that was logged in reads **Not protected** only after it is missing from two listings in a row, so a `upsmon` restart does not raise it.
- **Logins are listed only on mains.** Nodes log out on purpose as they shut down, so during an outage the logins hold where they were until the UPS is back on mains; a node that has shut down still reads **Node offline**.
- **Not protected** shows on the health pill, naming the node and its cluster, on the Power page's **Nodes protected** figure and its outage banner, on the UPS's Powers tab, on the node's **Power** panel, and on the [topology map](#topology-map)'s Power overlay. The outage banner leaves out a node that another UPS, still on mains, also powers.

**Fixing a node that is not protected.** The node's **Summary** tab has a **Power** panel, for `view:ups` holders, with the UPSes that power it, their charge, runtime and load, and the verdict. For a node that is not protected it gives the two lines to add on the node:

```
# /etc/nut/nut.conf
MODE=netclient

# /etc/nut/upsmon.conf
MONITOR ups01@192.0.2.40 1 <user> <password> secondary
```

Install NUT's client on the node (`apt install nut-client`), take an account from the NUT server's `upsd.users` that has an `upsmon secondary` line, and restart `nut-monitor`. NUT before 2.8 spells `secondary` as `slave`. Use the address the node reaches upsd at, which is not always the one Nexara uses: when Nexara reaches upsd over loopback, the panel leaves the address for you to fill in. Within a minute of the login the node reads **Protected**.

During an outage, a node that is not protected and that no UPS still on mains powers gets **Shut down … now** on its Power panel, for `manage:node` holders. It is the node's own Shutdown, behind the same confirmation.

**upsd behind NAT, a proxy or an ingress.** upsd then sees every login from one address, the proxy's, so Nexara cannot tell which node a login came from: nothing is found, and nodes added by hand read **Not protected** even with `upsmon` running. Let upsd see the nodes' own addresses (for a Docker Swarm service, publish its port with `mode: host` rather than through the ingress), or switch on **Protected another way** for each node, on the Powers tab or the node's Power panel. The same switch covers a node shut down by other software, such as a UPS vendor's own agent. It needs `manage:ups`.

**upsmon over IPv6.** Interfaces are matched by their IPv4 addresses, so a login over IPv6 is found only when it comes from the node's cluster address. Point the node's `MONITOR` line at upsd's IPv4 address, or switch on **Protected another way** for it.

### UPS Commands and Settings

A UPS's page has a **Commands** tab with the instant commands upsd offers for it (NUT's `INSTCMD`), and its **Variables** tab marks the variables upsd lets clients set (`SET VAR`), with a **Set** button on those you may change. Nexara lists both every 10 minutes, and again when the driver changes.

**The account.** upsd runs a command or sets a variable only for an account in its `upsd.users`, and checks the account only when a command runs. Add one for Nexara, and enter it on the NUT server in Nexara:

```
[nexara]
  password = <pick one>
  actions = SET
  instcmds = ALL
```

`actions = SET` is for variables and `instcmds` for commands. To keep Nexara from ever cutting a UPS's power, list only the commands you want (one `instcmds = <command>` line each) instead of `ALL`, and leave out `actions = SET`, since upsd cannot limit SET to some variables and most of them can change the power (below); upsd enforces both itself. Leave out `upsmon`. The NUT servers table's Access column reads **Commands** once upsd has taken a command from the account; until then the first command is its test.

**What a command can do.** Commands are grouped by what they can do to what the UPS powers, and each group asks for a different confirmation:

| Group | Commands | To run one |
|-------|----------|------------|
| Everyday | the beeper, the front-panel test, and every `*.stop` (stopping a battery test, cancelling a shutdown in progress) | A click |
| Tests | battery tests (`test.battery.*`) and calibration: they drain the battery, a deep test down to low | A confirmation |
| Powers on | `load.on*`, `outlet.*.load.on*` | A confirmation |
| Driver | `driver.reload*` | A confirmation |
| Cuts power | `load.off*`, `outlet.*.load.off*`, `shutdown.*` but `shutdown.stop`, `bypass.start`, `driver.killpower`, and **any command Nexara does not recognise** | The UPS's name typed |

A command that cuts power also takes `manage:node` on every cluster with a node the UPS powers or has powered (one removed from its Powers tab still counts), and on the cluster of the node its NUT server runs on; when Nexara knows none of these, `manage:node` everywhere. Its dialog lists those nodes with the guests running on each, and warns when the NUT server runs on one of them: cutting the power stops it too, and Nexara may not hear how the command went.

**Settings.** A variable is set only to a value upsd will take: one of the values it lists for an ENUM, a number within a range it lists, at most its `STRING:n` characters. Most variables can change the power the UPS supplies or when `upsmon` shuts machines down (`battery.charge.low` set to 0 means no low-battery warning before the battery is flat), so setting any of them is gated as cutting power is: `execute:ups` too, `manage:node` on the clusters the UPS powers, and a confirmation; `driver.flag.allow_killpower` takes the UPS's name typed. Only those that describe the UPS (`device.contact`, `device.description`, `device.location`, `ups.id`, `battery.date`, `battery.mfr.date`), the beeper's status and the driver's debug level need `manage:ups` alone. upsd's own placeholder lists (one value, such as snmp-ups's `battery.date`) are not offered for editing.

**Outcomes.** upsd answering a command only means it passed it to the driver. On NUT 2.8 Nexara asks for the driver's own answer for up to a minute, and the run reads **succeeded**, **failed** (with what the driver or upsd said), or **unconfirmed** when no answer came; NUT 2.7 cannot say, so its runs read unconfirmed. A variable that took is read back. The Commands tab lists the runs with who asked for each. The audit log records each command and variable by name, never a variable's value, as `ups_command_sent` (upsd took it) or `ups_command_failed` (upsd refused it, or could not be reached); the driver's later answer is in the run list only.

**Limits.** Running commands and setting variables is limited to 30 a minute per user. Nexara waits on at most 16 drivers' answers at once, 4 on one NUT server; past that a command or setting is refused (429) until one finishes, except a cancel (`*.stop`), which always goes out, without waiting for the driver's answer, and reads unconfirmed.

### Polling and History

Every enabled server is read every **10 seconds**, tuned with `NUT_POLL_INTERVAL` (minimum `2s`). `0` stops polling every server, and within two minutes every UPS reads as unreachable and counts toward `ups_unreachable`; to stop watching one server, turn its polling off instead. A server that stops answering is retried after 10 seconds, doubling up to 5 minutes. Readings are kept at full resolution for 30 days; 5-minute and hourly rollups, which the longer chart ranges read, are kept without a limit.

### Permissions

| Permission | Allows | Granted to |
|------------|--------|------------|
| `view:ups` | The Power page, UPS issues in the health pill, the UPS dashboard widget, a node's Power panel, the topology's Power overlay, UPS search results; with `view:alert`, the UPS alerts; with `manage:alert`, the UPS alert rules | Viewer, Operator, Admin |
| `manage:ups` | Adding, editing and testing NUT servers; adding and removing what a UPS powers, and marking a node protected another way (with `view:node` on the node's cluster); setting the node a NUT server runs on (with a global `view:node`); setting a UPS's variables (with `execute:ups` and `manage:node` too for one that can change its power) | Operator, Admin |
| `execute:ups` | Running a UPS's instant commands (with `manage:node` too for one that cuts its power) | Operator, Admin |
| `delete:ups` | Removing a NUT server and the UPS history collected from it | Operator, Admin |

All four must be held install-wide: the UPS routes refuse a grant held on one cluster, so the Power page and its entry in the navigation rail appear only with a global `view:ups`. Custom roles were given the same `view`, `manage` and `delete` actions on `ups` as they hold on `pbs` when UPS monitoring arrived, and no `execute:ups`. Built-in roles cannot be edited, so every Operator can run every UPS command; to keep someone from that, give them a custom role.

### UPS Alerts

Six metrics read the UPS readings and are configured like any other alert rule. A NUT server belongs to no cluster, so a rule has one of two scopes: **Global (all UPS)** judges every UPS and its alert names the worst one, as `ups@server`; **One UPS** judges the UPS it names. Either needs a global `manage:alert` and a global `view:ups`, since its alerts name a UPS and its reading; the form offers the UPS metrics only with that view, and turning such a rule off needs only `manage:alert` (without the view, the rules table shows a disabled one as **No** with "Enabling it takes view:ups" instead of its toggle). Their alerts are shown only to holders of a global `view:ups`: without it they are left out of the Alerts list, the dead-letter queue and their counts, and opening, acknowledging or resolving one answers as if it did not exist. Removing a NUT server removes the rules that name one of its UPSes, with their alerts.

| Metric | Unit | Meaning |
|--------|------|---------|
| `ups_on_battery` | count | UPSes on battery |
| `ups_battery_charge` | % | The lowest battery charge |
| `ups_runtime` | **minutes** | The shortest runtime left |
| `ups_load` | % | The highest load |
| `ups_unreachable` | count | UPSes Nexara cannot read: unreachable, driver down, stale data, or a reading too old |
| `ups_replace_battery` | count | UPSes reporting a battery that needs replacing |

- **A UPS Nexara cannot read holds a rule only if it could tip it.** Rules are judged on the UPSes Nexara can read. If one it cannot read was last seen meeting the condition (the UPS that was on battery went silent), the rule neither fires nor resolves until it reads again; otherwise it is judged without that UPS, and the alert's text says how many were not read. So a broken `ups.conf` entry cannot silence the others. `ups_unreachable` is the rule that tells you a UPS cannot be read, so pair the others with it.
- **A server with polling turned off is left out** of every rule, `ups_unreachable` included.
- **A UPS under a maintenance window** (see Maintenance Windows) drops out of the global rules, and the rules naming it hold: they neither fire nor resolve while the window is open. A global rule that only the UPS under a window would trip holds too, so opening a window during an outage does not report it over.
- **A rolling update that reboots a NUT server's node** — upgrading, rebooting or health-checking it, in a running job — reads that server's UPSes as down for the update: `ups_unreachable` leaves them out, and holds where they alone would trip it (a rule naming one holds), so an alert neither fires nor resolves for them. For a viewer who may see the server's host node (`view:node` on its cluster), the health pill says "NUT server rebooting for a rolling update" instead of "UPS unreachable" and the UPS reads **Rolling update**; anyone else sees it unreachable, since that would say a rolling update is running there. That lasts until Nexara has read the UPS again, at most ten minutes after the node is back, since the poller retries a server it lost on a backoff of up to five minutes. It needs the server's host node to be known (see What Each UPS Powers); a paused job's node is not counted, so a real failure during a long pause alerts.
- **A forced shutdown on mains is not an outage.** `ups_on_battery` counts UPSes on battery, so the FSD that `upsmon -c fsd` sets during a shutdown test does not trip it.
- The form starts charge and runtime rules at **<**, since those watch a level running down, and the on-battery, charge and runtime rules with **no cooldown**: the cooldown runs from when the last alert resolved, and an hour of it would swallow the second outage of a storm.
- Rules are evaluated every 60 seconds, so an on-battery alert arrives within about a minute of the switch, plus the rule's Duration.


---

## Windows Guest Tools

Nexara tracks the **virtio-win drivers** and **QEMU guest agent** inside Windows
guests, and can stage updates to them.

### Why Updates Apply on Reboot

Installing the virtio-win tools restarts the QEMU-GA service — the very channel an install would be driven through. Running the installer directly kills its own session mid-install. On top of that, upstream's driver upgrade fails with error 1603 when the drivers are in use, and a `viostor` boot disk always is.

So Nexara does not run the installer through the guest agent. It writes a script into the guest and registers it as a scheduled task running as SYSTEM, which executes detached — at the next boot, or immediately if you ask — and leaves a result file Nexara reads back. That is both the workaround and the natural implementation of "update on reboot".

### Configuring a Cluster

The cluster's **Configure** → **Guest tools**. The cluster `mode` is:

| Mode | Behaviour |
|------|-----------|
| `disabled` | **Default.** The automatic pass does nothing |
| `report` | The automatic pass detects and reports versions, and never writes into a guest |
| `staged` | The automatic pass detects, and stages updates on guests that need them |

The mode governs the automatic pass only. The actions on a guest's own page work in any mode.

Also on the cluster config:

- **Target version** — by default it follows the virtio-win ISO target, then the stable release; or pin the fleet to a specific version
- **Snapshot before an immediate update** — take a snapshot before **Update now**, never before staging (off by default; not every storage type supports snapshots)
- **Maximum guests updating at once** — how many guests the automatic pass may stage at once (default 5)

Per guest, on its **Guest tools** tab, you can set **Exclude from automatic updates** (never touch this one, whatever the cluster mode says, which also blocks staging by hand) and a **Pinned version**. The API also takes a **note**, so the reason an exclusion exists outlives whoever set it.

### The Fleet View

The guest list shows each Windows guest's installed guest-tools version alongside the target, and a badge: **Staging**, **Staged for next boot**, **Installing**, **Failed**, **Updated - reboot to finish**, **Update available**, **Up to date**, **Unknown** or **Excluded**. The QEMU guest agent's own version and whether its service is running are on the guest's **Guest tools** tab, not the fleet table.

A guest counts as Windows when its **OS type** is a Windows one (`win7` to `win11`, `w2k`, `w2k3`, `w2k8`, `wxp`, `wvista`) or its guest agent reports Windows. Either is enough. Other guests are not listed and cannot be staged.

The fleet table's actions are icon buttons, apart from **Exclude** (**Include** once a guest is excluded). On the guest's **Guest tools** tab they are **Re-check**, which re-reads the guest now; **Stage update at next boot**; **Update now**; and **Cancel staged update**, which removes a staged task that has not fired yet. Detection is a read (`view:guest_tools`); changing policy needs `manage:guest_tools`; staging or cancelling needs `execute:guest_tools`.

> Two version spellings are unavoidably in play: upstream's directory version (`0.1.302-1`) and the installer's `DisplayVersion` as Windows reports it (`0.1.302`), which matches the ISO filename. Nexara stores what the guest said and normalises to the suffix-less form when comparing.

### virtio-win ISOs

An update needs an ISO to install from, and Nexara can keep one in Proxmox storage for you. The cluster's **Configure** → **Guest tools** stacks everything on one page: the virtio-win storage config at the top, then the cluster's guest-tools policy, the fleet table, the ISO download history, and the download source at the bottom.

These actions are gated on the **storage** permissions (`view:storage` / `manage:storage`), not the guest-tools ones, because downloading writes into a Proxmox storage.

> Upstream publishes **no ISO checksum** — its `CHECKSUM` file covers only the RPMs — so a downloaded ISO is not hash-verified, which is why the source should be HTTPS. Downloads are dispatched asynchronously and reconciled from their Proxmox task ID, so a download finishes correctly even if Nexara restarts.

#### When it checks

The **virtio-win ISO** panel shows **Last checked** and **Next check**, and lets you say when the next one lands:

| Schedule | Behaviour |
|----------|-----------|
| `Every 6 hours` | **Default.** Counted from the last check, so restarting Nexara no longer resets the cycle |
| `Daily at HH:MM` | One check a day, at that time |
| `Weekly on <day> at HH:MM` | One check a week |

What is really being scheduled is not the upstream lookup — that is one small request — but the **~840 MiB fetch** a lookup can dispatch, which is why the timed options exist: point them at a maintenance window.

For the timed options, set the **time zone** as well. Left on `Server time` the hour is read in the container's own zone, which is almost always UTC.

**Check now** is available while **Download automatically** is on — it is the manual
trigger for that cycle, and with the cycle off there is nothing to trigger. It
runs the check immediately without waiting for the next slot: it refreshes the release list from the source and downloads only if the target ISO is actually missing. That is the difference from **Download now**, which fetches the version you have selected. Both run against the *saved* config, so save first.

Enabling the feature, changing the target storage, or changing the pinned version each schedule a check within the minute — the schedule only governs the unattended cycle.

**Remove superseded ISOs** is off by default. Ticked, each time the target ISO is on the storage (after a download, or on a check that finds it already there), Nexara deletes the other virtio-win ISOs from that storage. It always keeps the target version, the stable release, any version pinned by any cluster (a pin on one cluster protects that ISO for all) and any ISO attached to a CD/DVD drive of a VM in the cluster. It touches only files named `virtio-win-<version>.iso`, and does nothing when it cannot tell what to keep or which ISOs are attached.

#### Downloading from a mirror (air-gapped installs)

**Download source**, at the bottom of the tab, is where releases are discovered and ISOs fetched from. It applies to **every cluster on the install**, not just the one you are looking at, and changing it needs `manage:settings`.

Leave it empty to follow upstream. Point it at an internal mirror when neither Nexara nor the Proxmox nodes can reach `fedorapeople.org` — both have to reach it, since Nexara reads the release list and the *node* fetches the ISO.

The mirror must be a copy of the upstream tree, so that `<base>/archive-virtio/virtio-win-<version>/` holds each ISO:

```bash
wget -m -np https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/
```

Serve the resulting directory over HTTP and set the base URL to its root. The `stable-virtio/` redirect is not needed — without one, Nexara uses the newest version in the archive index instead.

> Two confirmations you may be asked for, both once, both deliberate: a base that resolves to a **private address** (which an internal mirror always does), and a **plain-HTTP** base. HTTP means the driver media a Windows guest installs arrives with no integrity or authenticity protection, and upstream publishes no checksum to fall back on — so serve the mirror over HTTPS. Cloud metadata and other never-routable addresses are refused outright and cannot be confirmed through.

After changing the source, run **Check now** to rebuild the release list from it; the versions listed until then were discovered against the previous source.

---

## Alert Configuration

Open **Alerts** in the navigation rail. Its tabs are **Alert history**, **Alert rules**, **Channels** and, with `view:notification_dlq`, **Dead-letter queue**.

### Alert Rules

1. Open the **Alert rules** tab, which lists the saved rules
2. Click **Create rule** at the top of the page
3. Configure:
   - **Name** — descriptive rule name
   - **Scope** — what the rule judges, which depends on the metric. For CPU, memory, disk and network: **Cluster** (each node of the cluster in turn, with one alert per node; guests are not judged), **Node** (one specific node), or **VM** (one specific guest). VM-scoped rules are pinned to the guest's VMID within the cluster, so they keep working across migrations and inventory re-syncs. The Veeam and UPS metrics add **Global (all Veeam servers)**, **Global (all UPS)** and **One UPS**.
   - **Metric** — one of 19. These seven are the general ones; the others are under [Veeam Alerts](#veeam-alerts), [Proxmox Task Alerts](#proxmox-task-alerts) and [UPS Alerts](#ups-alerts):

     | Metric | Unit | Scopes |
     |--------|------|--------|
     | CPU usage | % | cluster, node, VM |
     | Memory usage | % | cluster, node, VM |
     | Disk read | bytes/s | cluster, node, VM |
     | Disk write | bytes/s | cluster, node, VM |
     | Network in | bytes/s | cluster, node, VM |
     | Network out | bytes/s | cluster, node, VM |
     | Snapshot age | **days** | cluster, VM |

     **Snapshot age (days)** reads the guest snapshot inventory rather than the metrics history, so it behaves differently from the rest: the value is the age of the oldest dated snapshot in scope, node scope is not offered (picking the metric switches a node-scoped rule to cluster scope), and snapshots whose creation time Proxmox does not report are excluded rather than counted as ancient. With no dated snapshots in scope the condition is false, so the alert auto-resolves once the offenders are cleaned up.

     **Memory usage** on a VM needs the balloon driver's statistics. A VM without them is measured only from the host, which sits near 100% for most VMs, so such a reading is not judged and the rule does not fire.

     **Disk read/write** and **Network in/out** are rates in bytes/s, measured between samples. Under load Proxmox at times leaves a running VM's disk counters unreported (it reads them as 0). Nexara then keeps the last reported figures, for up to six hours, and marks the sample — for a node, any sample in which one of its guests was unreported or a guest list could not be read. A disk rule skips marked samples, holding (neither firing nor resolving) while the newest sample is one, and measures the rate across them once a reported sample follows. A counter Proxmox never reports while the guest runs (network on a VM without a NIC, say) is never judged, so a `<` rule on it never fires. When a counter falls — a guest restarted, stopped or moved off the node, or a node's guest list could not be read — the rule holds until the counter is back at its earlier level or that sample is older than the rule's duration plus ten minutes. A dip Nexara could not mark — one already under way when it started, or one past six hours — can still read as a burst, so give node- and cluster-scope disk rules a duration rather than `0`.
   - **Condition** — threshold and comparison (e.g., CPU > 90%)
   - **Duration** — how long the condition must persist before firing; `0` fires on the first breaching sample. The alert goes pending at the first check that sees the condition and fires once every sample in the duration has met it, so 300 fires about five minutes after the condition starts. A check that finds the condition no longer holding resolves a fired alert and drops a pending one, which never notified anyone and starts no cooldown
   - **Severity** — info, warning, critical
   - **Cooldown** — minimum time between re-fires, measured from when the previous alert resolved
4. Add an **Escalation chain** — this is how the rule notifies; a rule with an empty chain never sends anything
5. Add a custom message template (optional). It is a Go template, and every channel type carries it: under the chat channels' own text (Slack, Discord, Teams, Telegram), in the email's body, as the webhook payload's `message` and in a PagerDuty event's details. `{{.Message}}` in it is the alert's own one-line message, such as `cpu_usage > 90 on pve-01 (current: 95.00)`. A channel with a template of its own sends that instead, and can place the rule's message in it with `{{.Message}}`. A template cannot use `range`, `template` or `block`, and a `print`, `printf`, `println`, `html`, `js` or `urlquery` in it may be handed and produce at most 64 KB, or the send uses its fallback. A rule's template is at most 4096 bytes, and a channel's (an email subject, a webhook body, a chat message) at most 8 KB. A template past one of these is refused when it is saved, saying which; a stored one past a limit sends the alert's own message instead
6. Click **Create rule**

A saved rule can be turned off or on from its row, or deleted, which also deletes every alert it has raised. There is no form for editing one: delete it and create it again, or send the change to `PUT /api/v1/alert-rules/:id`.

Rules are evaluated every 60 seconds, against the operators `>`, `>=`, `<`, `<=`, `==` and `!=`. **Duration** and **Cooldown** are entered in seconds; the form starts at `300` and `3600`. Duration may be `0` to `86400` (24 hours), and up to 30 days for the metrics that count events in a window rather than require a level to persist (failed tasks, say). Cooldown may be `0` to `604800` (7 days). A check that finds no samples in the window, for a node or guest that reports nothing, leaves the rule's alert as it is: it neither fires nor resolves.

### Notification Channels

These are Nexara's own alert channels. The messages Proxmox VE itself sends (backups, replication, system) go through its own notification targets, under a cluster's **Configure**, **Notifications** ([Proxmox VE's notification targets](#pools-replication-and-cluster-options)).

1. Open the **Channels** tab, which lists the saved channels
2. Click **Add channel** at the top of the page
3. Select channel type and configure:

| Type | Configuration |
|------|--------------|
| **Email (SMTP)** | Host, port, username, password, from/to addresses, **Use STARTTLS** (turning it off is accepted only for a loopback address), optional subject template |
| **Slack** | Webhook URL, channel, username |
| **Discord** | Webhook URL, username |
| **Microsoft Teams** | Webhook URL |
| **Telegram** | Bot token, chat ID |
| **Generic webhook** | URL, method (POST/PUT/PATCH), custom headers, optional body template |
| **PagerDuty** | Integration or routing key. Its severity mapping can be set only through the API |

4. Click **Create**
5. Click **Test** on the channel's row to send a test notification. A failed test says what kind of failure it was beside the channel — could not connect, timed out, TLS failed (certificate not trusted, or not valid for this host), HTTP status or SMTP code — and nothing the target said. The server log has the detail, with any password, token, webhook URL or header value the channel holds cut out

A channel whose Slack, Discord, Teams or generic webhook URL, or SMTP host with **Use STARTTLS** on, resolves to a private network address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, carrier-grade NAT `100.64.0.0/10`, IPv6 `fc00::/7`, the deprecated site-local `fec0::/10` and the local-use NAT64 prefix `64:ff9b:1::/48`; an address in the well-known NAT64 prefix `64:ff9b::/96`, the local-use one's /96 form, or an IPv4-compatible or IPv4-translated one counts as the IPv4 address it carries) asks you to confirm it when you create it: **Continue with private address** stores the confirmation on that channel, and the audit log records it. A channel saved before v1.18.0 whose target is in carrier-grade NAT, which v1.17.2 took for public, keeps sending to it without the confirmation until its settings or type change. Every send checks the address again, against what the name resolves to then, so a public name that later resolves to a private address is refused on a channel that was not confirmed. A loopback, link-local (the cloud metadata address `169.254.169.254` among them), unspecified, multicast, broadcast, reserved or cloud metadata (`fd00:ec2::254`, `fd20:ce::254`, Alibaba Cloud's `100.100.100.200` inside carrier-grade NAT, Azure's `168.63.129.16`, Oracle Cloud's `192.0.0.192` and AWS's container credential endpoints `169.254.170.2`, `169.254.170.23` and `fd00:ec2::23`) address, or one written with an IPv6 zone (`%`), is refused for every channel, confirmed or not, and redirects are never followed. Changing a channel's type through the API without new settings drops its confirmation. With **Use STARTTLS** off, an SMTP host must resolve to loopback, as before. Report email sent through a confirmed email channel and rolling update notifications follow the channel's confirmation too.

A channel's **Edit** changes its name and **Enabled** only: its settings are stored encrypted and never shown again. To change them, send a new `config` to `PUT /api/v1/notification-channels/:id`, which replaces them all. Deleting a channel and creating it again gives it a new id: every alert rule step that named the old one silently sends nothing, with no dead-letter entry, and the channel drops out of CVE notifications and report schedules.

A template is Go `text/template` text with only Go's built-in functions. It reads these fields of the notification; names are case-sensitive:

| Field | Meaning |
|-------|---------|
| `.RuleName`, `.RuleID` | The rule's name and id |
| `.AlertID` | The alert's id, the same on its firing, escalated and resolved notifications |
| `.Severity` | `info`, `warning` or `critical` |
| `.State` | `firing`, `escalated` or `resolved` |
| `.Metric`, `.Operator`, `.Threshold` | The rule's condition |
| `.CurrentValue` | The reading that fired the alert, or the latest one for a resolution |
| `.ResourceName` | The node, guest or other resource judged; `.NodeName` holds the same text |
| `.ClusterID` | The rule's cluster id, empty for a global rule |
| `.Message` | The alert's one-line message; in a channel's template, the rule's rendered message template when it has one |
| `.FiredAt` | The time this notification was built, RFC 3339 in UTC, not when the alert first fired |
| `.EscalationLevel` | The step index, `0` for step 1 |

Where a channel's template goes: an email's **subject template** replaces the subject (the default is `[SEVERITY] rule on resource`), and the email body cannot be templated. A webhook's body template replaces the whole body. The chat channels' `message_template`, which only the API sets, replaces the message text on Slack, Teams and Telegram, and on Discord is sent as the plain text above the embed, which is not templated. PagerDuty has no channel template.

A template is checked when it is saved only for its length, `range`, `template` and `block`. One that does not parse is stored, and so is one with a misspelled field such as `{{.Rulename}}`; either fails when it is sent. A rule's template that fails sends the alert's own message. An email subject or a chat message that fails sends the built-in text (Discord sends empty text). A webhook body that fails makes the send fail, so it is retried and then lands in the dead-letter queue. Values are inserted as they are, without escaping, so a name containing a quote breaks a JSON body.

Each alert is one PagerDuty incident: its firing, escalation and resolution share the alert's id (`alert_id` in a webhook's payload) as the dedup key. The resolution goes only to the escalation step the alert had reached, so the incident closes when that step is the PagerDuty channel. A manual **Resolve** sends the same resolution, to the same step.

The generic webhook sends the method set on the channel, `POST` by default (`PUT` and `PATCH` are the others), with `Content-Type: application/json` plus the channel's custom headers, which can override it. With no body template the body is the notification as JSON, with the keys `alert_id` (left out when empty), `rule_name`, `rule_id`, `severity`, `state`, `metric`, `operator`, `threshold`, `current_value`, `resource_name`, `node_name`, `cluster_id`, `message`, `fired_at`, `escalation_level`, `dedup_key` (CVE and portal notices only) and `guest_kind` (portal notices only: `vm` or `container`). The request times out after 10 seconds; a `timeout_seconds` of 1 to 30 in the channel's `config`, which only the API sets, changes that. Any response status of 300 or above is a failure, and redirects are not followed.

### Escalation Chains

The escalation chain is an ordered list of steps, each naming **one** notification channel and a **delay in minutes**. It is the rule's entire notification path — there is no separate "channels" field.

1. **Step 1** — dispatched the moment the alert fires. Its delay is ignored
2. **Step 2 and later** — dispatched once the alert has been firing for that step's delay, counted **from when the alert fired** (not from the previous step). Give step 2 `15` and step 3 `60` and they land 15 and 60 minutes after the fire, respectively

Escalation only advances while the alert is still firing **and** unacknowledged, and while its rule is still enabled on the same metric — acknowledging the alert, turning the rule off or changing its metric stops the chain where it is. Resolution notifications go to whichever step the alert had reached. An alert whose condition clears before the rule's duration is up never fired, so it is dropped without a notification.

The chain moves one step per evaluation, so when several delays have already passed, say after Nexara was stopped for a while, its steps notify one minute apart rather than together.

### Maintenance Windows

Maintenance windows suppress alert evaluation for a cluster (or a single node in it), or for one UPS, during a planned outage. A **UPS's windows** are on its detail page, in the Overview's **Maintenance windows** panel: open one for a battery swap, say, and the UPS drops out of the global UPS rules while the rules naming it hold (see UPS Alerts). They need `view:ups` with `view:maintenance_window` to see them and with `manage:maintenance_window` to change them, all held install-wide (a cluster's `maintenance_window` grant does not show the panel), and each change is in the UPS's History. A cluster's windows are **API-only** — there is no page for them yet:

```bash
curl -X POST https://nexara.example.com/api/v1/clusters/$CLUSTER_ID/maintenance-windows \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"description":"PVE 9.2 upgrade","starts_at":"2026-09-01T22:00:00Z","ends_at":"2026-09-02T04:00:00Z"}'
```

- **description** — free text shown in the window list
- **starts_at** / **ends_at** — RFC 3339 timestamps; the end must be after the start
- **node_id** (optional) — scope the window to one node instead of the whole cluster

While a cluster-wide window is active, the alert engine skips every rule in that cluster. A node-scoped window is narrower but not rule-scoped: it skips node rules bound to that node, and it skips the per-node evaluation of cluster-wide rules for that node while the rest of the cluster keeps alarming. VM-scoped rules are suppressed only by a cluster-wide window.

Windows do not repeat — create one per outage. Managing them needs `manage:maintenance_window`; listing them needs `view:maintenance_window`.

A window pauses the evaluation of rules and nothing else. An alert already firing stays firing, even if its condition clears during the window, and is resolved at the first check after the window ends. It also keeps escalating on schedule, because escalation is not part of rule evaluation. A pending alert is not dropped meanwhile, and its pending time keeps counting.

### Managing Alerts

From the **Alert history** tab:
- **Acknowledge** — mark a firing alert as seen. It sends no notification and stops escalation. While its condition holds the rule raises no new alert, and once the condition clears the alert resolves on its own and sends its resolution notification. A rule keeps one alert at a time (a cluster rule judged node by node, one per node), so acknowledging the alert of a rule that judges every UPS, or a cluster's tasks or Veeam jobs, quiets that rule for all of them: give a UPS a rule of its own to hear about it separately
- **Resolve** — mark an alert as resolved. It sends the resolution notification an automatic resolve sends, to the escalation step the alert reached
- Filter by state and severity. The tab lists the newest 50 alerts; `GET /api/v1/alerts` also takes a cluster, a limit and an offset

### Failed Notifications (Dead-letter Queue)

An alert rule's notification that cannot be delivered is not lost. Each dispatch goes through three layers — a per-channel rate limiter, three retry attempts with backoff, and finally the dead-letter queue — so a dead Slack endpoint or a flapping rule leaves a durable record instead of silence.

This covers alert rules, CVE notices and [portal notices](#turning-it-on). A step whose channel has been disabled or deleted is logged and leaves no entry, and rolling update and report notifications are sent once: a failure there is in the server log and nowhere else.

The **Dead-letter queue** tab appears on the Alerts page for anyone holding `view:notification_dlq`, with a badge counting open entries. Each row carries the channel, the alert it belonged to, the failure reason (its kind, as a failed **Test** gives it; the server log has the detail), and a state, as below. A CVE notice's entry shows the CVEs it listed only to a holder of `view:cve_scan` on its cluster. A [portal notice](#turning-it-on)'s entry shows its content only to a holder of `manage:portal` who may view that kind of guest there. **Retry** takes the same right as reading the entry.

| State | Meaning |
|-------|---------|
| **Failed** | All retries exhausted |
| **Rate-limited** | Dropped by the per-channel token bucket rather than flooding the endpoint |
| **Retrying** | A replay is in flight |
| **Resolved** | A replay succeeded |
| **Dismissed** | Acknowledged and set aside without replaying |

Per row: **Retry** re-dispatches it, **Dismiss** files it away, and **Delete** removes it permanently. Managing entries needs `manage:notification_dlq`.

The rate limiter allows each channel a burst of 10 notifications and then refills one every 15 seconds, 4 a minute. A notification over the limit is not sent: it becomes a **Rate-limited** entry, which nothing retries by itself. A send is tried three times, waiting 1 second after the first failure and 4 seconds after the second. **Retry** runs the same three attempts, skips the rate limiter, and sends the original notification with its `fired_at` set to the replay time. A failed replay leaves the entry **Failed**, with the attempts added to its count, and a **Resolved** or **Dismissed** entry cannot be retried. An entry another replay is sending is not sent twice: **Retry** answers that it is already being retried, until that replay ends or, if Nexara stopped mid-replay, for 5 minutes. **Retry** also needs `manage:notification_channel`, since a replay sends through the channel, and `manage:notification_dlq` on the entry's cluster when it names one.

---

## CVE Scanning

Open **Security** in the navigation rail. Scanning is on its **Vulnerability scanning** tab.

### How It Works

1. Nexara reads each node's **pending updates** from Proxmox. A package with no update pending is not checked, so a score of 100 means no known CVE among the pending upgrades, not that nothing installed has one
2. Each pending package is checked against the Debian Security Tracker, and its changelog, which Proxmox serves, is searched for CVE IDs the tracker does not list. The tracker files CVEs under source packages, so a package from Debian is looked up under its source, which the tracker's own package list gives, or failing that the package's changelog (`libssl3` under `openssl`). A Proxmox-built package is looked up under its own name, and Debian's kernel source is skipped, since a Proxmox node runs Proxmox's kernel. A Debian update is a security update when its changelog shows an upload to Debian's security archive (`bookworm-security`, `trixie-security`) newer than the installed version: Proxmox's update list cannot say, since it names that archive `Debian` like the main one. A security update of a package the tracker does not list appears as `UNKNOWN-<package>`, and every security update appears as `SEC-<package>` when the tracker cannot be reached
3. Results are aggregated into a security posture score per cluster

### Manual Scan

1. With more than one cluster, pick the cluster in the switch at the top of the page
2. Click **Scan now**
3. Results appear when the scan completes (typically 30-60 seconds)

### Automated Scanning

Each cluster is scanned automatically on its own interval — **every 24 hours** unless you change it. The scheduler checks every minute which clusters are due, so a scan starts within a minute of its interval, counted from the start of the cluster's last scan, a manual one included.

1. Go to the **Scanning** section at the foot of the **Vulnerability scanning** tab
2. Turn **Automatic scans** on or off, and pick a **Scan interval** — every hour, every 6, 12, 24 or 48 hours, or weekly
3. Changes save immediately

### Security Posture

The **Posture** panel shows:
- **Posture score** — overall security rating (0-100), with **Nodes scanned**, which says how many of them the scan read only in part or failed on; the summary under the page's title gives the vulnerabilities found
- **Critical**, **High**, **Medium**, **Low** and, when there are any, **Unknown** — vulnerability counts by severity

Below it, **What to do** counts the latest scan's CVEs by SSVC band: **Act** and **Attend**, the bands described under [CVE Notifications](#cve-notifications), then **Track\*** and **Track**.

### How Severity Is Decided

Nexara does not take the Debian tracker's rating at face value. Each CVE gets a 0–10 **risk score** combining three signals:

- **CVSS base** — the Debian Security Tracker publishes no CVSS score, so Nexara substitutes the midpoint of the urgency band it *did* publish (critical → 9.5, high → 7.5, medium → 5.0, low → 2.5)
- **EPSS** — FIRST's empirical probability of exploitation in the next 30 days
- **KEV** — CISA's binary "actively exploited in the wild" flag, refreshed hourly

A CVE on the KEV list is floored into the **critical** bucket regardless of its CVSS, because "actively exploited right now" outranks any paper score. A top-decile EPSS (≥ 0.9) is floored into **high**. Everything else grades by severity × probability, so a CVSS-9 with no public exploit lands low rather than screaming.

The counts on the **Posture** panel are these derived buckets — which is why a CVE's severity here can differ from the Debian tracker's. The tracker rates the flaw; Nexara rates your exposure.

The score is the CVSS base times a likelihood, capped at 10, then raised to a floor when the CVE is on the KEV list or its EPSS is high:

- **Likelihood** — the greatest of the CVE's EPSS, `0.9` when it is on the KEV list, and `0.05`. A CVE with no EPSS value, or one FIRST does not know, has a likelihood of `0.05`
- **KEV floor** — a CVE on the KEV list scores at least 7.5
- **EPSS floor** — a CVE with an EPSS of 0.9 or more scores at least 5.0

The score sets the severity bucket the **Posture** panel counts:

| Risk score | Severity |
|------------|----------|
| 7.5 or more | Critical |
| 5.0 to below 7.5 | High |
| 2.5 to below 5.0 | Medium |
| 0.1 to below 2.5 | Low |
| below 0.1 | Unknown |

A CVE whose Debian urgency is not critical, high, medium or low takes a CVSS base of 1.0, so it scores 0.05 and lands in **Unknown** unless its EPSS is 0.1 or more or it is on the KEV list. Without an EPSS value even a critical urgency scores 0.475 at most (9.5 × 0.05) and is **Low**: a CVE reaches **Medium** only once its EPSS is high enough (about 0.26 for a critical urgency, 0.33 for high, 0.5 for medium).

**Review**, on the **Posture** panel's line of actively exploited vulnerabilities, opens a per-CVE list: each CVE ID links to its NIST NVD page, and the **KEV** chip beside it links to CISA's KEV catalog entry with the required action and due date.

### How the Posture Score Is Calculated

The **Posture score** starts at 100 and loses points for each severity bucket in the latest completed scan: the bucket's weight times log2 of its CVE count plus one.

| Bucket | Weight | Most it can take off |
|--------|--------|----------------------|
| Critical | 25 | no limit |
| High | 12 | no limit |
| Medium | 5 | 22 |
| Low | 2 | 20 |
| Unknown | 2 | 20 |

One critical CVE takes off 25 points and three take off 50; 100 low CVEs take off about 13. The score is never below 0 or above 100. A single critical weighs more than any pile of lows, since the lower buckets are capped. The cluster's score is worked out from the CVE counts added up over all its scanned nodes, not averaged from the nodes' scores. Until a cluster has a completed scan, the panel reads 100 with no findings.

The score is coloured plain at 90 or more, amber from 70 to below 90, and red below 70.

### CVE Notifications

The notification rows of the **Scanning** section wire scan results into the same notification channels alerts use. Turn on **Enable notifications**, then pick the SSVC-style bands under **Notify on**:

- **Act** — actively exploited (KEV) or high-likelihood (EPSS ≥ 0.5 with CVSS ≥ 7)
- **Attend** — moderate likelihood (EPSS ≥ 0.1) or critical CVSS

The rule runs top-down and the first match wins, with fixed thresholds that cannot be changed:

1. **Act** — on the KEV list, or EPSS of 0.5 or more with CVSS of 7 or more
2. **Attend** — EPSS of 0.1 or more, or CVSS of 9 or more
3. **Track\*** — CVSS of 7 or more
4. **Track** — everything else

The CVSS here is the one from [How Severity Is Decided](#how-severity-is-decided), the midpoint of Debian's urgency band: 7 or more means a high or critical urgency, and 9 or more a critical one. A CVE with a medium or lower urgency therefore reaches **Attend** or **Act** only through its EPSS or the KEV list.

Tick one or more **Channels** — the same set serves whichever bands you enabled — set **Re-notify after** to bound repeats, and click **Save**. Any change that leaves at least one CVE notifies immediately; there is no all-clear message. The cooldown only gates re-notification while the same set is still present.

A notice lists up to 20 of the CVEs, highest risk first, on every channel type. It is named `CVE: action required on <cluster>` with severity `critical` and, in a webhook, a PagerDuty event or a template, metric `cve_action_required` with the number of CVEs as its value; each message line reads `CVE-ID (package, risk 9.5)`, and a longer list ends with `…and N more`. It goes through the same rate limit, retries and dead-letter queue as an alert's notification. On PagerDuty each set of CVEs is its own incident: a new CVE opens a new incident, and a repeat of the same set after the cooldown joins the incident that set opened.

The [portal's notices to staff](#turning-it-on) go the same way. They are named `Portal: a restore needs you` (metric `portal_restore_attention`) and `Portal: a machine is in review` (metric `portal_machine_review`), both with severity `warning`.

### Reviewing Vulnerabilities

In **Scan history**, expanding a scan shows its **Node results**, and **Findings** in the scan's own row opens that scan's vulnerabilities across its nodes, highest **Score** first: **CVE**, **Action**, **Risk**, **Score**, **EPSS**, **Package**, **Installed**, **Fixed in** and **Description**, filtered by **Actively exploited** and by the severity the **Risk** column shows.

**Fixed in** is the version that fixes the CVE in the node's Debian release, as the tracker gives it, or the pending version when the changelog entries the upgrade brings name the CVE. It reads `-` for a CVE Debian has not fixed in that release, which the pending upgrade does not fix either, and when the node's release could not be read.

A node whose changelogs Proxmox could not serve still reads completed, and its row in **Node results** names the packages: CVEs named only in those changelogs are missing from the result. Nexara's log gives the first reason Proxmox returned.

### How Long Scans Are Kept

Nexara keeps each cluster's 20 newest scans, the number **Scan history** lists, and once an hour deletes older ones with their node results and vulnerabilities. Two kinds of older scan stay, however old: the latest completed scan, which the **Posture** panel reads, so a run of failed scans never sets the panel back to a score of 100 with no findings; and a scan still running. On an hourly schedule the 20 cover less than a day, on the default daily one 20 days. For a longer record, schedule the **Patch status** report, which keeps each scheduled run for 90 days.

### CVE Scan Troubleshooting

**A CVE you expected is missing.** Check these in turn:

- Only packages with a pending update are checked, so a CVE in an installed package with no update waiting is not found
- The tracker lists the CVE as fixed in the node's Debian release at or below the version installed, or as not affected, so the node already has the fix
- The tracker has no entry for the node's release, so the CVE is skipped. The release comes from the node's Proxmox VE version; when it cannot be read, the scan matches against any release with the CVE still open and logs a warning

**The package changelog read.** Proxmox serves a changelog only to a token with `Sys.Modify` on the node, which `PVEAdmin` does not hold (see [API Token Requirements](#api-token-requirements)). Without it Nexara still scans, from the tracker alone. The scan stays **completed**, and the node's row in **Node results** reads `Changelog unavailable for N of M packages` and names up to five. CVEs only a changelog names, such as a Proxmox kernel's, are then missing, and a package is matched to the tracker under its own name instead of its source's.

**Outbound access.** The Nexara server needs HTTPS to `security-tracker.debian.org` (the CVE data and the package-to-source list), `api.first.org` (EPSS) and `www.cisa.gov` (KEV), as well as to the Proxmox API. Without the tracker every security update shows as `SEC-<package>` and the CVEs only the tracker names are missing: the node's row in **Node results** reads `The Debian Security Tracker could not be read`, and the reason is in Nexara's log. A copy up to 48 hours old is used first, without a message. A failed EPSS or KEV lookup leaves a CVE without that signal rather than failing the scan, so its score is lower than it should be.

**A scan stuck running.** A scan that is still running or pending two hours after it started is marked **failed** with the message `scan abandoned (interrupted by restart or stuck >2h)`. The scheduler's minute check does this, after which a new scan can start.

**Who can see and run scans.** `view:cve_scan` shows the results and `manage:cve_scan` starts a scan and changes the schedule and notifications. Admin holds both; Operator and Viewer hold `view:cve_scan` only.

---

## Rolling Updates

Open **Security** in the navigation rail, then its **Rolling updates** tab.

### Prerequisites

1. **SSH credentials** — required for automated upgrades, and set in the **SSH access** section of this same tab for the selected cluster (`manage:ssh_credentials`)
   - Click **Configure SSH** and enter the username, port and **Sign in with**: **Password** (the default) or **SSH key**
   - Saving opens **Pin SSH host keys**, which pins each node's host key; **Pin all node host keys** opens it again, for a node added since. An automated job is refused at creation while a node it names has no pinned host key or no known IP address. When a node's turn comes, the job checks those again and then logs in to the node as the upgrade will, before it drains it. A wrong password or key, a changed host key, an sshd that does not answer, or an SSH user that is not root fails the node with nothing moved
   - The SSH user must be root: the automated upgrade runs `apt-get` without `sudo`
   - **Test connection** tests one node you choose, with **Trust and pin** for its key. A login that works but is not root passes with a warning: sensor readings work without root, automated upgrades do not
   - When a node refuses the SSH login, Nexara stops trying it for 10 minutes for everything that reads a node over SSH (hardware temperatures, the memory layout, maintenance mode), so an open page does not add a failed login to the node's auth log every minute and trip its lockout. Those reads say the node refused the login. Saving new credentials, or a **Test connection** that logs in to that node, ends the pause at once

### Creating an Update Job

1. Click **New rolling update**. The job is for the cluster chosen at the top of the page, which the wizard names under each step's title; the page keeps that choice in its address
2. Work through the wizard's three steps — **Select nodes**, **HA constraint check**, **Configure update**:
   - **Nodes** — select which nodes to update (or all)
   - **Parallelism (max nodes updated at once)** — default 1, set on the **Select nodes** step because the pre-flight that follows checks capacity for that many nodes drained at once
   - **Allow local disk migration** — on by default, as in Proxmox's bulk migrate: a running VM's local disks move with it when its node is drained and when it moves back. Off, Proxmox refuses to move such a VM unless HA manages it (not while HA is disarmed in ignore mode), which fails its node, and the pre-flight lists each one. Set on the **Select nodes** step for that reason
   - **Conflict policy** — offered on the **HA constraint check** step when the pre-flight finds conflicts: **Warn and proceed** (continue despite the findings) or **Strict (fail on violation)**. With **Strict** selected you cannot move on to the configure step while the pre-flight report contains errors; with **Warn and proceed**, errors are listed first, under a count of them, and you move on only after ticking **Start anyway, knowing the problems above**. A guest whose anti-affinity rule leaves no node without a partner (for example one guest per node) is such an error, and a node that already hosts a partner is a warning
   - **Reboot after update** — on means always reboot. Off, a node is rebooted only when a reboot is owed: its upgrade installs a kernel (a `proxmox-kernel-*`, `pve-kernel-*` or `linux-image-*` package, or `proxmox-default-kernel`, among the node's pending updates when its turn came), or, for an automated upgrade, the node has `/var/run/reboot-required` afterwards. A manual upgrade is judged by the same pending list when you click **Confirm upgrade**. An automated upgrade never counts a kernel package it holds back, and while it holds any kernel package it does not count a newly installed kernel either, so excluding the series package and `proxmox-default-kernel` keeps the node from being rebooted for a kernel it did not install. An in-place job never reboots unless you asked for it; it marks the node **Reboot required** instead
   - **Auto-restore guests** — migrate drained guests back after the node returns healthy
   - **Wait for Ceph** and **Hold noout** — offered only when the pre-flight finds that the cluster runs Ceph, both on by default; see **Ceph Clusters** below
   - **Automated upgrade (SSH)** — run `apt dist-upgrade` over SSH. On by default, and off and disabled while the cluster has no SSH credentials. `manage:rolling_update` is enough to see whether it has them, so a built-in Operator sees the switch as an administrator does. If the page cannot check, the switch is on and can be turned off, and the create is refused with *Auto upgrade requires SSH credentials to be configured for this cluster* if it has none. Each node's host key must be pinned: the create names any node without one, and before draining a node the job logs in to it as root, so a node the upgrade could not run on fails with nothing moved (see **Prerequisites**). With it off, the job pauses at each node in the **Awaiting upgrade** step until you click **Confirm upgrade**
   - **Package excludes** — packages the automated upgrade holds back, as exact names separated by commas; wildcards are refused. Each one installed on the node is put on hold with `apt-mark hold` for the upgrade and released after it, whether the upgrade worked or not, and a package already on hold before the job stays on hold. A held package keeps back any update that needs a newer version of it, and a node with nothing else pending is skipped rather than drained. To keep a node on its kernel, name both its kernel series package, such as `proxmox-kernel-6.17`, which brings each new build of that series, and `proxmox-default-kernel`, which moves the node to a newer series (`dpkg -l 'proxmox-kernel*'` on the node lists them). A manual upgrade ignores the list. The job's page marks a held-back package **Held back** in a node's package list and leaves it out of the count. An upgrade cut off between the hold and the release (Nexara restarted, the SSH session died) leaves its holds on, listed in `/var/lib/nexara-rolling-update-holds` on the node, and the node's next automated upgrade releases them before it starts
   - **Notify on completion/failure** — an existing notification channel to message when the job ends
   - **Start immediately** — begin right after creation instead of leaving the job idle. While it is on, the step says what starting the job does, in the words of the **Start** confirmation, since **Create and start** does not show that dialog
3. Click **Create and start**, which opens the job's page once the job has started, or **Create job** with **Start immediately** off

A cluster has one active job at a time, and any failed node fails the job; a node whose automated upgrade finishes after that is left upgraded and is not rebooted. A failed job is created again rather than resumed. A job waiting to be started counts as the active one, so a job not started within 24 hours of being created is cancelled automatically, with *Never started* as its reason.

### Update Pipeline

Each node goes through these steps:

1. **Draining** — migrates guests off the node (a job that drains needs `execute:vm` and `execute:container` as well as `manage:rolling_update`, to create, start or resume it or to confirm a manual upgrade, as an Evacuate does; an in-place job needs only the latter): VMs live, containers by restart. A guest with a PCI or USB device cannot migrate, so it is shut down where it is and started again afterwards. Each guest goes only to a node with free memory for what it holds now, after the node's reserve (the larger of 5% and 2 GiB); Proxmox counts ZFS ARC as used. When no node has room the node fails rather than overload one, and the pre-flight's capacity check counts memory the same way. A guest still on its node after its migration (an HA migration that failed or has not started) fails the node too. A node at Proxmox VE 9.2.33 or later is never drained onto an older one, which would refuse a guest with an identity, and the pre-flight names a node this leaves with no target; in the usual order, an older node drained onto upgraded ones, nothing is refused
2. **Awaiting upgrade** — manual mode only; the job holds here until you click **Confirm upgrade** for that node
3. **Upgrading** — applies package updates (manual or automated)
4. **Rebooting** — reboots the node when **Reboot after update** is on or a reboot is owed (see above)
5. **Health check** — waits for the node to come back online (its API answers with an uptime that started after the reboot); on a Ceph cluster with **Wait for Ceph** on, also for Ceph to be clean (see **Ceph Clusters**)
6. **Restoring** — migrates VMs back to the node. A guest now on a node at 9.2.33 or later stays there if this node's upgrade left it older

> **Native CRS:** if the cluster runs Proxmox VE 9.2's native CRS dynamic balancer with auto-rebalance enabled, Nexara pauses `ha-auto-rebalance` for the duration of the job — so the balancer can't move guests back onto a node being drained — and restores it when the job finishes or fails.

What the job changes outside itself is audited under the object it changed, as the system user with the job's id: the DRS pause and its release under DRS, the native CRS pause and its restore under the cluster options, each HA rule it disables and re-enables, each node reboot it orders under the node, and Ceph's `noout` flag, set and cleared, under the cluster's Ceph OSDs (*OSD flag set*, *OSD flag cleared*). Each appears in that object's **History**.

### Ceph Clusters

On a hyperconverged Ceph cluster a node that reboots takes its OSDs down with it, and a second node down before the first one's OSDs are back can leave placement groups with fewer copies than their pool's `min_size`, which stops I/O to every guest disk in them. Two job options, both on by default, keep a rolling update from doing that. Whether the cluster runs Ceph is what Proxmox answers for its Ceph status, read when the job is created (and on the job's first tick, if that read failed); a cluster without Ceph is read once and never again, and neither option does anything there. Proxmox answers the cluster's Ceph status from the node behind the API address, so when that node has no Ceph of its own (a compute-only member) Nexara asks each member in turn and reads the status from one that runs Ceph; the cluster counts as having no Ceph only when every member says so, and a member that cannot be asked leaves the question open, so the job waits. The Ceph tab reads its status the same way. The answer is kept for the job's life: a cluster that gains Ceph during a job is not waited for, and one that loses it makes the job wait until the time limit pauses it.

- **Wait for Ceph** (`ceph_wait`) — a node is taken down (drained, or upgraded in place) only once Ceph is clean, the first node included, so a job does not begin on a degraded cluster. After its upgrade, and its reboot when there is one, the node stays in **Health check** until Ceph is clean again; only then are its guests moved back and the node completed, and only then does the next node start. *Clean* means every placement group is `active` and `clean` (scrubbing does not count against it), and as many OSDs are up as were up when the node started; an OSD that was already down before is not waited for. Each gate waits for two clean readings about 15 seconds apart (one check apart), with nothing else between them: while Ceph's manager fails over, its placement-group map can read clean for a few seconds on stale data, so one clean reading is not enough, and the job view says *Ceph reads clean; confirming on the next check* meanwhile. Ceph's health status is not the test: `noout` itself raises a warning, and an unrelated warning does not hold the job. A status that cannot be read counts as not clean. While a node waits, its row says *Waiting for Ceph* and the job's page says why: how many placement groups are not clean, and how many OSDs are up of how many expected. A wait longer than 30 minutes (time paused does not count) **pauses** the job rather than failing it, with the reason on the job's page and in the notification; **Resume** checks Ceph again and waits up to 30 more minutes. Off, the job does not look at Ceph before taking a node down or calling it healthy, and moves on as soon as the node answers again
- **Hold noout** (`ceph_noout`) — Ceph's `noout` flag is set as the job is about to take its first node down and cleared when the job ends, whether it completes, fails or is cancelled; it stays set while the job is paused. With it, a rebooting node's OSDs are not marked out, so Ceph does not start copying their data elsewhere only to copy it back. A `noout` already set when the job looks is left as it is and never cleared by the job. Ceph has no compare-and-set for its flags, so a `noout` an operator sets in the instant between the job's look and its own set is recorded as the job's and cleared when the job ends; the audit row of that change names the job. If the flag cannot be set the job goes on without it, logs and audits that, and the job's page says *noout not held* and why; the next node's start tries again. Proxmox sets Ceph flags only through the node behind the cluster's API address (there is no flags route per node), so on a cluster whose API node has no Ceph the job cannot hold `noout` and says so. A `noout` the job set and could not clear at the end stays recorded, the job's page says *noout still set, being cleared* with the reason, and the cleanup keeps trying in the background (every 2 minutes for the first five tries, then every 10 minutes for five more, then hourly) until it is cleared; a new rolling update on the cluster is refused until then. Deleting the cluster meanwhile ends the cleanup, and whatever the job still holds (`noout`, the native CRS pause, HA rules it disabled, guests it shut down for the drain) stays on the Proxmox cluster, as the delete's audit row says: release it in Proxmox. The job sets it with the cluster's API token under `manage:rolling_update`, as it pauses DRS and CRS; Proxmox needs `Sys.Modify` on `/` for the token to set it. Off, nothing is set: a rebooting node's OSDs are marked out after Ceph's `mon_osd_down_out_interval` (10 minutes by default) and their data is copied to other OSDs while the node is away
- **Parallelism** — with **Wait for Ceph** on, the nodes are taken one at a time whatever the parallelism: Ceph is still clean while a node drains, so a second node started then would reboot with the first. The pre-flight says so when parallelism is above 1, and warns that with **Wait for Ceph** off *taking more than one node down at a time can leave placement groups without enough copies*

The pre-flight's **HA constraint check** step shows a warning, never an error, when Ceph is not clean or could not be read, and does not say *Safe to proceed* while it is not. It shows the placement-group and OSD counts to anyone who may view rolling updates, without `view:ceph`.

Proxmox answers its Ceph status only to a token with `Sys.Audit` or `Datastore.Audit` on `/`. Without either, a cluster without Ceph cannot be told from one Nexara could not ask, so with **Wait for Ceph** on its jobs wait, and pause every 30 minutes saying Ceph could not be read.

### Updating a Single Node In Place

A node's own **Updates** tab lists its pending packages and offers **Update this node**. This is the same job machinery — same SSH path, same progress view — with the drain turned off: the node is upgraded where it stands and its guests keep running.

Use it when draining is not what you want:

- **A single-node cluster.** The drain migrates guests to another online node, so with no other node it fails with *no available target nodes for migration*. In-place is the only form of update job such a cluster can run.
- **A package update with no reboot.** `apt` on a PVE node does not require the guests to be elsewhere, so draining a whole node to install userland updates is work for nothing.

What it does differently from a cluster-wide rolling update:

| | Rolling update | Update this node |
| --- | --- | --- |
| Guests | Migrated off, then back | Stay running on the node |
| Other nodes | Needed as migration targets | Not involved |
| HA rules | Temporarily disabled so guests can move | Untouched |
| Pre-flight HA/capacity checks | Run | Skipped — nothing migrates |
| Reboot | Taken once the node is empty | Only if you asked for one *and* no guests are running |

DRS and native CRS are paused for the cluster in both cases, and restored when the job ends.

**Reboots are never taken under running guests.** If the upgrade needs one — it installed a kernel, or left `/var/run/reboot-required` behind — the node finishes as **Reboot required** instead of **Completed**, the completion notification names it, and you schedule the reboot yourself. The same applies when Nexara cannot confirm what is running on the node: it defers rather than guessing.

The cluster-wide wizard does not offer this mode; it is reached from the node page.

### Managing Jobs

**View** opens a job's page. Its address names the job's cluster as well, so a reload or a pasted link opens the same job; an older link, which names no cluster, opens the job if it is on the first cluster and that cluster's jobs list otherwise.

- **Start** — begin the rolling update. It asks first, naming how many nodes the job updates and what happens to each in turn, and once the job has started opens its page
- **Pause** — nothing advances and no new node is started until you resume; there is no "stop after this node". Work already under way runs to its own end and the node then waits: a drain or a restore stops after the guest it is moving, an automated upgrade already running finishes but its node is not rebooted, and a reboot already sent goes ahead. A drain that ends during the pause moves its node on to **Upgrading** (or **Awaiting upgrade**), where nothing runs until you resume. The pause of DRS and CRS, any HA rules disabled for the job, and Ceph's `noout` flag when the job set it, stay in force meanwhile. A job that waited too long for Ceph pauses itself the same way (see **Ceph Clusters**). The job's page says this while the job is paused. Resume carries each node on from where it stopped: a stopped drain or restore at once, and an upgrade that finished during the pause once its last sign of life is 3 minutes old, when the upgrade is run again (it installs nothing) and goes on to the reboot. Resuming restarts the timeouts of the nodes in flight (1 hour in **Draining**, 60 minutes in **Upgrading**, 10 minutes in **Rebooting**, 30 minutes in **Restoring**), so the time spent paused does not count against them
- **Resume** — continue a paused job
- **Cancel** — abort the job, after a confirmation that says what it leaves behind, and release what it holds (DRS, CRS, HA rules, and `noout` when the job set it). Nodes already updated stay updated and guests already migrated are not moved back; a drain or a restore under way stops after the guest it is moving, an upgrade already running finishes without the reboot, and a node waiting for **Confirm upgrade** stays there. A cancelled job cannot be resumed or started again
- **Skip** — skip a node that has not started yet; a node already under way cannot be skipped
- **Confirm upgrade** — in manual mode, confirm that you've completed the upgrade on a node; with **Reboot after update** on, or a kernel among the node's pending updates, this reboots it (an in-place job marks it **Reboot required** instead), even when you rebooted it yourself already. Only a running job's node can be confirmed: resume a paused job first, and a node a failed or cancelled job left in **Awaiting upgrade** stays there

### HA-Aware Scheduling

Before starting, the pre-flight check analyzes:
- Proxmox HA groups and rules
- DRS affinity/anti-affinity rules
- Available capacity on remaining nodes

What it reports, by severity. With **Warn and proceed** every finding, errors included, is shown and the job can still be created; only **Strict (fail on violation)** refuses a job when an error is found, with a `409`.

| Finding | Severity |
| --- | --- |
| A guest in a restricted HA group, or under a Proxmox HA node-affinity rule, has no allowed target node | Error |
| A guest under a Proxmox HA anti-affinity rule has a partner on every target node | Error |
| No target node is left to drain onto (none online, or all refused for the Proxmox VE 9.2.33 identity reason) | Error |
| A guest's memory does not fit in free memory on any single remaining node, or a group of nodes drained at once needs more memory than all the remaining nodes have free | Error |
| The HA or capacity check could not run | Error |
| A guest under a Proxmox HA anti-affinity rule has a partner on some, but not all, target nodes | Warning |
| A Nexara DRS anti-affinity or pin rule cannot be met | Warning |
| A VM with PCI or USB passthrough, which is shut down and started again instead of migrated | Warning |
| A VM with local disks, while **Allow local disk migration** is off | Warning |

The capacity check reads running and paused VMs and running containers by their configured maximum memory, not what they use now. It counts 2 GiB per remaining node as reserved for the system, and it takes **Parallelism** nodes at a time: the guests of one group of nodes must fit in what the other nodes have free. Passthrough VMs are left out, since they are not migrated. Only memory is checked, not CPU. A job may name at most 64 nodes.

---

## Scheduled Tasks

Scheduled tasks run on cron expressions and are attached to a single guest. They need `view:schedule` and `manage:schedule`. A schedule can be deleted but not edited from this tab.

### Creating a Schedule

1. Open a VM or container's detail page
2. Go to the **Schedules** tab
3. Click **Add schedule**
4. Configure:
   - **Action** — **Snapshot** or **Reboot**
   - **Cron expression** — minute hour day month weekday (e.g. `0 2 * * *` = daily at 2 AM)
   - **Snapshot name prefix (optional)** (snapshot actions only) — each run takes a new
     snapshot named `<prefix>-YYYYMMDD-HHMMSS` from the date and time of the run, for example
     `nightly-20260926-020000`; leave it empty and the prefix is `auto`. The date and time are
     in UTC. The cron expression itself still runs on the Nexara server's clock, in the server's
     time zone: UTC unless the container is given one (a `TZ` variable added to the `nexara`
     service's `environment:` in `docker-compose.yml`, or a mounted `/etc/localtime`), so on a
     server given another zone a `0 2 * * *` schedule still runs at 2 AM there, and its names
     show that moment in UTC. A prefix starts with a letter, uses only letters, digits, `-` and
     `_`, and is at most 24 characters, which leaves room for the date and time within
     Proxmox's 40-character limit on a snapshot name. Earlier snapshots are kept; nothing
     deletes them.

     Before names became prefixes, a name you typed was used as-is, so such a schedule took
     one snapshot and every later run failed in Proxmox. The failure showed in the task
     history (**Events → Tasks**) as a failed "Scheduled snapshot" task reading
     `snapshot name '…' already used`, and in a `pve_task_failed` alert if you had one. The
     schedule's own status did not show it: it recorded whether a run was sent to Proxmox,
     not how the Proxmox task ended. It now follows the task (see **Status** below). Those
     schedules now run again with no action from you: the old name becomes the prefix, cut
     to its first 24 characters if it is longer, and every run from then on adds a snapshot.

     Before names were in UTC, their date and time came from the server's clock, in the
     server's time zone. On an install that sets a time zone, the time in new names — and
     sometimes the date — therefore moves by the zone's offset from UTC, while every schedule
     keeps firing at the same local times. East of UTC, if a guest's `auto-…` snapshots (from
     schedules with no prefix) are taken again exactly that offset later — every hour, say,
     where the offset is whole hours — runs in the first hours after the upgrade can rarely
     fail `snapshot name '…' already used`: that needs a run's new UTC name to match, to the
     second, a name an earlier run took on local time. Later runs succeed with nothing for you
     to do.
5. Click **Create**

The table lists each schedule with its status, next run, and last run, and a delete button.

**Status** follows each run to the end of the Proxmox task it starts:

- **Pending** — the schedule has not run yet.
- **Running** — a run is being started, or the Proxmox task it started has not finished yet.
- **Success** — the last run's Proxmox task finished successfully. A task that finished with
  warnings counts as a success, as it does in the task history.
- **Failed** — the last run's Proxmox task failed, and the text beneath shows Proxmox's exit
  status, for example `snapshot name '…' already used` or a storage that cannot take
  snapshots; or the run never reached Proxmox, and the text says why.

Proxmox refuses much of what it refuses inside the task, after accepting the request, which is
why a run only reads Success once its task has ended. The collector notices the end on its next
sync of the cluster (every `METRICS_COLLECT_INTERVAL` — 10 seconds in the Docker deployment),
and the scheduler updates the schedule within 15 seconds after that. Some runs go differently:

- **The schedule fires again first.** If a run comes due before the previous run's task has
  finished and been recorded, the new run starts anyway and the status follows it; the older
  run's outcome is then only in the task history (**Events → Tasks**).
- **Proxmox stops reporting on the task** — the node rebooted, or its task log was rotated.
  Nexara gives up on the task after 24 hours. If the schedule has not run again by then — it
  fires less often than daily — it shows **Failed** with "Proxmox never reported how this task
  ended; Nexara stopped following it after 24 hours"; the task may well have succeeded, so check
  the guest. Otherwise its next run has already replaced the status, and the lost task shows
  only in the task history.
- **The cluster cannot be reached.** Nothing is followed until it can be; the status then
  settles as above.
- **The task never reaches the task history** — the scheduler could not record it, and the
  collector did not pick it up either. The schedule shows Running until its next run replaces
  it.

An open **Schedules** tab re-reads the list whenever a task on the cluster starts or ends, and
whenever the scheduler settles a run, so it shows a run once Proxmox has started its task and
how it ended as soon as that is recorded. A run that fails before it reaches Proxmox starts no
task; the tab shows it the next time it re-reads the list. As a fallback, while one of this
guest's enabled schedules shows Running, the tab also re-reads the list every 10 seconds, for up
to 30 minutes after it first showed that run.

A schedule the scheduler had to disable because its cron expression can never fire again shows
a **Disabled** badge, with the reason after the run's own error.

The scheduler evaluates schedules every 60 seconds. Every execution of a scheduled snapshot or reboot is recorded in the task history and the audit log, so scheduled activity is traceable exactly like manual actions.

---

## Tasks & Audit Log

Everything that happens — user-initiated, scheduled, or automated (DRS, rolling updates) — is tracked in two places:

- **Task history** — every Proxmox task (UPID) Nexara dispatches or observes, with live status (running, then completed or failed). Rows expand to show the full details and error output. Tasks started outside Nexara (directly in the Proxmox UI or CLI) are synced in as well and carry a **PVE** badge so you can tell where an action originated.
- **Audit log** — who did what, when, and to which resource, with the full request details in expandable rows. A secret a request sent is never among them. An entry a request made records the client address it came from, as `ip` in its details (`client_ip` where `ip` is a guest's own; behind a proxy it is the proxy's unless `TRUSTED_PROXIES` is set); entries Nexara writes on its own have none. The writes that record the values they sent Proxmox (a guest's configuration) record a password, token or key — under any of the names Proxmox gives one: a cloud-init password, a container's root password or environment, a realm's client key — as `(set)`, or `(cleared)` when sent empty; every other write records what it changed, not a secret; and a URL anywhere in them keeps its scheme, host and path alone, its user name and password, query and fragment each `(set)`. The same holds for the row's syslog copy, the task's description, the task's log and exit status as Nexara shows them, and the alerts and reports that name a task; a failed notification's error names its channel by scheme and host alone.

Failed tasks surface the error message from Proxmox in the UI — failures are never silently swallowed.

**Stopping a task.** While a task runs, its live view, its expanded row on the **Tasks** tab and its expanded row in the Activity panel offer **Stop** to holders of `manage:task`, after a confirmation. `manage:task` stops any task running on the cluster, not only your own: another user's backup, a node's package update or a Ceph task. Proxmox aborts the task where it is, and what it has done is not undone. Proxmox lets Nexara's API token stop only the tasks it started: a task started in Proxmox by another account needs `Sys.Modify` on its node for the token, and Nexara says so when Proxmox refuses. Each stop is in the audit log.

**Downloading a task's log.** Once a task has stopped, the same three places offer **Download**, as Proxmox's task viewer does: the whole log as one file, named as Proxmox names it (`task-<node>-<type>-<start, UTC>.log`). It is the log as Nexara shows it, with the same URLs redacted, and needs `view:task`.

Both live on the **Events** page in the navigation rail: the **Audit log** tab, and a **Tasks** tab for anyone holding `view:task`. Reaching the page at all requires `view:audit`, which every built-in role has — including Viewer, so assume audit rows are readable by any signed-in user.

**Refused requests.** A signed-in account whose request Nexara refuses (`403`: a permission or a portal right it lacks, a route an API key may not use) leaves a `request_refused` entry under that account, with the method, the route and the client address: one an hour for each account or API key, method and route. The access log ([`LOG_LEVEL`](installation.md#configuration-reference)) has every request with its account. A refused read is in the audit log only, since a page may ask for what its viewer cannot see; a refused change shows in the Activity panel too. A call Proxmox refuses Nexara's own token is not one, and a refused console keeps its own entry (`console_open_refused`, `pbs_shell_refused`).

Filter the audit log by cluster, resource type, user, action, source, severity and time range. What you see is scoped to the clusters your roles reach.

An entry about another person names them: *Shared with alice@example.com*, *Portal invite for …*, *Reset 2FA for …*, in the Activity panel, the audit log and every History. Only someone who may view users (`view:user`, which the Operator role lacks) sees the name; to anyone else the entry holds an id. The person who did it is its user, as for any entry.

**A deleted account keeps its name** on what it did: its entries show it as *alice (deleted)* in the audit log, the Activity panel and every History, the user filter still lists it, and the tasks it started stay. Nexara keeps the account's name and email address for that, but not those of an invite nobody accepted. Of an account deleted before Nexara kept them, only the sign-ins and refused requests are named, by email address; its other entries show —.

An entry names its guest as Nexara knew it: a restore to a new VMID records no name and shows the VMID alone, and a VMID that Proxmox reuses before Nexara has seen its guest go (within seconds, or about five minutes with `RESOURCE_SYNC_INTERVAL` at `0`) keeps that guest's record, so the earlier guest's entries that recorded no name show the new guest's.

### HA and migration markers

Proxmox runs some actions as more than one task and lists each of them, and so does Nexara. A marker on the entry says which part of the action it is, in the Activity panel, the audit log and every History:

- **HA request** — a start, stop or migration of an HA-managed guest is asked of the HA manager, and the request is a task of its own under the account that asked. It ends OK as soon as it is queued, whatever becomes of it.
- **HA manager · for _who_** — the task that does the work, which the HA manager runs as `root@pam` a few seconds later. Its outcome is the action's. It names who asked when that entry is in the same list, or the Proxmox account for a request made in Proxmox.
- **Migration target** — a live migration's start of the guest on its target node, also as `root@pam`.

A `root@pam` start, stop or migration with no marker is an action of its own: a guest started at boot, the HA manager recovering one, or a command run on the node.

- An entry gets its marker on the collector's next sync of the cluster (every 30 seconds by default), so it can be listed without one until then. Entries recorded before this release are marked in the background after the upgrade, newest first and a month at a time; a removed cluster's are not.
- If the HA manager retries a failed start, the first attempt is the one marked. A migration's start on the target is marked when it began within 5 seconds of the migration, or before the end Proxmox recorded for it.
- **Events → Tasks** has no markers.

### The Activity Panel

A panel at the bottom of every page. Collapsed, it is one line: **Activity**, how many tasks are running, **All**, **N errors** and **Others** to filter by, and, except on a phone, the task running now with its progress or, with none running, the last entry (*Last: …*). Click the line, or the arrow at its right end, to expand it into a table of recent entries, and again to collapse it; a filter chosen on the collapsed line opens it on that list. Drag the open panel's top edge to resize it. It starts collapsed; whether it is open and its height are remembered per browser, the filter is not.

- **What it lists** — the 50 newest audit entries you may see (`view:audit`), plus up to 50 older entries for tasks still running or finished in the last hour, so a long disk move stays there however many entries come after it. A running task on an offline node is not kept this way.
- **What it leaves out** — background runs that changed nothing, which the audit log still keeps: a scheduled LDAP sync that disabled and re-enabled nobody, or that failed the way the one before it did; a node's daily memory-module read that worked; and a package-list refresh (Proxmox's daily one, or a rolling update's) unless it fails. A read an account was refused is left out too ([Refused requests](#tasks--audit-log)).
- **Order** — tasks Proxmox confirms are running come first in the default newest-first order; a sort you choose replaces that, and applies within what the panel holds.
- **N errors** counts those entries whose Level reads `error`: failed tasks, and errors with no task behind them, such as a TLS fingerprint mismatch or a failed sync. A cluster that is down, or that Nexara reaches through another node because its configured endpoint is unusable, adds one such entry when that starts (a failed sync on its second failed pass in a row, a failover once it has lasted two minutes), another if it turns from one into the other, and an info entry, **Sync restored** or **Cluster endpoint restored**, once it has synced through its own endpoint for two minutes. The error entries count until newer entries push them out of the newest 50.
- **Rows** — click to expand with the task's log (`view:task`); double-click a task for its live view.

### A UPS's History

Every UPS page has a **History** tab: its power events (each at its start, with how long it lasted and what the battery got down to), and what was done to it through Nexara: commands run, settings changed, what it powers added, removed or marked protected another way (not a node found from its `upsmon` login), and its maintenance windows. Filter by type and time; it opens on the last 7 days. An episode that began before the window is not in it, even while it is still going: the Power events tab beside it lists the newest ones whatever their start. It needs `view:audit` and `view:ups`, both install-wide.

### A Guest's History

Every VM and container page has a **History** tab: what happened to that guest, newest first — power actions, migrations (DRS and HA included), snapshots, backups, clones, config and HA-resource changes, and console opens — whether done in Nexara or in Proxmox, each task with how it ended. A row expands to its details, a **Live view** button and the task's log from Proxmox. Filter by type, by source (done in Nexara, done in Proxmox, or no task) and by time.

- A guest is its cluster and VMID: the other cluster's VM with the same number never mixes in, and the history starts at the guest's own create, clone or restore — or just after the destroy of the guest that held the VMID before, since Proxmox reuses the lowest free one.
- **Changes no task explains** — a shutdown or a crash inside the guest, a node that stopped reporting — are recorded as Nexara's collector sees them and shown about five minutes later, once it has ingested any Proxmox task that would explain them. A change made while Nexara was down is seen when it comes back, and still matched against the tasks that ran in between. A change on a node where a backup job is running waits until the job has finished and Nexara has read its log: only then does it know which guests the job backed up, and when. A job whose log could be read only in part counts for every guest on its node while it ran; one whose log could not be read at all explains nothing, so a stop-mode backup's stop then shows.
- A task's outcome outlives `TASK_HISTORY_RETENTION`: when the retention sweep prunes a guest task, it moves to an archive the History tab reads. A failed migration keeps its verdict there but not Proxmox's text, which for a cross-cluster migration can carry the target cluster's API token.
- **Backup jobs.** A backup job that covers several of a node's guests runs as one Proxmox task that names none of them, so the collector reads the job's log once it has finished and gives each guest its own **Back up (job)** row — the guest's own outcome and error, when its backup started and ended, and, expanded, its part of the job's log. A job shows up a pass or two after it finishes, not while it runs — the collector reads a few jobs a pass, so just after an upgrade the jobs of the last `TASK_HISTORY_RETENTION` take a while — and a job that ran while Nexara was down is read once Nexara is back. A job whose log Proxmox no longer has gets no rows; one whose log cannot be read in full keeps the guests it could read.
- The tab needs `view:audit` and `view:task`. Through the API (`GET /api/v1/clusters/{cluster_id}/guests/{vmid}/history`) a `view:audit` holder gets each task's outcome; the exit text from its task record, tasks with no audit entry and backup-job rows need `view:task` as well, and status changes `view:vm` (VMs) or `view:container` (containers).

### A Folder's History

A folder's page has a **History** tab, where its **Tasks** tab was: what happened to the guests in the folder and in the folders below it — each guest's History, as on the guest's own page, from that guest's own create, clone or restore — and to the folders themselves: folders made, renamed, moved and deleted, and guests filed into and out of them. A **Guest** column names each row's guest. It opens on the last 7 days; pick **All time** for the rest. Whatever the time chosen, each source is read newest first up to 20,000 entries. Where one reaches that, the History lists only what it is complete for and says from when (*Complete back to …*); **Show older**, on its last page, lists the entries before that, a stretch at a time. While you read older entries the page holds still: turning the page or changing a filter brings it up to date. **Discovered** has one too, for the guests in no folder. A folder of more than 500 guests follows the 500 most recently active — those with the latest entries — of the ones you may open, and says of how many; each guest's own page has its full History.

- A guest's whole History is the folder's while the guest is in it, including what happened before it was filed: when a guest joined a folder is not on record for guests filed before this release.
- A guest that leaves the folder, and a subfolder that is moved out or deleted, show as leaving **for moves made from this release on**. Earlier ones were recorded without the folder they left, so the folder cannot find them.
- The tab needs `view:audit` and `view:task`. Through the API (`GET /api/v1/clusters/{cluster_id}/vm-folders/{folder_id}/history`, `unassigned` for Discovered) it needs `view:audit` and `view:vm_folder`, and a guest is listed only to a caller who may open it — `view:vm` for a VM, `view:container` for a container — as on the guest's own History.

### A Cluster's History

A cluster's page has a **History** tab: everything that happened in the cluster, newest first — every action Nexara recorded in it, done in Nexara or in Proxmox, tasks with no audit entry, and its guests' status changes no task explains and parts of backup jobs — filterable by type (guests, nodes, storage, backup, Ceph, HA, network, access, certificates, replication, DRS, sync, options). A guest's row reads as it does on the guest's own History, and a **Guest** column links it. It opens on the last 7 days.

- **Sync failures** are filed once per outage: *Sync failed* on the second failed pass in a row, and *Sync restored*, with how long it lasted, once the cluster has synced cleanly for two minutes. A cluster that syncs through another member because its configured endpoint is down files *Endpoint failover*, then *Endpoint restored*. Before this release an unreachable cluster filed one every few minutes; the History folds those into one entry per burst ("Sync failed, 412 times", between the first and the last, with the last one's error), and a quarter of an hour without one ends the run.
- An unfiltered read holds the newest 2,000 entries of each source, the sync failures among them counted before they are folded into runs; a read narrowed by type or source searches the newest 20,000 of each source in the time chosen, a source it names counting only its own entries. Where one reaches that, the History lists only what it is complete for and says from when (*Complete back to …*); **Show older**, on its last page, lists the entries before that, a stretch at a time. While you read older entries the page holds still: turning the page or changing a filter brings it up to date. A run of sync failures that spans the point where a stretch ends is shown as one run on each side.
- The tab needs `view:audit` and `view:task`. Through the API (`GET /api/v1/clusters/{cluster_id}/history`) it needs `view:audit` and `view:cluster`; a guest's entries need `view:vm` or `view:container` by its type, as on the guest's own History.

### A Cluster Page's History

**Ceph**, and every setting under a cluster's **Configure** tab but **Guest tools**, has a **History**: what was done to its objects, newest first — created, changed, deleted, applied, and the tasks Nexara saw Proxmox run on them — with who did it, when, and for a task how it ended. **Ceph** and the settings that have sub-tabs (High availability, Access control, Networks, Firewall, Certificates, DRS, Options) end with a **History** sub-tab; Resource pools, Replication, Metric servers and Notifications have a History button beside their title (Notifications also one on each target and matcher), and Resource mappings one above its two panels. Filter by type (its kinds of object, or what happened to one), by source and by time.

- **Rows.** An object with a stable name has a History button in its row, for what happened to that one object: an HA resource, group or rule; a pool; a resource mapping; a Proxmox user, group or role; a replication job; a Ceph OSD, pool or monitor; a node interface and the SDN's zones, VNets, subnets, controllers, IPAMs and DNS plugins; a firewall alias, IP set, security group or template; an ACME account or plugin and a node's certificate; a metric server; a DRS rule. A firewall rule has no name — its position changes with every insert — so the History of the cluster's **Firewall** holds its rule set and options as a whole.
- **Window.** Every History opens on the last 7 days; pick **All time** for the rest. Each source is read newest first up to 20,000 entries whatever the time chosen, and **Show older** reads on below where one reaches that, as on a folder's History.
- **What a row's History holds beyond its object.** An HA resource: the starts, stops, migrations and relocations the HA manager ordered for its guest, to those who may open the guest. (Rows an older Nexara filed under a bare VMID, before it resolved the resource's `vm:` or `ct:`, are not listed there; the History of **High availability** lists them.) A pool: the guests moved into or out of it from their own pages. A Proxmox user: its API tokens, and the permissions granted to it or revoked from it directly; a group's and a role's: the permissions that name them. A group's History is its creation, changes and removal and those permissions; its members are not listed, a user joining or leaving it is in that user's History (the user's creation or edit, which says that the user's groups were set, not which). A node interface: the node's network configuration applied or reverted. A VNet: its subnets. An IP set: its entries. A security group: its rules.
- **Aliases, IP sets and security groups** are listed under their lower-case name, the one Proxmox stores them under.
- **Firewall templates** belong to Nexara, not to a cluster: a template's creation, change and removal are in the template's own History, which needs `view:audit` and `view:network` on every cluster (an instance-wide grant). Applying a template to a cluster is in that cluster's Firewall History too.
- **DRS.** The sub-tab that lists the moves DRS made is now **Migrations**; **History** is what was done to the DRS configuration, its rules and Proxmox's HA rules.
- **Permissions.** A tab's History needs the view permission of the tab's own list (`view:ha` for High availability, `view:cluster` for Resource pools, Resource mappings, Metric servers, Notifications and Options, `view:access`, `view:replication`, `view:ceph`, `view:network` for Networks and Firewall, `view:certificate`, `view:drs`); a row's, that of the object's own page, which is the tab's but for a single pool's (`view:pool`). The tab or button is shown to someone who holds it and `view:audit` and `view:task`. Through the API (`GET /api/v1/clusters/{cluster_id}/history/{tab}` and the object routes beneath it) `view:audit` and that permission give the rows; a task's exit text needs `view:task` as well.
- **What is recorded.** Nexara's own changes, and the tasks it ingests from Proxmox that name the object (Ceph daemons and pools, certificates, the SDN and network applies). An edit made directly in Proxmox that nothing on record explains shows too, as **Changed in Proxmox** with the fields that changed (see Changes Made Directly in Proxmox).

### A Node's History

A node's page has a **History** tab: what happened to the node, newest first — reboots and shutdowns, maintenance and evacuations, repository changes, option, DNS and time-zone changes, its network, firewall-rule, storage, Ceph OSD and certificate changes, console opens, the tasks that ran on it, done in Nexara or in Proxmox, its status changes, and the guests that arrived on it or left it. It opens on the last 7 days. Whatever the time chosen, each source is read newest first up to 20,000 entries. Where one reaches that, the History lists only what it is complete for and says from when (*Complete back to …*); **Show older**, on its last page, lists the entries before that, a stretch at a time. While you read older entries the page holds still: turning the page or changing a filter brings it up to date.

- **Show routine checks** brings back the reads that change nothing on the node, left out until then: package-list refreshes — Proxmox runs one daily — memory-module reads — Nexara makes one daily — and report downloads.
- **Include guest activity** adds what the node's guests did on it — their tasks, migrations and backups — which a busy node runs by the thousand; each guest has its own History. Without it, a guest is listed only where it arrived on the node or left it, and a **Guest** column links it.
- **Status changes** — online, offline, and unknown while Proxmox does not report the node — and **guest arrivals and departures** are recorded from this release on, as Nexara sees them. A round trip through unknown that is back within two minutes is not listed. A guest seen on another node is an arrival or a departure when a migration of it to that node is on record that succeeded, ending as the guest moved; with none, the entry says only that its VMID is now on the other node — an HA recovery, a guest moved outside Proxmox's tasks, or a new guest on the VMID. A guest destroyed and created again under its VMID, or one of another type in its place, has not moved. Past twenty in an hour, a node's further status changes, or a guest's further moves, are one entry: how many, from the first to the last of them, and where they ended.
- A node removed and added again under its name continues its History.
- The tab needs `view:audit` and `view:task`. Through the API (`GET /api/v1/clusters/{cluster_id}/nodes/{node_name}/history`, with `include_guests=true` for the guests' activity) it needs `view:audit` and `view:node`; a guest's entries need `view:vm` or `view:container` by its type, as on the guest's own History, and tasks with no audit entry `view:task`.

### Histories of Storage and Backup

A storage, a backup server and a backup job have the same timeline as a guest: newest first, with the type, source and time filters, and rows that expand to their details and, for a task, its Proxmox log.

- **A storage** — the **History** tab of its page: its definition added, changed or removed, uploads, downloads and deletes of its content, disks moved onto it or off it, the backups and restores that name it, the LVM, LVM-thin or directory volume that added it, and a resource pool it was added to or taken out of. A disk that a migration places on it by the migration itself (a remote migration's target storage, a storage map) is not there, because the migration's entries name the nodes and not the storages; the per-disk moves of a storage migration are. A storage is its name in its cluster, as Proxmox calls it on every node, so the History outlives Nexara's inventory row for the storage and never mixes in another cluster's storage of the same name. A storage that is not shared is a different storage on every node: its page shows what ran on its host node, and the changes to its configuration, which belong to every node's.
- **A Proxmox Backup Server** — the **History** tab beside Tasks: the server added, changed or removed, datastore garbage collections and prunes, snapshot changes, sync and verify jobs run from Nexara, and the restores from the server (a restore that Nexara tied to the server only because no other storage could be reads *source not confirmed*). Above the first page are the server's own latest tasks, read live; a task Nexara started is one row there, named by who started it. **A datastore** has a **History** button on its panel, with the rows that name it and the restores from it.
- **A Veeam server, one of its jobs and one of its runs** — the **History** button in the row's actions: the server added, changed, removed or tested, a Veeam cluster mapped to a cluster and a backup object mapped to a guest (filed under the guest's cluster, so it is in that guest's History and in the audit log of anyone who audits that cluster), every job started, stopped, enabled or disabled and every run stopped; the job's, what was done to it and its runs; the run's, a stop asked for. A job's latest runs are listed live above its history, from the runs Nexara has collected; they are not in the history itself, which is what was done to the job.
- **A Proxmox backup job** — the **History** button in the Schedules table: created, changed or deleted, and run from Nexara, with each run's outcome. The runs Proxmox starts on the job's schedule are not here: the task they start names no job, so they are in the History of each guest they back up. A job is the id Proxmox gave it, not its name.

Changes made directly in Proxmox that Nexara detects are listed too, as *Changed in Proxmox*.

The tab and the buttons need `view:audit` and `view:task`, and the object's own permission: `view:storage` or `view:backup` on the cluster for a storage or a backup job. A backup server's rows are in any cluster, or none, so its History needs instance-wide grants, not grants on one cluster: `view:audit` and `view:veeam` for a Veeam server, and `view:audit`, `view:pbs` and `view:backup` for a Proxmox Backup Server, most of whose rows are the backups' (snapshots, restores).

### Changes Made Directly in Proxmox

An edit made in the Proxmox GUI, its API or a node's shell often runs no task — a VM's memory, a container's options, a pool's members, a storage definition, a node's DNS — and so leaves no audit entry. Every `OBJECT_OBSERVE_INTERVAL` (default `5m`, between `1m` and `1h`; `0` stops these reads, though a Proxmox Backup Server's job edits are still recorded, as below) Nexara reads each cluster's objects and compares them with what it read last, and a History shows what changed as **Changed in Proxmox**, **Created in Proxmox** or **Removed in Proxmox**, between the two reads.

- **What is read:** every guest's configuration; the HA resources, groups and rules; the resource pools and their members; the SDN zones, VNets, subnets, controllers, IPAMs and DNS servers; the cluster firewall's options, rules, aliases, IP sets and their entries, and security groups and their rules; the Proxmox users, API tokens, groups, roles and ACLs; the ACME accounts and plugins; the storage definitions, the backup jobs, the USB and PCI mappings, the metric servers, Proxmox's notification targets and matchers and the datacenter options; and each online node's network interfaces, options, notes, ACME domains, DNS, time zone and firewall rules. A Proxmox Backup Server's sync and verify jobs — every option PBS stores for one, under PBS's own name (namespace, owner, remove-vanished, group filter and the rest) — are compared from what the PBS pass already reads, so they cost no call of their own; a job Nexara itself created, changed or removed is explained by that edit's own row of the same direction, a change only in the options the edit names, and every other change to one shows. A PBS's rows belong to no cluster and stay when a cluster is removed, and they are recorded whatever `OBJECT_OBSERVE_INTERVAL` is: setting it to `0` stops the reads of the clusters, not the PBS's.
- **Where it shows, and to whom:** a guest's configuration on the guest's History and its folder's; a node's options, DNS, time zone, notes, interfaces, firewall rules and ACME domains on the node's History; an object under a cluster's **Configure** tab — an HA group, a pool, a firewall alias, a user — on its setting's History and its own; every change filed under a cluster on the cluster's History. Each is listed only to someone who holds the view permission of its own kind of object in that cluster — a pool's change to `view:pool`, a node's firewall rules to `view:network`, a guest's configuration to `view:vm` or `view:container` — whichever History it appears in. A change an entry of the History explains is not listed on its own: what it changed beyond the fields the entry names shows on the entry, object by object — **Also changed in Proxmox: boot; Pool pool01 (vms)**.
- **Field names only, never values.** A row names the fields that changed — `memory`, `net0`, `nodes` — and for a firewall rule set how many rules came and went. An ACL path's fields are the kinds of grantee and their grants; which role was granted is kept only as a keyed hash. What Nexara keeps of the last reading is a keyed hash of each value (an HMAC under a key derived from `ENCRYPTION_KEY`), so a guest's cloud-init password, an IPAM token or a node's notes cannot be read or guessed from the database.
- **Only what nothing explains.** A change shows about five minutes after it is seen, once Nexara has ingested the Proxmox tasks that ran meanwhile, and only when no audit entry in its window explains it — and only an entry of the change's own kind and direction does: an object created by a create, changed by an update, removed by a delete, made through Nexara, or by the Proxmox task that can make that change. A disk move explains the disk it moved, not the memory someone changed in the GUI while it ran; a guest's destroy explains that guest leaving its pools, backup jobs and HA rules, not another guest leaving them, and a pool's edit the guests and storages it names joining it, or with delete leaving it, not another; an edit made through Nexara explains the settings it made — its audit entry names the fields it changed: an edit of a storage, a backup job, an interface, an SDN object, a metric server or an ACME plugin reads the object just before it writes it and compares as Nexara does here, and an edit of a guest's configuration, the datacenter options, the cluster firewall's options or an HA resource, group or rule reads it just before and again just after and names what moved, so a dialog that sends its whole form names only what differs (a guest's entry, which also keeps the values it sent, a secret among them as `(set)`, names them in `changed`, and a disk re-sent as it was, in whatever form Proxmox writes it back, names nothing); when a read fails the entry lists every field it sent, says `fields_unverified`, and explains nothing seen in Proxmox — together with the ones Proxmox rewrites with them (an interface's method and its address, netmask and CIDR, which follow from one another; a backup job's other guest selections; all of a firewall alias, which an edit writes whole), and a firewall rule set's own edits only as many rules as they added, removed or moved. Only a Proxmox `qmconfig` task — the GUI's own asynchronous configuration edit, which can write any key — explains any field of its guest changed in its window. A realm sync explains what its task log says it did: the users and groups of its realm it added and removed, and the ACL entries it purged; of a user it replaced whole (remove-vanished `properties`, logged `overwriting user`) every field but enable, which Proxmox keeps from the old record; of a user it already had, the names, e-mail and comment, and enable, expiry and SSH keys only where the realm's sync attributes map them (none while Nexara cannot read the realm, which needs Sys.Audit); and a user joining one of its groups, seen on the user or on the group, only when its log added, replaced or updated that user (`adding`, `overwriting`, `updating user`). Its log counts only as a sync writes it, each line in its own section of a sync that finished and wrote them — one with a line out of place, or with a warning whose quoted directory value runs past its line, explains nothing — and only a sync Nexara has an audit entry of is read, its log kept once it is final. An entry from more than an hour before the change was seen (three intervals, if `OBJECT_OBSERVE_INTERVAL` is set longer than 20 minutes) explains nothing, so after an outage one action from early in the gap does not hide everything found at its end. A guest created, cloned, restored or destroyed is never a row of its own here: those are tasks, already in its History; a guest read while a clone or a create is still writing it is read again once it is done, and only that reading is its baseline.
- **What it ignores:** what Proxmox rewrites by itself — the file's digest, a guest's lock and snapshot pointer, the state a hibernated VM carries, an interface's run state, a backup job's next run, the order of a list Proxmox re-encodes on every request. A guest is read with its pending changes applied, so an edit that waits for a restart shows when it is made. The first read of a cluster, of a node or of a guest, and the first read after a new `ENCRYPTION_KEY` or a Nexara release that reads a kind's fields another way, is a baseline and shows nothing. A Proxmox VE upgrade (or a node's new kernel) is compared across: what moved shows, marked as during an upgrade and grouped as one — but for the Proxmox users, groups, tokens, roles and ACLs and the firewall, each change of which shows on its own — and is explained or not like any change. A change to the cluster token's privileges on `/` is shown in the cluster's History as a change of its own, since a privilege granted or taken away can make objects in a filtered list appear or vanish; it re-baselines only the ACME plugins (`Sys.Modify`) and containers (`VM.Config.Options`, which a container's `env` needs), and everything else is compared as ever.
- **When Proxmox cannot be read:** a read that fails changes nothing, and the object is compared again from its last reading once it can be read, the window running from then; a kind of object this Proxmox VE does not have, or that the token may not read, is skipped for a day and logged once. A list that comes back empty where objects were is believed only on the second pass. A node that leaves two reads in a row unanswered — the cluster's endpoint passes them on, and a hung node times them out — is not read again that pass, while the other nodes' objects and guests are; a pass ends early only when the endpoint itself stops answering. A node Nexara has never read holds nothing back: the cluster's objects are compared as ever, after twelve passes its History says that node has never been read, and the day it is, a Proxmox version none of the other nodes runs marks what the cluster's objects then show as during an upgrade, as an upgrade would.
- **Cost:** about 27 calls a cluster a pass, one more per pool, SDN VNet, IP set, security group and metric server, five per node, and one per guest — spread over the interval, at most two at once and ten a second per cluster. At 50 guests that is about 0.35 calls a second, at 500 about 2. At the default interval the ten-a-second cap binds at about 2,400 guests a cluster, and a pass takes longer than the interval at about 3,000. Past 10,000 objects of a kind — or of one parent's objects, counted apart: an IP set's entries, a VNet's subnets, a user's tokens; of the Proxmox users, tokens, groups, roles and ACLs, past 20,000; and of any kind past 100,000 across all its parents — Nexara keeps one keyed hash of each object whole, of all it reads of it (a pool's members included), writes it only when the object appears, changes or goes, and keeps what it compared field by field before it went over as it was. A pass that finds something moved records one entry for the kind or parent: how many came, went and changed, exactly, naming up to 500 of each, picked at random beyond that; one that finds all as it was writes nothing. A kind already past the cap at its first reading takes that reading as its baseline and counts from the next. Back under the cap, every object is compared with what it was before the kind went over, and each change, addition and removal since shows on its own, dated from then and explained by the object's own audit entries since then — an addition hidden in a flood included, once the flood is gone. The kind's History notes going over, once a day while it lasts, and coming back; a parent removed — an IP set, a VNet, a security group, a user — is one entry saying how many of its own went with it. Of more than 10,000 guests a pass reads the 10,000 read longest ago, so each is still compared, in turns; more than 50 changes of one kind in one reading are each recorded and explained or not on its own, marked as one bulk change so a History can show them together; and a change nothing could classify within a day is shown rather than kept hidden.
- **Privileges:** the token reads nothing it could not before. `PVEAuditor` on `/` is enough for everything except the ACME plugins (`Sys.Modify` on `/`, which only `Administrator` holds) and a container's `env` (`VM.Config.Options`); an ACME account is read by name only, since its details are `root@pam`'s alone. The HA configuration, the cluster firewall, the backup jobs, the metric servers and the nodes' options need `Sys.Audit` on `/`; without it the datacenter options are skipped, since Proxmox then answers with only two of them. Lists Proxmox filters by privilege — pools, storage, SDN, mappings, users, groups, ACLs — show what the token may see.
- **Not covered:** a guest's own firewall rules and options (several more calls per guest), authentication realms, a node's APT repositories, hosts file and certificates, SDN fabrics, and anything a node's root shell changes in a file Proxmox does not list. A disk reassigned from one guest to another shows on both, since the task names neither by its VMID; a cloud-init password changed from one value to another is invisible, since Proxmox only ever shows it masked; a token scoped below `/` sees objects come and go as its grants there change. When Proxmox VE 9 migrates the HA groups to rules, nothing is recorded: Proxmox did it.

### Exporting the Audit Log

The **Export** menu's **CSV**, **JSON** and **Syslog (RFC 5424)** export what the cluster, resource type, user, action, source, severity and time-range filters select — handy for a one-off handover to an auditor. An export stops at the newest 10,000 entries; a JSON export's `total` says how many matched.

To pull the log instead of receiving it, call `GET /api/v1/audit-log/export?format=json` on a schedule with `start_time` and `end_time` (RFC 3339, both inclusive) and keep each entry's `id`. Only the JSON export carries it, so de-duplicate on it. Start each window a little before the last one ended: an entry for a task observed on Proxmox is stamped with the task's start, so it can appear after the window that covers that time was read. Use windows small enough that `total` equals the number of entries returned, since a response holds at most the newest 10,000. It returns the entries the caller's roles reach.

Nexara never deletes audit entries: the audit log grows until you remove rows yourself. Only finished task records age out (`TASK_HISTORY_RETENTION`). Every **History** tab reads these rows, so a row you delete also leaves the History it belongs to, and the History then starts later. To trim, export the span you are removing first, take a database backup, then delete the old rows in Nexara's PostgreSQL database:

```sql
DELETE FROM audit_log WHERE created_at < now() - interval '365 days';
```

`audit_log.created_at` is indexed, and no foreign key points at an audit row.

### Forwarding to a SIEM

For continuous delivery, click **Configure** on the **Syslog forwarding** panel of the **Audit log** tab:

- **Host** and **Port** — your collector. The port follows the protocol (514 for UDP and TCP, 6514 for TLS) until you enter one of your own; leave it blank to use the protocol's default
- **Protocol** — UDP, TCP, or TLS (with an optional *Skip TLS certificate verification*; for a collector with a private CA's or a self-signed certificate, [import it](#trusted-ca-certificates) instead)
- **Facility** — the syslog facility to stamp on records

Turn on **Enable syslog forwarding** and click **Save**. **Test connection** sends a single probe record so you can confirm the collector is receiving before turning it on; over UDP nothing answers, so success means only that it was sent. Records are RFC 5424 with STRUCTURED-DATA, every field quoted and the record length bounded, and forwarding happens off the request path so a slow or dead collector never stalls an API call. Nothing is stored for later, though: a record a dead collector cannot take, or that overflows the 1,024-record queue, is dropped and only the log says so, so the audit log stays the record of truth. Every entry is forwarded as it is written: authentication events and resource changes made through the UI or API, tasks started outside Nexara and observed on Proxmox, and the entries Nexara writes itself, such as sync failures, scheduled tasks, rolling updates, a migration's own progress and failure entries, DRS moves, automatic guest-tools actions and daily memory reads, and those of the [`reset-password` command](#recovering-a-forgotten-password). An observed task's record carries the task's start time, so the first sync after an outage sends back-dated records, and a large backlog can overflow the queue; those drops are counted in the log like any other, and the audit log and `GET /api/v1/audit-log/export` still hold every entry. On a stop Nexara spends up to a second sending what is still queued, and `reset-password` up to ten seconds before it exits; an entry not sent by then is in the audit log only. Changes to the forwarding configuration — plus the test probes themselves — are audited. Editing this configuration requires `manage:audit`.

**Record format.** A record reads `<PRI>1 TIMESTAMP nexara audit - - [nexara@32473 …]`: the host name is the literal `nexara`, the application `audit`, and there is no free-text message. The structured-data ID is `nexara@32473`; Nexara has no enterprise number of its own, so `32473`, the number reserved for documentation, stands in, and you can rewrite the ID at the collector. The parameters come in this order: `user`, `cluster`, `resource_type`, `resource_id`, `action`, then `details` (the entry's JSON, left out when empty) and `vmid` and `resource_name` (each left out when the entry names no guest). `details` is cut at 3,072 characters and every other value at 256, a cut value ending in `…`. The severity is 3 (error) when the action contains `error` or `fail`, 4 (warning) when it contains `delete`, `destroy`, `disable`, `revoke`, `reset` or `refused`, and 6 (informational) otherwise. The audit page's own severity filter also counts stop, shutdown, suspend and cancel as warnings, which syslog does not.

**Forwarded and exported records differ.** The live forwarder sends ids and the configured **Facility**: `user` is the user's UUID (all zeros for an entry with no user), `cluster` is the cluster's UUID (`system` for none), and the timestamp is UTC. The **Syslog (RFC 5424)** export sends names and always facility `local0`: `user` is the user's display name, else their email, followed by `(deleted)` once the account is gone, and `(deleted user)` for one whose name was not kept, and `cluster` is the cluster's name (`system` for none). A collector rule written against one does not match the other.

---

## Reports

Open **Reports** in the navigation rail. The page holds the **Schedules** and the **Report history**, and beside them (below them on a narrow screen) a catalogue of **Report types**: each entry says what the report answers, what is inside, and when it last ran.

Every report shares one layout: a masthead with the period and the sources consulted, a strip of headline figures, a ranked list of **findings** in plain language (the thing to act on, most severe first), the evidence sections with charts and tables, and a footer stating exactly how each number was computed. Charts are inline SVG, so the same document previews in the app, prints or saves as PDF from the viewer's **Print / PDF** button, downloads as HTML, and travels as an email attachment.

### Report types

| Report | What it answers | Options |
|---|---|---|
| **Cluster digest** | One page across availability, load, backups, alerts, tasks, snapshots and patching, with the findings of the uptime, resource utilisation, backup compliance, snapshot inventory and patch status reports | stale hours, snapshot age |
| **Backup compliance** | Every guest against **Proxmox Backup Server and Veeam**: coverage by state, recovery-point age, backup runs and failures in the period, datastore and repository capacity with days-to-full, malware verdicts and orphaned Veeam objects | stale hours; the runs section can be switched off |
| **Resource utilisation** | CPU, memory, disk and network per node and per day, with sustained-pressure findings | — |
| **VM resource usage** | Top consumers per resource, idle guests, every guest's period averages | top N |
| **Rightsizing** | Per guest, p95/p99/peak CPU over the time it ran with busy vCPUs, its own memory use against its allocation, and how much of the time it ran; flags clearly over- and under-sized guests. Covers at most the last 30 days | — |
| **Capacity forecast** | Where the period's trend takes CPU and memory per node; how much room each node's memory has to grow, from its DIMM layout; how full each storage pool is | — |
| **Snapshot inventory** | Every guest snapshot by age, and the ones most likely forgotten | snapshot age |
| **Patch status** | The latest vulnerability scan per node, known-exploited CVEs first | — |
| **Uptime summary** | Which nodes are up, for how long, and which rebooted in the period | — |

**Rightsizing.** Its figures come from the raw guest readings, which Nexara keeps for 30 days, so a longer period is clamped to the last 30 days and the masthead says so. CPU is measured only over the readings taken while the guest ran, so time spent stopped does not read as idle. Memory is the guest's own figure: a VM's balloon statistics (a Linux guest counts its page cache as used) or a container's cgroup usage. A VM without balloon statistics is measured only from the host, which says nothing about use inside it, so the report says it cannot tell rather than inventing a figure. Flags: CPU over-allocated (a VM with 2 or more vCPUs under 25 % at p95), CPU-bound (90 % or more at p95), memory over-allocated (its own p95 under 50 %), memory tight (a container's own p95 at 90 % or more), and running under 10 % of the time. A guest that ran under an hour in the window is never flagged.

**Backup compliance and Veeam.** The report shares its verdict with the Backup page's coverage view, so the two never disagree: a guest is *current* when its newest restore point from **either** provider is younger than the stale threshold (default 24 h), *stale* otherwise, and has *no backup* when neither provider holds a point. PBS snapshots are matched through the datastores the cluster actually mounts, so a same-numbered guest on another cluster never counts. Veeam objects are matched on the guest's SMBIOS UUID; a name-only match is flagged. Veeam's own worker appliances and backup server are listed but excluded from every percentage.

Veeam data appears in a report when the person who requested it — the on-demand requester, or for a schedule the person who last **saved** it — holds `view:veeam` on that cluster; otherwise the report consults Proxmox Backup Server alone and says so. Veeam repositories, with their names and how full they are, appear only when that person holds `view:veeam` install-wide, as the server's repository list needs: a repository holds every cluster's backups. Saving a schedule makes its runs read under your grants from then on, and a schedule whose saver has been deactivated or deleted stops running until someone saves it again. A stored run is then readable by anyone holding `view:report` on the cluster: a report is a summary product, shared under that one grant by design, the same posture audit details take for Viewers. If the Veeam tables cannot be read, the run **fails** rather than quietly calling every Veeam-only guest unprotected.

### Generating a report

1. Click **Generate** beside a report type (or **Generate report** at the top of the page)
2. Pick the **Cluster** and the **Period (hours)**, from 1 to 8760. Point-in-time reports — snapshots, patch status — use the period as context only
3. Set any **report options** the type offers; blank means the documented default
4. Click **Generate**. The finished run opens on its own page with **Run again**, **Print / PDF** and, under **More**, **Download HTML**, **Download CSV** and **Email**. Generating, emailing and running again need `generate:report`, and at most three reports generate at once across the install; a fourth caller is told to try again

Runs also appear in **Report history**, where a row's menu opens, downloads or emails the run, or — with `manage:report` — deletes it. Runs produced by a *schedule* are pruned automatically after 90 days; a report you generate on demand is kept until you delete it.

### Scheduled reports

1. Click the schedule button beside a report type (or **New schedule** at the top of the page)
2. Configure:
   - **Name** — e.g. `Weekly backup review`
   - **Report type** and **Cluster** — one cluster per schedule
   - **Cron schedule** — minute hour day month weekday (e.g. `0 6 * * 1` = Mondays at 06:00, on the server's clock: UTC unless the container is given a time zone. **Next run** shows it in your browser's)
   - **Time range (hours)** — how much history each run covers
   - **Attachments** — **HTML report**, or **HTML report + CSV**
   - **Report options** — the same options as an on-demand run
   - **Email delivery** (optional) — pick an email notification channel and every run is mailed to it
   - **Enabled**
3. Click **Create schedule**

### Emailed reports

An emailed run carries a **digest** as the body — the headline figures, a coverage bar and the top findings, built from plain tables so every mail client renders it — with the full report attached as `<type>-<cluster>-<date>.html` (and `.csv` when the schedule asks for it). The digest is built from the same data as the attachment, so the two cannot disagree. Any finished run can also be sent on demand from its page or from **Report history**: pick the channel, optionally override the recipients, and choose whether to attach the CSV.

---

## Mobile & PWA

The entire UI is responsive — every feature works on phones and tablets:

- The menu button at the left of the top bar opens the navigation in a drawer, with the inventory tree folded under **Inventory**
- Detail pages and tables reflow into mobile-friendly layouts
- Consoles (VNC, node shell) take over the full screen on mobile
- Touch targets are sized for fingers, including tree and top-bar actions

To install Nexara as an app, open it in your phone's browser and choose **Add to Home Screen** (or **Install app**). It then launches in a standalone window without browser chrome.

> Nexara is a live dashboard and needs a connection to your Nexara server — the installed app does not work offline.

---

## UI Tips

Every page has the same layout. The navigation rail on the left lists the destinations, each an icon over its name, with **Settings** and **Admin** at its foot. Beside it, the inventory tree has a panel of its own, titled **Inventory**, which a button in its header hides and a button at the left of the top bar shows again. Between 768 and 1023 px wide the panel starts hidden, to leave the page room, and showing it there lasts until the page reloads. The top bar holds the search box and command palette (**Ctrl+K**), the health indicator, **Create**, the theme toggle and the user menu, and the [Activity panel](#the-activity-panel) runs along the bottom. On a phone, the menu button at the left of the top bar opens the destinations in a drawer, with the inventory tree folded under **Inventory**.

- **Command palette** — press **Ctrl+K** (**⌘K** on macOS) anywhere, or click **Search or jump to…**. Type at least two characters to search guests by name or VMID, nodes, storage and clusters, and, with a global `view:ups`, UPSes by name, description, model or NUT server. It also jumps to pages, to a cluster's **Ceph** tab and to its settings under **Configure**, and runs actions: create a VM or container, import a VM, open the console page, switch the theme. Right-click a guest in the results for its own actions.
- **What's new** — after an upgrade, a "What's new" dialog summarizes the releases you've picked up since your last visit (fed by GitHub Releases, per browser). **What's new** in the user menu shows the current release again. If Nexara cannot reach GitHub there is no popup, and the menu item says so with a link to the releases. A version whose release is not published yet shows its popup on a page load after it is: Nexara reads GitHub's list at most hourly.
- **About** — the user menu's **About** shows the version you are running, with links to the source, the releases and the issue tracker.
- **Confirmation dialogs** — most destructive operations ask first and name the exact resource affected; the exceptions are noted where they apply.
- **Click to copy** — where a dialog makes you type a resource's name (destroying a guest, converting it to a template, deleting a cluster, a storage, a PBS or a Veeam server), clicking the name copies it.

### Tables

- **Sort** — click a heading for ascending, again for descending; blanks sort last. A sort is not saved.
- **Rearrange** — on the Activity panel, **Events → Tasks**, every History, the Veeam, Guest tools and UPS tables, drag a heading to move the column and drag its right edge to resize it. That is saved per browser; **Reset columns** appears once you have changed something.
- **Choose columns** — the Inventory table has a **Columns** menu instead, saved separately for desktop and mobile.
- **Expand** — click a row to expand it. Alerts, the Audit log, Tasks, Activity and History keep one row open at a time.

---

## Branding & Theming

Navigate to **Admin > Branding**, which needs an install-wide `manage:settings`.

### Custom Branding

- **Application title** — change the title shown in the top bar and the browser tab, and on a phone at the top of the navigation drawer; **Reset** goes back to "Nexara"
- **Logo** — upload a custom logo, shown in the square at the top of the navigation rail, and on a phone at the top of the navigation drawer; **Use default** puts the default logo back
- **Favicon** — upload a custom favicon; **Use default** puts the default one back

### Appearance

**Settings** in the navigation rail opens **Appearance**, for your own account:

- **Theme** — light, dark, or system (follows OS preference), saved with your account once you pick one, wherever you pick it (here, the top bar's toggle or the command palette); the sign-in page and an account that never picked one keep the browser's own choice
- **Accent color** — **Default** or one of 9 colors. The color you pick is used for the main button, the active navigation item and tab, links, toggles, charts and usage bars; green, orange, red and amber leave charts and usage bars blue, because those colors also mean a state
- **Language** — only English ships today; see the [translation guide](../frontend/src/locales/CONTRIBUTING.md)
- **Storage units** — binary (GiB) or decimal (GB)
- **Date format** — how every date and time in the app is written: **Automatic** (the default: each place as it has always been, relative in recent-activity lists and the browser's locale elsewhere), **Relative** ("5m ago"; point at one to see the exact time), **ISO 8601** (`2026-03-08T14:30:00+00:00`, with the browser's offset) or **Browser locale**. A date-only field stays a date, narrow time columns show the clock for today and the date otherwise with the exact time on hover, and chart axes always show the clock
- **Default refresh interval** — scales how often lists and status pages reload on their own: at 30 s (the default) each view keeps its designed pace, and heavier views reload at two or four times the chosen interval; 10 s makes everything three times as fast, 1 min and 5 min slow it down, never below 10 s. **Manual** reloads only after your own changes and on live updates. Running tasks, log tails, the guest-agent check and live charts keep their own pace, and the dashboard's live metrics keep their own refresh control
- **Open consoles in** — **Floating window** (the default) or **New browser tab**; see [Consoles](#consoles)

---

## Trusted CA Certificates

Nexara checks the certificate of a server it connects to against the public certificate authorities, unless the server is pinned by its fingerprint or its checks are turned off. One whose certificate your own CA issued fails that check until you import the CA under **Admin > Trusted CAs**. The page needs `manage:settings` and `manage:user`, both install-wide: whoever chooses the trusted CAs can decide who signs in through LDAP or SSO.

**Import CA** takes a pasted certificate or a file, in PEM or DER (`.pem`, `.crt`, `.cer`). A file may hold several certificates, such as a root and its intermediates, and is imported whole or not at all. Import the certificate of the **CA**, not the server's: a server's certificate changes at every renewal, so Nexara refuses it and names the CA to import. The exception is a server with a self-signed certificate, which has no CA: its own certificate can be imported. The list marks it **One server only** when it can vouch for nothing else. Without that mark the certificate is a CA, as one made with `openssl req -x509` usually is, and whoever holds its key can vouch for any server, so guard that key as you would a CA's. The private key itself is never needed, and a file that holds one is refused.

**Where to get it.** For Active Directory Certificate Services, run `certutil -ca.cert ca.cer` on the CA, or export the CA from **Trusted Root Certification Authorities** on any domain member.

**What trusts it.** Everything Nexara itself connects to over TLS: LDAP, OIDC, SMTP, webhooks and the other notification channels, syslog, Proxmox VE and Proxmox Backup Server, Veeam, NUT, and its own downloads, for which a proxy that inspects TLS needs its CA here. Not the PostgreSQL and Redis connections, which are open before Nexara reads the list.

- A **pinned fingerprint** still decides alone. A cluster, PBS, Veeam or NUT server with one accepts that certificate only, whichever CAs are trusted. Adding a server pins its certificate only when no trusted CA vouches for it. One that is pinned already stays so until you [stop pinning it](#editing-a-cluster).
- A CA does not replace the **host name** check. The certificate must list, among its subject alternative names, the name or address Nexara connects to.
- An import or a removal applies at once, without a restart; other Nexara replicas follow within a minute. A console that is open stays open.

**Remove** asks first: connections to the servers the CA vouched for fail from then on unless they are pinned: clusters, backup servers, and sign-in through LDAP or SSO. A local account can still sign in. Imports and removals are in the audit log as `trusted_ca_imported` and `trusted_ca_removed`.

---

## Logs & Support Bundle

**Admin > Logs** hands out Nexara's own logs. Nexara writes them to its data volume as well as to the container's output, so they outlive the container, which every upgrade replaces.

- **Server log** — what Nexara itself logs, as much as [`LOG_LEVEL`](installation.md#configuration-reference) asks for: its errors, why each request failed (the `cause` of an `a request failed` line, which is an error for a failure of its own, and a warning when Proxmox, PBS or the database did not answer, or refused Nexara's token; a page left open leaves one such line every ten minutes), where in its code a crash was, a page of the web UI that crashed for anyone signed in, and [how long its work takes](#timings)
- **Access log** — one line for each HTTP request. The health checks that passed are left out unless [verbose logging](#verbose-logging) is on

The page shows how far back each goes, and how much room it takes. **Nexara sends none of it anywhere**, and no usage data either: a crash in someone's browser is told to your Nexara alone, and a support bundle goes where you send it.

### Verbose Logging

**Verbose logging** on the same page also logs the small steps behind what Nexara does, such as each sync and what each DRS evaluation looked at, and has the access log list the health checks that passed. Use it to find out why something happens, or does not:

1. Pick how long, 15 minutes, 1 hour or 24 hours, and click **Turn on**. It needs no restart.
2. Wait for the problem to happen again. What happened before is not in the log in more detail.
3. Download the [support bundle](#downloading-a-support-bundle), and read `nexara.log` in it. Each verbose line says `"level":"DEBUG"`.

It turns itself off, because it writes hundreds of times as much, which is kept as long as the rest; **Turn off** ends it sooner. With several replicas, the others follow within a minute. A restart does not end it. Turning it on or off needs `manage:settings` and is in the audit log.

To have it on from the first moment of a start, or for good, set [`LOG_LEVEL`](installation.md#configuration-reference) to `debug` instead.

### How Long Logs Are Kept

Nexara keeps everything it logs, and compresses older files. To delete lines after a time, set [`LOG_RETENTION`](installation.md#configuration-reference) to a duration, such as `2160h` for 90 days, and restart Nexara. A file goes once its last line is that old, and holds a day of lines at most, so a line can stay a day longer. As a guide, a lab writes under 10 MB of server log and 70 to 400 MB of access log a year, compressed; the access log grows with use, as every open page makes requests.

**A nearly full data volume is the one exception.** The logs can share a disk with the database, which stops when the disk is full. So when the volume has less than 1 GB free (or less than a tenth, on one under 10 GB), Nexara removes as many of the oldest log files as it takes to get back there. The newest 50 MB of each log always stay. The page says so while it lasts, and the log keeps a line saying up to when it was removed.

**The log says when it may have a gap.** A line that could not be written, because the disk was full or away, is counted, and the log notes how many were left out. After a power cut or a kill, the next start notes that the last lines may be missing.

### Timings

Once an hour, and when a support bundle is made, the server log gets a few lines with the message `timings`, unless `LOG_LEVEL` is `warn` or `error`. They are where to look when Nexara is slow. `count` is how many there were, `median_ms` and `p95_ms` what half and 95 in 100 of them took at most (to within a quarter), and `max_ms` the longest.

| `work` | What was timed |
|--------|----------------|
| `cluster sync`, `fast cluster sync`, `PBS sync` | Reading each cluster and PBS server. `skipped` counts the times it was due while the last one still ran: above 0, pages are staler than the interval you set. One cause is an enabled storage whose server no longer answers, which Proxmox tries each time it lists a node's storages: disable or remove it |
| `requests` | The requests to Nexara's API. `slow_or_failed` names up to ten routes that took a second or longer, or answered with a server error |
| `database ping` | The container's health check, which only asks the database whether it is there |
| `process` | Nexara's memory, and how often its work waited for a database connection, and for how long in all (`db_waits`, `db_waited_ms`). Many short waits are normal, as opening a connection counts as one. The daily CVE scan takes a few hundred MB more until some minutes after it ended |

### Downloading a Support Bundle

**Download** builds one zip for the **Time range** you pick, to attach when you ask for help:

| File | What it holds |
|------|---------------|
| `about.txt` | The version, the time covered, and what each file is, or why one is missing |
| `nexara.log` | The server log |
| `access.log` | The access log, with **Include the access log** on |
| `failed-tasks.json` | The Proxmox and PBS tasks that failed in that time, as far back as Nexara keeps tasks (`TASK_HISTORY_RETENTION`, 30 days by default) |
| `connections.json` | The database, Redis, every cluster with its nodes, their number of guests and its health issues, and the PBS, Veeam and NUT servers. The database, Redis, each active cluster and each PBS server are tried as the zip is built, for up to 8 seconds; the rest is as Nexara last read it |
| `settings.json` | The environment settings, and the install-wide ones kept in the database |

**Everything kept** is just that. The browser saves the zip as it is built, so its size does not matter, though a year of access log takes about a minute.

**Read it before you share it publicly.** Passwords, tokens and keys are replaced with `(set)`, in the log lines too. The names of your clusters, nodes and guests, the email addresses of accounts, IP addresses and URLs are not.

The page needs an install-wide `manage:settings`. The download also needs `view:audit`, `view:task`, `view:cluster`, `view:node`, `view:pbs`, `view:veeam` and `view:ups`, because the zip holds what those show; of the built-in roles only Admin has them all. A setting with a permission of its own, such as the portal's, shows its value only to someone who holds that one. Each download leaves a `support_bundle_downloaded` entry in the audit log. A script can fetch a bundle with an [API key](#api-keys): `GET /api/v1/support/bundle?range=24h`, or `range=all` for everything.

**It covers Nexara alone.** PostgreSQL and Redis log to their own containers (`docker compose logs nexara-db`), and a Proxmox node's report is the **Support bundle** on the [node's page](#node-management). With several replicas, the zip has the log files of every replica that shares the data volume, but not of one with a volume of its own. A shared volume needs working file locks, as a local disk and NFSv4 have.

**When Nexara does not start**, copy the files off the volume instead; this works on a stopped container too:

```bash
docker cp nexara:/data/nexara/logs ./nexara-logs
```

Older files are compressed (`.log.gz`); `zcat` prints them. A crash in files copied this way is as Go printed it: Nexara masks that text only when it builds a bundle.

---

## Security & Deployment Settings

Two environment variables matter for any production deployment — see the [Installation Guide](installation.md#configuration-reference) for the full reference:

- **`WS_ALLOWED_ORIGINS`** — exact-match allow-list of `Origin` values accepted on WebSocket upgrades (`/ws`, `/ws/console`, `/ws/vnc`, `/ws/portal`). Set it to your public origin (e.g. `https://nexara.example.com`) so a malicious page on another domain can't open a WebSocket through a logged-in user's browser. Empty or `*` accepts any origin — fine for labs, and warned about at startup.
- **`TRUSTED_PROXIES`** — when Nexara sits behind nginx/Traefik/Caddy, set this to the proxy's IP or CIDR (for one on the Docker host, that is [not `127.0.0.1`](installation.md#client-addresses)) so the per-IP rate limiters key on the real client address instead of the proxy's. Without it, all proxied traffic shares one rate-limit bucket. The proxy must append the client's bare IP address to the header, as nginx, Traefik and Caddy do. If it appends anything else, such as an address with a port or `unknown`, every client is counted as the proxy: they share one rate-limit bucket, and the request log and audit show the proxy's address. Pair with `PROXY_HEADER` if your proxy uses a non-standard header.

Also consider `SECURE_COOKIES=always` behind a TLS-terminating proxy, and `HSTS_MAX_AGE` for HTTPS-only deployments with a trusted certificate.

**Every signed-in request checks its session.** Each API call looks up, in the database, whether the session behind it is still live, so a revoked or deactivated sign-in stops at its next request. That takes a database connection for a moment on every call, shared with the metrics collector and the scheduler, and the pool opens up to 10 connections by default and closes any left idle for 5 minutes. A pool that is too small shows up as slow pages and `503` answers under load. To raise it, add `pool_max_conns` to the connection string, e.g. `…/nexara?sslmode=disable&pool_max_conns=20` (`pool_max_conn_idle_time=10m` sets the idle time the same way). In the default compose deployment that string is the `DATABASE_URL` line in `docker-compose.yml` (a `docker-compose.override.yml` can replace it), not `.env`.

**Every replica's pool counts against one database limit.** The pools of all replicas, plus 2 for a replica that is starting, must fit in PostgreSQL's `max_connections` (`SHOW max_connections;`), with room left for anything else that connects, such as a backup or a `psql` session. Three replicas at the default need 32. A role that is not a superuser gets 3 fewer (`superuser_reserved_connections`). When the database is full it refuses new connections: requests that need one fail (`503`, or `500` from a handler that does not classify database errors), the log warns at most once a minute, and a replica with migrations to apply waits a little over two minutes for a free connection before it gives up. In `pg_stat_activity` each replica's connections are named `nexara/` followed by its host name. The bundled `docker-compose.yml` sets `max_connections` to 100; to change it, set `POSTGRES_MAX_CONNECTIONS` in `.env`. It is passed on the database's command line, which overrides `ALTER SYSTEM`, so a value you set that way has to move to `.env`. Older copies of `docker-compose.yml` set no limit: the database kept the one TimescaleDB's tuner chose when it was created, 25 on a host with 2 GB of memory or less, until the current file is used with `docker compose up -d`.

**Two database timeouts end work that is stuck.** On its own connections Nexara sets `lock_timeout` to `2min`, so a statement that waits that long for a lock is cancelled, and `idle_in_transaction_session_timeout` to `1min`, so the server ends a transaction left open with nothing running that long. Normal operation stays far below both; when one fires, the request answers `503`, or `500` from a handler that does not classify database errors, or the background job logs a failed run; either way the log gets one warning naming the query. To change either, add it to the connection string the same way, e.g. `…&lock_timeout=5min` (`0` turns it off); a value set with `ALTER ROLE`, `ALTER DATABASE` or `postgresql.conf` is kept too. Neither applies to database migrations at startup, which may wait for a lock or run as long as they need.

Whatever proxy you use, do not let it strip or redirect a trailing slash under `/api/`. Nexara refuses a write whose path ends in `/`, because that is what a browser sends when a `.` or `..` name is resolved away, and a proxy that removes the slash or redirects to the slash-less path hands the parent object that write instead. Behind Traefik that refusal covers browsers only: Traefik's default path sanitising resolves a `.` or `..` segment itself, `%2E` spellings included, and drops the slash a final one leaves, so a script's `DELETE` aimed at a pool named `..` reaches Nexara as the cluster's — which Nexara refuses too, because deleting a cluster requires `confirm` set to its name. Nexara does not rely on that sanitising, so an entry point that serves only Nexara can turn it off. No API client should send `.` or `..` as a path segment, encoded or not. The Installation Guide's [Reverse Proxy](installation.md#reverse-proxy) section has the details.
