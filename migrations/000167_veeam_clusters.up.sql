-- Automatic in-place upgrade — no manual steps, no operator action required.
-- New tables and nullable columns only; 000168 points existing rows at them.
--
-- Veeam's platformId names its Proxmox plug-in, not a Proxmox cluster: every
-- Proxmox cluster one VBR server protects carries the same one (measured
-- against VBR 13.1 with two clusters). veeam_platforms therefore filed a second
-- cluster's backups, jobs and runs under the first cluster's mapping. The unit
-- of attribution becomes a Veeam cluster: a Proxmox root of Veeam's inventory
-- browser (POST /api/v1/inventory), keyed by the clusterId Veeam gives it.

-- One row per Proxmox root Veeam lists, plus, from 000168, one placeholder per
-- old veeam_platforms row carrying that row's mapping. cluster_id is decided
-- once, when the row is inserted, and is the operator's from then on: nothing
-- re-applies it, so unmapping a row still revokes cluster-scoped access.
CREATE TABLE IF NOT EXISTS veeam_clusters (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    veeam_server_id      UUID NOT NULL REFERENCES veeam_servers(id) ON DELETE CASCADE,
    veeam_ref            TEXT NOT NULL,
    is_placeholder       BOOLEAN NOT NULL DEFAULT false,
    name                 TEXT NOT NULL DEFAULT '',
    cluster_id           UUID REFERENCES clusters(id) ON DELETE SET NULL,
    suggested_cluster_id UUID REFERENCES clusters(id) ON DELETE SET NULL,
    suggestion_matches   INT NOT NULL DEFAULT 0,
    inventory_guests     INT NOT NULL DEFAULT 0,
    node_names           TEXT[] NOT NULL DEFAULT '{}',
    last_seen_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (veeam_server_id, veeam_ref)
);

COMMENT ON COLUMN veeam_clusters.veeam_ref IS 'Veeam''s inventory clusterId (its objectId for a root that has none). A placeholder''s is ''platform:'' || the old platformId, which no inventory id can equal';
COMMENT ON COLUMN veeam_clusters.is_placeholder IS 'Carries an old veeam_platforms mapping until inventory evidence has moved everything off it; then it is deleted. Never listed by Veeam, so never matched by name';
COMMENT ON COLUMN veeam_clusters.cluster_id IS 'The Nexara cluster an operator, or the INSERT-time rule, attributed this Veeam cluster to. NULL rows are visible to holders of global view:veeam only';
COMMENT ON COLUMN veeam_clusters.suggested_cluster_id IS 'Display only: the active cluster with the most (vmid, name) matches among this root''s inventory VMs. Never applied automatically';
COMMENT ON COLUMN veeam_clusters.node_names IS 'Lower-cased names of the Nodes Veeam lists under this root, as Veeam registered them (an address or an FQDN). What ties a worker appliance''s hostName to its cluster';

CREATE INDEX IF NOT EXISTS idx_veeam_clusters_cluster_id ON veeam_clusters (cluster_id);

-- Each root's VMs as Veeam's inventory last listed them. Placement of a backup
-- object by its smbios uuid, of a run's guests by name, the orphan check and
-- the mapping suggestion all read it, so none of them needs a Veeam call.
CREATE TABLE IF NOT EXISTS veeam_inventory_vms (
    veeam_cluster_ref UUID NOT NULL REFERENCES veeam_clusters(id) ON DELETE CASCADE,
    vmid              INT NOT NULL,
    name              TEXT NOT NULL,
    smbios_uuid       TEXT NOT NULL,
    last_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (veeam_cluster_ref, vmid)
);

CREATE INDEX IF NOT EXISTS idx_veeam_inventory_vms_smbios ON veeam_inventory_vms (smbios_uuid);

-- The Veeam clusters a job's backups and last counted run reached. Jobs carry
-- no cluster in Veeam's API, so this is derived (DeriveVeeamJobClusters), and a
-- job's runs inherit it. Keyed on Veeam's job id, like veeam_sessions.
CREATE TABLE IF NOT EXISTS veeam_job_clusters (
    veeam_server_id   UUID NOT NULL REFERENCES veeam_servers(id) ON DELETE CASCADE,
    job_veeam_id      UUID NOT NULL,
    veeam_cluster_ref UUID NOT NULL REFERENCES veeam_clusters(id) ON DELETE CASCADE,
    PRIMARY KEY (veeam_server_id, job_veeam_id, veeam_cluster_ref)
);

CREATE INDEX IF NOT EXISTS idx_veeam_job_clusters_ref ON veeam_job_clusters (veeam_cluster_ref);

ALTER TABLE veeam_backup_objects
    ADD COLUMN IF NOT EXISTS veeam_cluster_ref UUID REFERENCES veeam_clusters(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_veeam_backup_objects_veeam_cluster ON veeam_backup_objects (veeam_cluster_ref);
COMMENT ON COLUMN veeam_backup_objects.veeam_cluster_ref IS 'The Veeam cluster this guest''s backups belong to. Set from the licence (instanceId = this object''s id), else from the inventory (smbios uuid), and kept once set. NULL is unattributable: global view:veeam only';

ALTER TABLE veeam_infrastructure
    ADD COLUMN IF NOT EXISTS veeam_cluster_ref UUID REFERENCES veeam_clusters(id) ON DELETE SET NULL;
COMMENT ON COLUMN veeam_infrastructure.veeam_cluster_ref IS 'For a worker appliance, the Veeam cluster whose inventory lists the node it runs on; kept when a pass cannot tell. Its guest is looked for inside that cluster only';

ALTER TABLE veeam_backups ADD COLUMN IF NOT EXISTS job_veeam_id UUID;

ALTER TABLE veeam_jobs ADD COLUMN IF NOT EXISTS last_run_guests TEXT[];
ALTER TABLE veeam_jobs ADD COLUMN IF NOT EXISTS clusters_unresolved BOOLEAN NOT NULL DEFAULT false;
COMMENT ON COLUMN veeam_jobs.last_run_guests IS 'Lower-cased names of the guests the counted run (guests_session_id) processed. NULL until a run is counted';
COMMENT ON COLUMN veeam_jobs.clusters_unresolved IS 'A guest of the last counted run could not be placed in exactly one Veeam cluster, so the job may reach a cluster veeam_job_clusters does not name: controlling it then needs a global grant';
