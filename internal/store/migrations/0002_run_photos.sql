-- 0002_run_photos: optional photo evidence for a run.
--
-- The image itself lives on disk (SC25K_PHOTOS_DIR, default <db dir>/photos);
-- this column holds its file name, or '' when the run has no photo.
ALTER TABLE runs ADD COLUMN photo TEXT NOT NULL DEFAULT '';
