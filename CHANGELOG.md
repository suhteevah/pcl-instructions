# Changelog

What an operator sees change when they upgrade this module, newest release
first. `version:` in `module.yaml` is the newest heading below.

Write the entry in the same change as the code. One bullet per behaviour a
person outside this repository can observe: a route, a setting, a screen, a
refusal. Name the route and the setting key, never a function or a file.

## 0.1.3 - 2026-12-07

### Added

- "What you're making": a part whose cover was chosen in Parts shows that picture as a small thumbnail beside each of its PDFs on the Instructions page, and in the viewer's top bar, where a tap opens it larger. A part with no chosen cover shows no picture; there is no fallback to another file of the part.
- `GET /documents` answers an optional `cover` (`storage`, `path`) on each document: the picture chosen as the part's cover in Parts, when it is a `.png`, `.jpg`, `.jpeg` or `.webp` file of the part's newest version. It is absent otherwise. The picture is read through the core's storage route, like the PDF.

### Changed

- The first `GET /documents` after the upgrade reads every part from Parts once more, so covers chosen earlier are picked up.

## 0.1.2 - 2026-11-29

### Fixed

- Pinch zoom on phones and tablets is smooth: the page scales while you pinch and redraws once when you let go.

## 0.1.1 - 2026-11-29

Source licence is now MIT.

### Fixed

- Turning a page in the viewer (keys, buttons, swipe, jump to page, outline) now starts the new page at its top instead of at the scroll offset the last page was left at.
- `GET /documents` and `GET /positions` no longer answer `instructions/STORE_FAILED` on a catalogue with more parts than the database takes as parameters of one statement.
- A blank `count` on the Continue reading card means the default, 5, not 1.
- A `PUT /positions/{part_id}/{file_name}` with a malformed body answers a fixed sentence in `detail` instead of the JSON decoder's text.

### Changed

- A person's sync with Parts is reused for 30 seconds by `GET /documents`, `GET /positions` and the viewer's lookup, so a search keystroke, a page of the list or the card no longer reads the whole catalogue again. A part added in Parts shows within 30 seconds.

### Documentation

- The setting `debug` puts the module's process log at debug level. The browser's verbose lines are a separate toggle: `?debug=1` turns it on, `?debug=0` off, kept in localStorage under `pcl-instructions:debug`.
- The error codes the routes answer are `instructions/<NAME>`.
- The release carries `THIRD_PARTY_NOTICES.md` (as `ui/THIRD_PARTY_NOTICES.md` in the bundle), and the README says how the Prusa Connect SDK's licence relates to a release binary.

## 0.1.0 - 2026-11-29

### Added

- Instructions: a page of its own, with a sidebar entry, listing the PDFs kept in Parts with search. `GET /documents` serves the index.
- A viewer that renders a PDF in the browser from Parts, with page turning, an outline, jump to page and touch gestures for phone and tablet. No copy of a PDF is stored.
- Reading positions, per person and per file, restored on reopen: `GET /positions`, `PUT /positions/{part_id}/{file_name}` and `DELETE /positions/{part_id}/{file_name}`. No route returns another person's position.
- The Continue reading dashboard card, with the setting `count` (1 to 10, default 5).
- The setting `debug` puts the module's process log at debug level.
- When Parts is unavailable the page says so and the routes answer `instructions/PARTS_UNAVAILABLE` (503).
- `GET /instructions` answers one line and the principal the host authorized; the setting `message` sets the line.
