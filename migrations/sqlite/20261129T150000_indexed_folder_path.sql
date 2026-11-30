-- SPDX-License-Identifier: Apache-2.0

-- The folder path an indexed part was last read under. Renaming or moving a
-- folder does not change the parts in it, so the index compares this with the
-- catalogue's folders on every sync.

ALTER TABLE indexed_parts ADD COLUMN folder_path TEXT NOT NULL DEFAULT '';
