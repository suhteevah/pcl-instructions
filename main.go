// SPDX-License-Identifier: MIT

// Command instructions is a module with both halves: this process, which serves
// the routes in internal/routes, and a browser bundle under ui/, which draws on
// them.
//
// # The routes
//
//	GET /documents, GET /positions, PUT and DELETE /positions/{part_id}/{file_name}
//	GET /instructions   the line this module answers with, and who the host says is asking
//
// The path is relative to the mount, so a caller reaches it at
// /api/v1/modules/com.github.aux.suhteevah.pcl-instructions/instructions. The host decides who may call it
// and then makes the call: view_resource on the instance for a read,
// operate_resource for a write. This process checks no permission and holds no
// grant.
//
// # Settings
//
// module.yaml declares every setting this module reads, each with its type, its
// default and one sentence saying what it controls. The host merges the
// operator's config block over those defaults and sends the result on
// plugin.configure before the first request arrives. Nothing here reads an
// environment variable: a setting an operator cannot see in the manifest is a
// setting nobody can find.
//
// # Errors
//
// faults.go lists every error code of this module. The module answers a
// request it cannot serve with one of those codes and its English title. It
// never answers with a sentence alone, because a caller cannot check one.
//
// # Installing it
//
//	sh install.sh
//
// README.md says what that runs and why every change is a new install.
package main

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"

	// The two drivers the database may need. sdk/moduledb imports none.
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"

	"github.com/prusa3d/prusa-connect/sdk/extension"
	"github.com/prusa3d/prusa-connect/sdk/fault"
	"github.com/prusa3d/prusa-connect/sdk/moduledb"
	"github.com/prusa3d/prusa-connect/sdk/routesapi"
	"github.com/prusa3d/prusa-connect/sdk/wire"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"

	"github.com/suhteevah/pcl-instructions/internal/parts"
	instroutes "github.com/suhteevah/pcl-instructions/internal/routes"
	"github.com/suhteevah/pcl-instructions/internal/store"
)

// What this child reports when the host asks it what it is. The name is the
// manifest's, and the host holds the two to each other.
const (
	name    = "instructions"
	release = extension.Version("0.1.1")
)

// defaultMessage is the line the route answers with when the operator sets
// nothing. It is the default of the `message` setting in module.yaml, and the
// two are the same words on purpose: what the manifest publishes is what this
// code does when nobody overrides it. TestTheManifestPublishesTheCodesDefault
// holds them together.
const defaultMessage = "Instructions is serving."

// Settings is what an operator writes under this instance's config block. The
// host merges it over the defaults module.yaml declares and sends the result on
// plugin.configure. A key this struct does not carry refuses the start, so a
// typo is found before a request is.
type Settings struct {
	// Message is the line GET /instructions answers with.
	Message string `json:"message"`
	// Debug puts this process's log level at debug. The UI's own per-page
	// render lines have a toggle of their own in the browser.
	Debug flag `json:"debug"`
}

// flag is a bool setting. The host sends a manifest bool as the text the
// manifest writes ("true" or "false"); a JSON bool is read too.
type flag bool

// UnmarshalJSON reads "true", "false", true or false. Anything else refuses
// the configure, the way an unknown key does.
func (f *flag) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		parsed, perr := strconv.ParseBool(text)
		if perr != nil {
			return fmt.Errorf("debug: %w", perr)
		}

		*f = flag(parsed)

		return nil
	}

	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return fmt.Errorf("debug: %w", err)
	}

	*f = flag(b)

	return nil
}

// applyLogLevel puts the default logger at debug when the setting asks for
// it and back at info when it does not. The default handler is the one this
// process logs through, so its level is the process's.
func applyLogLevel(s Settings) {
	level := slog.LevelInfo
	if s.Debug {
		level = slog.LevelDebug
	}

	slog.SetLogLoggerLevel(level)
	slog.Debug("log level set", "debug", bool(s.Debug))
}

// held is the settings this module is running on. It is an atomic value because
// plugin.configure is answered on the wire goroutine and the routes are served
// on others.
//
//nolint:gochecknoglobals // the one piece of state this skeleton has.
var held atomic.Pointer[Settings]

// settings is what this module is running on: what the host sent, or the
// defaults this code holds when the host sent nothing.
func settings() Settings {
	if current := held.Load(); current != nil {
		return *current
	}

	return Settings{Message: defaultMessage}
}

// openAPI is the fragment describing the route, with every path relative to
// the mount. The host holds it to routesapi.ParseFragment at launch and serves
// it rebased under the namespace, which is what cmd/generate-client-sdk reads
// to type this module's surface.
//
//go:embed openapi.json
var openAPI []byte

// migrations is the schema, one directory per engine, because the operator
// chooses the engine.
//
//go:embed migrations/sqlite/* migrations/postgres/*
var migrations embed.FS

// schema is what sdk/moduledb applies.
//
//nolint:gochecknoglobals // a fixed description of the embedded files.
var schema = moduledb.Schema{Migrations: migrations}

// errNoDatabase refuses a start without a database grant: the module has
// nowhere to keep a reading position.
var errNoDatabase = errors.New("the operator granted this module no database. Approve its needs.database request")

// opened is the database plugin.configure opened and the store over it. A
// second configure replaces them, and the shutdown closes them.
type opened struct {
	db    *sql.DB
	store *store.Store
}

//nolint:gochecknoglobals // the one piece of state besides the settings.
var data atomic.Pointer[opened]

// catalogue is the client that calls Parts through the host's routes.call. It
// is set once the session exists.
//
//nolint:gochecknoglobals // the session is built after the methods, so the routes read it here.
var catalogue atomic.Pointer[parts.Client]

