# Instructions

A Prusa Connect Local module that reads the PDFs kept in the Parts module of
the host, in the browser, and remembers where each person stopped. It has two
halves: a Go process (`main.go`, `internal/`) and a Svelte bundle (`ui/`).

It never stores a copy of a PDF and never asks the server to serve one inline.
pdf.js, its worker, cmaps and standard fonts ship in the bundle, so nothing is
fetched from a CDN at runtime. A reading position belongs to its person only.

Its namespace is `com.github.aux.suhteevah.pcl-instructions`, derived by the
host from the repository address `github.com/suhteevah/pcl-instructions`.

## What it does

- An **Instructions** page (sidebar entry) lists the PDFs Parts holds and
  searches them.
- A viewer opens one PDF: page turning, an outline, jump to page, and touch
  gestures for phone and tablet. The PDF is fetched from Parts and rendered
  in the browser.
- Each person's reading position is saved per file and restored on reopen.
- A **Continue reading** dashboard card lists what a person was last reading.
- If Parts is missing or refuses, the page says so and nothing else breaks.

Routes (see `openapi.json`): `GET /documents`, `GET /positions`,
`PUT` and `DELETE /positions/{part_id}/{file_name}`, and the scaffold's
`GET /instructions`.

## Install

Parts (`com.github.aux.prusa3d.parts`) is suggested, not required.

From a release directory holding `module.yaml`, the binary
`instructions_<GOOS>_<GOARCH>` and `ui/`, or a `.tar.gz` of those three
entries (name them explicitly; an archive holding `./` is refused):

```bash
prusa-connect module add github.com/suhteevah/pcl-instructions@0.1.2 -from <dir or .tar.gz> -approve
```

Then restart the core so it reads the new declaration. Without `-approve` the
declaration is written switched off and the command prints what the module
asked for. `prusa-connect module list` shows it; `module remove` takes it out.

## Build from source

Needs Go 1.26.11+, Node 22.12+ and pnpm. The module builds against a checkout
of the Prusa Connect core, for the Go SDK and for the UI packages.

1. Check the core out next to this repository, so that `../prusa-connect`
   exists. `ui/pnpm-workspace.yaml` links the UI packages from there.
2. Nothing to edit if the core sits beside this repository: `go.mod` replaces
   the SDK with `../prusa-connect/sdk`. A core elsewhere means editing that
   `replace` line (keep the edit out of commits you share).
3. `make check` runs the gate. `CORE` defaults to `../prusa-connect`;
   `make check CORE=<path>` points it at another checkout.

```bash
make check      # go vet, go test, the typed client, then UI lint, format, svelte-check, tests and build
sh install.sh   # build for this machine and install into the demo data of the core checkout
```

`install.sh` reads the core checkout from `CHECKOUT`, `../prusa-connect` by
default: `CHECKOUT=<path> sh install.sh`.

A release for another host is the bundle (`ui/dist`, which already holds
`module.yaml` and `ui/`) plus the binary, for example:

```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o ui/dist/instructions_linux_amd64 .
```

There is no CI; `make check` is the gate, with a frozen lockfile. Tests that
need Postgres read the variable the scaffold's dbtest names, set in the shell
only.

## Settings

| key | type | default | what it does |
| --- | --- | --- | --- |
| `message` | string | `Instructions is serving.` | the line `GET /instructions` answers with |
| `debug` | bool | `false` | puts the module's process log at debug level |

The Continue reading card has one setting, `count` (1 to 10, default 5).

The browser half has a verbose toggle of its own, separate from `debug`:
open any page of the module with `?debug=1` to turn it on and `?debug=0` to
turn it off. It is kept per browser in localStorage under
`pcl-instructions:debug`, so it works from a phone with no console open.

```yaml
resources:
  sink:
    instructions:
      config:
        debug: true
```

## Who sees what

The index of documents is shared: every person's `GET /documents` brings the
one index in step with Parts. Reading positions are per person, kept under the
person the host named, and no route returns or deletes another person's.

