-- Keep the tail of ffmpeg's output of the latest attempt of a job, so a
-- failed job can be diagnosed after its work directory is gone
-- (DESIGN-PLATFORM.md 9.4). Returned by QueryJob / QueryJobList with
-- IncludeFfmpegLog=true.

ALTER TABLE mps_jobs ADD COLUMN ffmpeg_log TEXT NOT NULL DEFAULT '';