// closeOpened closes the database a configure or a shutdown replaced.
func closeOpened(old *opened) {
	if old == nil {
		return
	}

	if err := old.db.Close(); err != nil {
		slog.Warn("close the database", "error", err)
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		os.Exit(1)
	}
}

// run writes the handshake line and then serves frames until the host closes
// the channel.
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	line, err := wire.Handshake{
		Protocol: wire.ProtocolMajor,
		MinMinor: wire.MinMinor,
		MaxMinor: wire.MaxMinor,
		Address:  wire.StdioAddress,
	}.Line()
	if err != nil {
		return fmt.Errorf("render the handshake: %w", err)
	}

	if _, err = os.Stdout.WriteString(line); err != nil {
		return fmt.Errorf("write the handshake: %w", err)
	}

	// The method set is filled after the session exists, because the Parts
	// client calls the host's routes.call on it.
	serves := wirerpc.Methods{}

	conn, err := wirerpc.NewConn(stdio{}, wirerpc.Options{Role: wirerpc.RoleChild, Methods: serves})
	if err != nil {
		return fmt.Errorf("build the session: %w", err)
	}

	catalogue.Store(parts.NewClient(conn, slog.Default()))
	defer func() { closeOpened(data.Swap(nil)) }()

	maps.Copy(serves, methods())

	// The pid is here because the host's log is the only place a person sees
	// this process. Nothing on the wire carries it.
	fmt.Fprintf(os.Stderr, "%s %s is serving on stdio as pid %d\n", name, release, os.Getpid())

	if err = conn.Serve(ctx); err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	return nil
}

// methods is the lifecycle set every child answers, plus the one call that
// carries this module's own HTTP surface.
func methods() wirerpc.Methods {
	return wirerpc.Methods{
		wirerpc.MethodInfo: func(context.Context, wirerpc.Call) (any, error) {
			return routesapi.Describe(
				wirerpc.Info{
					Name:     name,
					Version:  release,
					Contract: wirerpc.Contract,
					// Naming the call is what asks the host for the settings. A
					// module that names none is never configured.
					Serves: []wirerpc.Method{wirerpc.MethodConfigure},
				}, openAPI)
		},
		// The settings the host merged from module.yaml's defaults and this
		// instance's config block, and the database the operator granted. The
		// database is opened and migrated here, so the module reports ready
		// only on a schema it has applied.
		wirerpc.MethodConfigure: wirerpc.ConfigureReporting(
			func(ctx context.Context, sent Settings, grants wirerpc.Grants) (wirerpc.Configured, error) {
				if sent.Message == "" {
					sent.Message = defaultMessage
				}

				// First, so opening the database below logs at the level
				// the operator asked for.
				applyLogLevel(sent)

				if grants.Database == nil {
					return wirerpc.Configured{}, errNoDatabase
				}

				db, report, err := moduledb.Open(ctx, *grants.Database, schema)
				if err != nil {
					// The cause first: the host shows this line where it may
					// be cut short. The grant's String leaves the password out.
					return wirerpc.Configured{}, fmt.Errorf("%w (the database is %s)", err, grants.Database)
				}

				held.Store(&sent)
				closeOpened(data.Swap(&opened{db: db, store: store.Open(db).WithLogger(slog.Default())}))

				fmt.Fprintf(os.Stderr, "%s keeps its data in %s at schema version %d\n",
					name, grants.Database, report.Version)

				return wirerpc.Configured{Database: report.State()}, nil
			}),
		wirerpc.MethodShutdown: func(context.Context, wirerpc.Call) (any, error) {
			fmt.Fprintf(os.Stderr, "%s was asked to stop\n", name)

			closeOpened(data.Swap(nil))

			return nil, nil
		},
		routesapi.MethodServe: routesapi.Serve(routes()),
	}
}

// routes is the surface this module serves, written as any Go program writes
// one. The paths carry no prefix: /instructions here is
// /api/v1/modules/com.github.aux.suhteevah.pcl-instructions/instructions to a caller.
func routes() http.Handler {
	mux := http.NewServeMux()

	// The documents and positions routes. The store and the Parts client are
	// read at each request: plugin.configure opens the one after these routes
	// are built.
	documents := instructionsRoutes()

	for _, pattern := range []string{"/documents", "/positions", "/positions/"} {
		mux.Handle(pattern, documents)
	}

	mux.HandleFunc("GET /instructions", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]any{
			"message": settings().Message,
			// Who the host says is calling. It is the host's answer and not a
			// header this process trusted.
			"principal": routesapi.PrincipalOf(r),
		})
	})

	// Everything else is this module's own refusal. It carries the code from
	// faults.go and names the path, which is what proves the group prefix was
	// taken off before the request arrived.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		refuse(w, r, RouteNotFound.
			New("this module serves no route at "+r.URL.Path).
			With(fault.StringParam("path", r.URL.Path)))
	})

	return mux
}

// instructionsRoutes is the documents and positions routes, over the store and
// the Parts client as they are when a request arrives.
func instructionsRoutes() http.Handler {
	return instroutes.New(instroutes.Deps{
		Store: func() *store.Store {
			if o := data.Load(); o != nil {
				return o.store
			}

			return nil
		},
		Source: func() parts.PartsSource {
			// A nil *parts.Client inside the interface would not read as nil.
			if c := catalogue.Load(); c != nil {
				return c
			}

			return nil
		},
		Log: slog.Default(),
	})
}

// answer writes one JSON body, which is every route above.
func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(body)
}

// stdio is the pair the host handed over. Close shuts the reading half, which
// is what ends a session whose host has gone quiet.
type stdio struct{}

func (stdio) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdio) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdio) Close() error                { return os.Stdin.Close() }
