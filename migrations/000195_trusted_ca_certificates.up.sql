-- Automatic in-place upgrade — no manual steps, no operator action required.
-- The CA certificates an administrator imports (Admin > Trusted CAs). Nexara trusts them beside
-- the system's on every TLS connection it opens. A certificate is public, so none is encrypted;
-- what it says of itself (subject, issuer, validity) is read from it, never stored beside it.
CREATE TABLE IF NOT EXISTS trusted_ca_certificates (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    certificate_pem TEXT NOT NULL,
    fingerprint     TEXT NOT NULL UNIQUE, -- SHA-256 of the DER, AA:BB:…
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
