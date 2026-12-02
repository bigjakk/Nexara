-- Automatic in-place upgrade — no manual steps, no operator action required.
-- pbs_servers gains the instance id PBS reports (GET /nodes/localhost/identity, derived from the
-- server's machine id), which the collector fills on its next pass; two registrations of one PBS
-- then show the same id. Every existing row gets '' ("not read yet"), which is what a PBS older
-- than 4.1.10 keeps, so nothing is rewritten or dropped and no value is derived from another column.
-- Matches no CLAUDE.md "Upgrade safety" trigger: the column is new, NOT NULL with a DEFAULT, and
-- an older replica still running during a rolling restart ignores it. If interrupted, the
-- transaction rolls back and the next start retries.
ALTER TABLE pbs_servers ADD COLUMN IF NOT EXISTS instance_id TEXT NOT NULL DEFAULT '';
