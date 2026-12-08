ALTER TABLE stations ADD COLUMN credentials_rotated_at TIMESTAMPTZ;
ALTER TABLE stations ADD COLUMN credentials_revoked_at TIMESTAMPTZ;
-- When set, any connection that was opened BEFORE this moment gets closed by the gateway
ALTER TABLE stations ADD COLUMN kick_requested_at      TIMESTAMPTZ;