Parts has no per-person visibility today, so the index is the same for all of
them and only the positions differ. A person the host refuses view on Parts is
answered `instructions/PARTS_UNAVAILABLE` (503).

## Errors

An error has a `code` and an English `title`. Check the `code`. The routes
answer five codes, each `instructions/<NAME>`: `instructions/INVALID`,
`instructions/NOT_FOUND`, `instructions/PARTS_UNAVAILABLE`,
`instructions/NO_PRINCIPAL` and `instructions/STORE_FAILED`.
`internal/routes/codes.go` lists them and `openapi.json` documents each on the
routes that raise it. A path the process does not serve at all answers the
namespaced `com.github.aux.suhteevah.pcl-instructions` `ROUTE_NOT_FOUND`, from
`faults.go`. The page shows an error through `describeFault`,
which looks up the translation and falls back to the English title.

## Layout

| path | purpose |
| --- | --- |
| `module.yaml` | the manifest: kind, version, settings, and the `ui` block with what the bundle may register |
| `main.go`, `faults.go` | the process: handshake, lifecycle, settings, routes |
| `internal/` | `routes`, the `store` of documents and positions, the `parts` client, `dbtest` |
| `migrations/` | the database schema of the module |
| `openapi.json` | the fragment describing the routes |
| `client/` | the typed client generated from it; `make check` holds it to the fragment |
| `ui/src/` | the bundle: `instructions-page/`, `viewer/`, `cards/`, `locales/en.json` |
| `install.sh` | build and install into a core checkout |
| `CHANGELOG.md` | what an operator sees change on upgrade |
| `THIRD_PARTY_NOTICES.md` | the licences of the third-party code a release ships |

Every text a person reads is a key in `ui/src/locales/en.json`, read with
`host.t('<key>')`. `contributes` in `module.yaml` is the whole of what the
bundle may register; a `host.register` call it does not declare is refused and
the host drops the module. Regenerate the client after changing the fragment:

```bash
prusa-connect-generate-client-sdk -module \
  -document openapi.json -namespace com.github.aux.suhteevah.pcl-instructions \
  -name instructions-client -out ./client
```

## Troubleshooting

| what you see | what it means |
| --- | --- |
| `module add` refuses the release | the layout is wrong: `module.yaml` at the root, the entry at `ui/index.js`, the binary beside them |
| the module is listed and switched off | `module add` ran without `-approve` |
| the sidebar entry is missing | the app refused the bundle; the browser console names the registration |
| a screen shows a key instead of a sentence | the key is missing from `ui/src/locales/en.json` |
| a change does not show | the module was not installed again, or the core not restarted |

## Licence

The source in this repository is MIT. See `LICENSE`; source files carry
an SPDX header.

It builds against the Prusa Connect SDK, which is licensed OCL v1.1 + Micro v1
+ NoSaaS v1 + SWAtt v1 by Prusa Research a.s. A release binary statically
links that SDK, so a distributed binary includes code under those terms as
well as this module's. Some files here (`internal/dbtest`, `client/`, the
skeleton of `main.go` and `faults.go`, and the text of `install.sh`) were first
written by the core's module generator, and may carry the generator's licence
terms as well as this repository's.

Built on Prusa Connect by Prusa Research a.s.

`THIRD_PARTY_NOTICES.md` lists the third-party code a release ships (pdf.js, which stays Apache-2.0,
Lucide icons, Tailwind CSS's generated styles and the Go dependencies) with
each licence text. A build copies it into the bundle as
`ui/THIRD_PARTY_NOTICES.md`.

The four files under `migrations/` keep the `SPDX-License-Identifier:
Apache-2.0` line they first shipped with. The host records each applied
migration's checksum and refuses a module whose migration bytes change, so
that line cannot be edited. They are offered under MIT like the rest of this
repository, as well as Apache-2.0.

## Screenshots

![Instructions list](docs/screenshots/list.jpg)

![Viewer](docs/screenshots/viewer.jpg)
