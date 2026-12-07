-- SPDX-License-Identifier: MIT

-- The picture a person chose in Parts to stand for a part (its cover), kept on
-- each of the part's docs: the storage and path of an image file of the newest
-- version, or empty when nobody chose one or the choice is not an image.
--
-- Every part is marked unread (version -1), so the next sync reads each one
-- again and picks up a cover chosen before this migration ran.

ALTER TABLE docs ADD COLUMN cover_storage TEXT NOT NULL DEFAULT '';
ALTER TABLE docs ADD COLUMN cover_path TEXT NOT NULL DEFAULT '';
UPDATE indexed_parts SET version = -1;
