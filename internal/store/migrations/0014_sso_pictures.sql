-- Profile pictures from single sign-on. picture_url is the address the
-- identity provider gives in a claim (OIDC "picture" by default), refreshed at
-- every SSO sign-in; '' shows initials. picture_claim names that claim;
-- '' turns pictures off for providers that send none or send something else.

ALTER TABLE users ADD COLUMN picture_url TEXT NOT NULL DEFAULT '';
ALTER TABLE oidc_settings ADD COLUMN picture_claim TEXT NOT NULL DEFAULT 'picture';
