-- Additive, run separately from the service deployment.
\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout='3s';
CREATE EXTENSION IF NOT EXISTS cube;
\ir ../../../appview/image_features.sql
\ir ../../../appview/pdq.sql
COMMIT;
