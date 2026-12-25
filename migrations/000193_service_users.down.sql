-- The older version knows no service users. They are kept, deactivated, as local accounts
-- with no password: their history stays, and no API key of theirs works until an
-- administrator activates the account again. Upgrading again leaves them as they are then:
-- deactivated local accounts, whose names stay taken until they are deleted.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_service_no_sign_in;
UPDATE users SET auth_source = 'local', is_active = false WHERE auth_source = 'service';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_auth_source_check;
ALTER TABLE users ADD CONSTRAINT users_auth_source_check
    CHECK (auth_source IN ('local', 'ldap', 'oidc'));
