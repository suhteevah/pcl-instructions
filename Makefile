# SPDX-License-Identifier: MIT
#
# `make check` is the gate: there is no CI. It runs the Go checks and the UI
# checks and builds the bundle. Tests that need Postgres read the variable the
# scaffold's dbtest names, set in the shell and never written to a file.
# pnpm and vitest wait on a terminal when CI is unset, which hangs the gate when
# make runs without one. CI=true keeps them from asking anything.
export CI = true

# The core checkout the typed client is generated from.
CORE ?= ../prusa-connect
NAMESPACE = com.github.aux.suhteevah.pcl-instructions

.PHONY: check check-go check-client check-ui
check: check-go check-client check-ui

check-go:
	go vet ./...
	go test ./...

# The client is what openapi.json generates, its types match it, and it builds.
check-client:
	cd $(CORE) && go run ./cmd/generate-client-sdk -module -check 		-document $(CURDIR)/openapi.json -namespace $(NAMESPACE) -name instructions-client -out $(CURDIR)/client
	cd client && pnpm install --frozen-lockfile && pnpm run generate:types && git diff --exit-code src/generated/ 		&& pnpm run build

check-ui:
	cd ui && pnpm install --frozen-lockfile && pnpm run check && pnpm run build
