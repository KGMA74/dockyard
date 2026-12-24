-- A robot without a secret: it signs in with a short-lived token from an
-- OpenID Connect issuer (GitHub Actions, Keycloak…) whose claims match.
-- '' for a robot that has a secret.
ALTER TABLE robots ADD COLUMN identity TEXT NOT NULL DEFAULT '';
