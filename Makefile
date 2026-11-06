BINARY := alertas
CMD    := ./cmd/server

.PHONY: run run-mock build test test-go test-js fmt vet map

run: fmt vet
	go run $(CMD)/...

# Serves testdata/mock.json (re-read on every poll) instead of calling IPMA.
run-mock: fmt vet
	IPMA_MOCK=true POLL_INTERVAL=1m go run $(CMD)/...

build: fmt vet
	go build -o $(BINARY) $(CMD)/...

test: test-go test-js

test-go:
	go test ./...

test-js:
	# Quoted so Node expands the glob itself: a bare directory argument is
	# resolved as a module entry point and fails with MODULE_NOT_FOUND.
	node --test 'test/**/*.test.js'

fmt:
	gofmt -w .

vet:
	go vet ./...

# Regenerate web/map.svg (rarely needed). NE_ADMIN1 is Natural Earth's
# ne_10m_admin_1_states_provinces.geojson, see tools/mkmap/main.go.
map:
	@test -n "$(NE_ADMIN1)" || (echo "usage: make map NE_ADMIN1=path/to/ne_10m_admin_1_states_provinces.geojson"; exit 1)
	go run ./tools/mkmap $(NE_ADMIN1) internal/handler/web/map.svg
