-- Automatic in-place upgrade — no manual steps, no operator action required.
-- A portal customer's password-reset link is stored beside the invite links, in
-- account_setup_tokens, with purpose 'reset': this widens the purpose check to
-- allow it, and adds auth_epoch, the account's users.auth_epoch when a reset link
-- was issued (a link works only while the account's epoch has not moved since:
-- a password change, a sign-out everywhere, a deactivation or an earlier reset
-- ends it). Every existing row is an invite, which the wider check accepts and
-- which never reads the new column, so its default 0 changes nothing. The
-- statements that read a link name its purpose (queries/portal_accounts.sql), so
-- an invite link never resets a password and a reset link never sets a first one.
-- One transaction: interrupted, it applied whole or not at all, and running it
-- again is safe.
ALTER TABLE account_setup_tokens DROP CONSTRAINT IF EXISTS account_setup_tokens_purpose_check;
ALTER TABLE account_setup_tokens ADD CONSTRAINT account_setup_tokens_purpose_check
    CHECK (purpose IN ('invite', 'reset'));
ALTER TABLE account_setup_tokens ADD COLUMN IF NOT EXISTS auth_epoch BIGINT NOT NULL DEFAULT 0;
