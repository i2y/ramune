.PHONY: all build build-cli build-toolchain build-ekuma fmt fmt-check vet test test-jsc test-ekuma test-downstream test-wpt ci bench bench-go clean sync-tsgo sync-tsgo-pinned sync-rslint sync site tui-gifs

all: ci

build:
	go build ./... 2>&1 | grep -v 'no non-test Go files' || true

# Build the CLI binary with JIT entitlement (macOS).
# JSC's JIT compiler requires this entitlement for full performance.
VERSION ?= 0.22.0

build-cli: build-toolchain
	go build -ldflags "-X main.version=$(VERSION)" -o ramune ./cmd/ramune
	codesign --force --sign - --entitlements entitlements.plist ramune 2>/dev/null || true

# ramune-toolchain is a separate binary containing check / fmt / lint /
# transpile / typegen / compile. Keeping its tsgo + rslint + gotranspiler
# footprint out of the main ramune CLI saves ~7-10ms of startup on every run.
# ramune dispatches to this binary via exec for those subcommands.
build-toolchain:
	go build -ldflags "-X main.version=$(VERSION)" -o ramune-toolchain ./cmd/ramune-toolchain
	codesign --force --sign - --entitlements entitlements.plist ramune-toolchain 2>/dev/null || true

# The Ekuma backend is a JavaScript engine written in Go: no JavaScriptCore
# library and no cgo, so it builds for every Go target, Windows included.
build-ekuma:
	go build -tags ekuma -ldflags "-X main.version=$(VERSION)" -o ramune-ekuma ./cmd/ramune

fmt:
	find . -name '*.go' -not -path './third_party/*' -not -path './internal/tsgo/*' -not -path './internal/rslint/*' | xargs gofmt -w

fmt-check:
	@find . -name '*.go' -not -path './third_party/*' -not -path './internal/tsgo/*' -not -path './internal/rslint/*' | xargs gofmt -w && test -z "$$(git diff --name-only)" || (echo "gofmt produced changes:"; git diff --name-only; exit 1)

# The Ekuma files are only in these two packages.
vet:
	go vet -unsafeptr=false $$(go list ./... | grep -v '/internal/tsgo/' | grep -v '/internal/rslint/')
	go vet -tags ekuma -unsafeptr=false . ./cmd/ramune

# On macOS a process gets JavaScriptCore's JIT only with the JIT entitlement
# that the ramune command is signed with (entitlements.plist), and go test runs
# its test binaries without it. TESTEXEC signs them first
# (scripts/jitexec.sh), so that the tests run JavaScriptCore as the ramune
# command does. `make test JIT=0` runs them as a Go program without the
# entitlement runs it.
JIT ?= 1
ifeq ($(shell uname -s)-$(JIT),Darwin-1)
TESTEXEC := -exec $(CURDIR)/scripts/jitexec.sh
endif

test: test-jsc
	go test -count=1 -timeout 300s ./cmd/ramune-toolchain
	go test -count=1 -timeout 120s ./internal/zlib
	go test -count=1 -timeout 120s ./internal/nodefs
	go test -count=1 -timeout 120s ./internal/nodeos
	go test -count=1 -timeout 120s ./internal/nodepath

# The tests that run JavaScriptCore.
test-jsc:
	go test $(TESTEXEC) -run "^TestDependencies" -count=1 -timeout 120s .
	go test $(TESTEXEC) -run "^TestWebSocket" -count=1 -timeout 60s .
	go test $(TESTEXEC) -run "^TestHTTPCreateServer" -count=1 -timeout 60s .
	go test $(TESTEXEC) -run "^TestWorker" -count=1 -timeout 60s .
	go test $(TESTEXEC) -run "^Test[^DWHP]|^TestPool|^TestPerm|^TestProcess" -count=1 -timeout 120s .
	go test $(TESTEXEC) -run "^Test[DWHP]" -skip "^TestDependencies|^TestWebSocket|^TestHTTPCreateServer|^TestWorker|^TestPool|^TestPerm|^TestProcess|^TestWPT$$" -count=1 -timeout 120s .
	go test $(TESTEXEC) -count=1 -timeout 120s ./cmd/ramune

