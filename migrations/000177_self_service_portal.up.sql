-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Purely additive: the self-service portal's tables (handed-over machines, the
-- people on them, the snapshots taken in the portal, and the set-password
-- links) and the manage:portal permission, granted to the built-in Admin role
-- only. Nothing reads them until the portal is switched on, which is off by
-- default. No FK to vms: a vms row is dropped and re-inserted by the sync
-- (its id churns), so a machine is keyed on (cluster_id, vmid) and its
-- identity is checked against the guest at every request.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 177 dirty: `docker compose run --rm nexara migrate force 176`, then start
-- again (docs/installation.md, "Recovering from a failed upgrade").

CREATE TABLE IF NOT EXISTS portal_machines (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cluster_id       UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    vmid             INT NOT NULL CHECK (vmid > 0),
    guest_type       TEXT NOT NULL CHECK (guest_type IN ('qemu', 'lxc')),
    pve_uid          TEXT NOT NULL DEFAULT '',
    guest_first_seen TIMESTAMPTZ NOT NULL,
    owner_id         UUID REFERENCES users(id) ON DELETE SET NULL,
    snapshot_limit   INT NOT NULL DEFAULT 3 CHECK (snapshot_limit >= 0),
    memory_snapshots BOOLEAN NOT NULL DEFAULT false,
    suspended_at     TIMESTAMPTZ,
    review_needed_at TIMESTAMPTZ,
    detached_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Deleting the owner of an active machine fails; a detached row keeps its
    -- history and outlives its owner.
    CONSTRAINT portal_machines_owner_or_detached CHECK (owner_id IS NOT NULL OR detached_at IS NOT NULL)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_portal_machines_active_guest
    ON portal_machines (cluster_id, vmid) WHERE detached_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_portal_machines_owner
    ON portal_machines (owner_id) WHERE detached_at IS NULL;

CREATE TRIGGER trg_portal_machines_updated_at
    BEFORE UPDATE ON portal_machines
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE IF NOT EXISTS portal_machine_users (
    machine_id      UUID NOT NULL REFERENCES portal_machines(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    permissions     TEXT[] NOT NULL DEFAULT '{}',
    added_by        UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    first_opened_at TIMESTAMPTZ,
    PRIMARY KEY (machine_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_portal_machine_users_user ON portal_machine_users (user_id);

CREATE TRIGGER trg_portal_machine_users_updated_at
    BEFORE UPDATE ON portal_machine_users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE IF NOT EXISTS portal_snapshots (
    machine_id UUID NOT NULL REFERENCES portal_machines(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    state      TEXT NOT NULL CHECK (state IN ('pending', 'present')),
    PRIMARY KEY (machine_id, name)
);

CREATE TABLE IF NOT EXISTS account_setup_tokens (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    purpose    TEXT NOT NULL CHECK (purpose IN ('invite')),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_account_setup_tokens_user ON account_setup_tokens (user_id);

-- manage:portal, built-in Admin only: handing a machine to a customer is a
-- staff decision, so a custom role is given it on purpose.
INSERT INTO permissions (id, action, resource, description) VALUES
    (gen_random_uuid(), 'manage', 'portal', 'Manage the self-service portal: hand machines over and set its settings')
ON CONFLICT (action, resource) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT 'a0000000-0000-0000-0000-000000000001'::uuid, p.id
FROM permissions p
WHERE p.resource = 'portal' AND p.action = 'manage'
ON CONFLICT DO NOTHING;
