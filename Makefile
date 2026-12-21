# Builds and checks Relay. Run "make" to see what is here.

# Go 1.27 targets macOS 13. The C parts of the window are built for the same
# release, which keeps the linker from warning about a mismatch. The checks
# also run on Linux, whose compiler does not know these settings.
ifeq ($(shell uname -s),Darwin)
export MACOSX_DEPLOYMENT_TARGET := 13.0
export CGO_CFLAGS := -mmacosx-version-min=13.0
# Wails' window and its notifications are both Objective-C, so the linker is
# given -lobjc twice. That is harmless, and the warning about it is turned off.
export CGO_LDFLAGS := -mmacosx-version-min=13.0 -Wl,-no_warn_duplicate_libraries
endif

WAILS := $(shell go env GOPATH)/bin/wails3
APP := bin/Relay.app

.PHONY: help app app-only run check test window test-ci window-ci bindings frontend preview release clean

help: ## Show this list
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/^([a-z-]+):.*## (.*)/  make \1\t\2/'

bindings: ## Generate the window's TypeScript bindings from the Go services
	$(WAILS) generate bindings -ts -d frontend/bindings ./cmd/relay-desktop

# The build tools are installed again only when the lock file changes.
frontend/node_modules/.package-lock.json: frontend/package-lock.json
	cd frontend && npm ci --no-audit --no-fund
	@touch $@

frontend: bindings frontend/node_modules/.package-lock.json ## Check and build the window's pages into frontend/dist
	cd frontend && npm run build

preview: frontend/node_modules/.package-lock.json ## Build the window with demo data into frontend/dist-preview, for a browser
	cd frontend && npm run preview

app: frontend app-only ## Build bin/Relay.app

app-only:
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Helpers $(APP)/Contents/Resources
	@go build -tags production -trimpath -o $(APP)/Contents/MacOS/Relay ./cmd/relay-desktop & p1=$$!; \
	go build -trimpath -o $(APP)/Contents/Helpers/relay ./cmd/relay & p2=$$!; \
	s1=0; wait $$p1 || s1=$$?; s2=0; wait $$p2 || s2=$$?; \
	test $$s1 -eq 0 && test $$s2 -eq 0
	@version=$$(sh scripts/release.sh app-version); \
	sed "s/__VERSION__/$$version/g" build/Info.plist > $(APP)/Contents/Info.plist
	cp frontend/assets/icon/Relay.icns $(APP)/Contents/Resources/Relay.icns
	# Signing refuses files that carry extended attributes.
	xattr -cr $(APP)
	codesign --force --sign - $(APP)/Contents/Helpers/relay
	codesign --force --sign - $(APP)

run: app ## Build the app and open it
	open $(APP)

check: bindings frontend/node_modules/.package-lock.json ## Format, vet and type checks
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...
	go vet -tags wailsproof ./tests/wailsproof/
	go vet -tags appsmoke ./tests/appsmoke/
	cd frontend && npx tsc
	@# The browser preview has its own stand-in for every service. Building it shows when one is missing.
	cd frontend && npm run preview >/dev/null

test: ## Run the Go tests
	go test -race -count=1 ./...

window: ## Run the tests that drive the real window, hidden
	RELAY_PROOF_WAILS=1 go test -count=1 ./tests/appsmoke/ ./tests/wailsproof/

# CI runs the tests through these two. A test that skips fails the run unless
# tests/ci lists it, and the order is shuffled so no test leans on another.
SKIPS := tests/ci/skips-test.txt
test-ci: ## Run the Go tests as CI does: shuffled, and nothing may skip unlisted
	sh scripts/ci-test.sh $(SKIPS) -race -count=1 -shuffle=on ./...

window-ci: ## Run the window tests as CI does: nothing may skip unlisted
	RELAY_PROOF_WAILS=1 sh scripts/ci-test.sh tests/ci/skips-window.txt -count=1 ./tests/appsmoke/ ./tests/wailsproof/

release: ## Build and publish a release from main (optional VERSION=0.2.0, DRY_RUN=1)
	sh scripts/trigger-release.sh

clean: ## Remove what the build made
	rm -rf bin frontend/dist/assets frontend/dist/index.html frontend/bindings