# The toolchain tests build the ramune binary with the same tags, so lint
# configs are evaluated on Ekuma too.
test-ekuma:
	go test -tags ekuma -count=1 -timeout 600s .
	go test -tags ekuma -count=1 -timeout 120s ./cmd/ramune
	go test -tags ekuma -count=1 -timeout 300s ./cmd/ramune-toolchain

# Simulates a downstream consumer resolving Ramune through go.mod.
# Uses a local-path replace so the working tree is picked up, but the
# downstream's own go.mod is authoritative — Ramune's internal replace
# directives are ignored, exactly matching how real consumers see us.
# Catches v0.13.1-style leaks where a replace directive in Ramune's
# own go.mod silently hides a broken public API.
test-downstream:
	@./scripts/test-downstream.sh

test-verbose:
	go test -v -count=1 -timeout 120s ./...

test-wpt:
	@test -d test/wpt/resources || { echo "WPT checkout not found. Run:"; echo "  git clone --depth 1 --filter=blob:none --sparse https://github.com/web-platform-tests/wpt.git test/wpt"; echo "  cd test/wpt && git sparse-checkout set resources common interfaces compression encoding url urlpattern streams WebCryptoAPI webidl webmessaging FileAPI hr-time performance-timeline resource-timing user-timing console html/webappapis/timers html/webappapis/atob html/webappapis/microtask-queuing html/webappapis/structured-clone html/webappapis/scripting html/webappapis/system-state-and-capabilities html/infrastructure/safe-passing-of-structured-data dom/abort dom/events web-locks fetch/api fetch/data-urls fetch/range xhr/formdata mimesniff/mime-types media wasm websockets"; exit 1; }
	go test -run "^TestWPT$$" -count=1 -timeout 300s -v .

ci: fmt build vet test

bench: build-cli
	./bench/run.sh

bench-go:
	@echo "=== Go JS Runtime Comparison (Ramune vs goja vs otto) ==="
	go test -c -o /tmp/ramune_bench_test ./bench/
	codesign --force --sign - --entitlements entitlements.plist /tmp/ramune_bench_test 2>/dev/null || true
	/tmp/ramune_bench_test -test.bench=Benchmark -test.benchtime=3s -test.timeout=300s -test.v

sync-tsgo:
	git submodule update --init --depth 1 third_party/typescript-go
	./scripts/sync-tsgo.sh

# Syncs rslint's pinned tsgo submodule into internal/rslint/tsgo_pinned/.
# This tree is used only by rslint's shim go:linkname bindings, kept separate
# from internal/tsgo/ so ramune's own code can track upstream tsgo freely.
sync-tsgo-pinned:
	git submodule update --init --depth 1 third_party/rslint
	git -C third_party/rslint submodule update --init --depth 1 typescript-go
	./scripts/sync-tsgo-pinned.sh

sync-rslint:
	git submodule update --init --depth 1 third_party/rslint
	git -C third_party/rslint submodule update --init --depth 1 typescript-go
	./scripts/sync-rslint.sh

sync: sync-tsgo sync-tsgo-pinned sync-rslint
	go mod tidy

clean:
	go clean -cache -testcache

# Build the GitHub Pages landing page in docs/. Runs npm install on first run.
site:
	cd docs && npm install && npm run build

# Render every examples/tui-*/ TUI to a GIF via charmbracelet/vhs.
# Each demo ships its own .tape script so the GIFs stay reproducible.
# Requires `vhs` on PATH (`brew install vhs` or see github.com/charmbracelet/vhs).
tui-gifs:
	@command -v vhs >/dev/null 2>&1 || { echo "vhs not found - install via 'brew install vhs' or see github.com/charmbracelet/vhs"; exit 1; }
	@$(MAKE) build-cli >/dev/null
	@for tape in examples/tui-*/*.tape; do \
		echo ">> $$tape"; \
		(cd $$(dirname $$tape) && vhs $$(basename $$tape)); \
	done
	@echo ""
	@echo "GIFs written next to each .tape:"
	@ls examples/tui-*/*.gif 2>/dev/null || echo "(none produced)"
