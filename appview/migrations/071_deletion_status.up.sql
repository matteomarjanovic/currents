ALTER TABLE pds_wipe
    ADD COLUMN receipt uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    ADD COLUMN needs_auth boolean NOT NULL DEFAULT false;
