.PHONY: build test sidecar-test fe-build fe-test run dev dev-ui tidy docker-dev docker-dev-down

tidy:
	cd backend && go mod tidy

test:
	cd backend && go test ./...

fe-test:
	cd ui && npm run test

# The align sidecar's own logic, without its ML stack; a step of check.
sidecar-test:
	./scripts/sidecar-test.sh

# vite builds into backend/web/dist and does not empty it (emptyOutDir: false): the old hashed bundles would be
# embedded too.
fe-build:
	find backend/web/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
	cd ui && npm ci && npm run build

build: fe-build
	cd backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/trick77/ship/kit/version.Version=$$(git rev-parse --short HEAD 2>/dev/null || echo dev)" -o ../bin/music ./cmd/music

run:
	cd backend && go run ./cmd/music

# Everyday local dev — no container runtime. The store is an in-process SQLite
# file and karaoke is off unless BACKEND_ALIGN_URL is set, so nothing here needs
# Docker/OrbStack. BACKEND_SESSION_SECRET is the one hard requirement the binary
# has, and this fills it with a throwaway so `make dev` just starts; export your
# own first and that wins. Do NOT source .env for this — its paths (/data/...)
# are the container's, and the Go binary never reads that file anyway.
dev:
	cd backend && BACKEND_SESSION_SECRET=$${BACKEND_SESSION_SECRET:-dev-secret} go run ./cmd/music

# The Vite dev server, proxying /api to :8080 (ui/vite.config.ts). Run alongside
# `make dev` in a second shell; use this rather than `make fe-build` while
# iterating, so the UI hot-reloads instead of needing a Go rebuild to be served.
dev-ui:
	cd ui && npm run dev

docker-dev:
	docker compose -f compose.dev.yaml up --build --remove-orphans

docker-dev-down:
	docker compose -f compose.dev.yaml down

# ship:begin (owned by ship init)
# The gate: everything CI checks, configured in ship.yaml. ship's branch stable (the newest master its CI passed), as
# the pre-push hook and the workflows run it: its sha asked of GitHub (a proxy lags on @stable). A local ship:
# SHIP_CMD=<go-installed binary>, one name for here and the hook, so make check and the push gate never run different
# ships.
# Exactly refs/heads/stable (ls-remote matches by suffix), a 40-hex sha or nothing runs, as in the workflows.
SHIP_CMD ?= sha=$$(git ls-remote https://github.com/trick77/ship refs/heads/stable | \
		awk '$$2 == "refs/heads/stable" { print $$1 }'); \
	echo "$$sha" | grep -Eqx '[0-9a-f]{40}' || \
		{ echo "cannot resolve ship's stable on GitHub: '$$sha' (git ls-remote, error above)"; exit 1; }; \
	go run github.com/trick77/ship@$$sha

.PHONY: check hooks lint

check:
	$(SHIP_CMD) check

hooks:
	$(SHIP_CMD) hooks

# Quick lint while editing, at the version check runs.
lint:
	$(SHIP_CMD) lint
# ship:end
