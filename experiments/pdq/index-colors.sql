\set ON_ERROR_STOP on
\timing on
SET maintenance_work_mem='256MB';
CREATE INDEX IF NOT EXISTS idx_image_color_cells ON image_color (
  ((floor((lab::real[])[2]/4)::int * 128 + floor((lab::real[])[3]/4)::int) * 32
    + floor((lab::real[])[1]/4)::int)
) INCLUDE (lab, image_id) WHERE fraction >= 0.05;
CREATE EXTENSION IF NOT EXISTS cube;
CREATE INDEX IF NOT EXISTS idx_image_color_cube ON image_color USING gist (cube(lab::real[]::double precision[]));
ANALYZE image_color;
