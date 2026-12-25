-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Adds service users: accounts of auth_source 'service', which programs use through API
-- keys and which nobody signs in to. No existing row changes; both constraints hold for
-- every one, as no account has that source yet.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_auth_source_check;
ALTER TABLE users ADD CONSTRAINT users_auth_source_check
    CHECK (auth_source IN ('local', 'ldap', 'oidc', 'service'));

-- A service user has no password, no second factor and no directory or SSO link. Its name is
-- kept in email and never holds an @, so no email address (an invite's, a directory's or a
-- provider's) names it. A directory account with no mail attribute is known by its login name,
-- which can be the same; the two never merge, and the name goes to whoever had it first.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_service_no_sign_in;
ALTER TABLE users ADD CONSTRAINT users_service_no_sign_in CHECK (
    auth_source <> 'service'
    OR (password_hash = '' AND totp_secret IS NULL AND oidc_subject = ''
        AND ldap_config_id IS NULL AND position('@' IN email) = 0));
