MAKEFLAGS += --no-print-directory

TEST_DB_CONTAINER := pacetion-test-postgres
TEST_DB_PORT ?= 55632
export PACETION_TEST_DATABASE_URL ?= postgres://postgres:postgres@127.0.0.1:$(TEST_DB_PORT)/postgres?sslmode=disable

SQLC := cd tools && go tool sqlc -f ../sqlc.yaml

.PHONY: setup web build generate check check-go check-ee check-web check-generated check-licenses test test-db test-db-stop e2e e2e-backup e2e-upgrade load

setup:
	cd web && npm ci
	cd tools && npm ci
	cd e2e && npm ci

web:
	cd web && npm run build

build: web
	go build -tags ee -o bin/pacetion ./cmd/pacetion

generate:
	$(SQLC) generate
	go run ./cmd/pacetion openapi > openapi.yaml.tmp && mv openapi.yaml.tmp openapi.yaml
	cd tools && npm run types

# The parts do not depend on each other, so they run side by side.
check:
	@$(MAKE) -j4 --output-sync=target check-go check-ee check-web check-generated check-licenses

# Without the ee tag: the core has to work on its own (AD-7). This also checks
# table policies, module boundaries, openapi.yaml and Go dependency licenses.
check-go: test
	@test -z "$$(gofmt -l cmd ee internal migrations packages web/*.go)" || { gofmt -l cmd ee internal migrations packages web/*.go; echo "run gofmt -w on these files"; exit 1; }
	go vet ./...

check-ee:
	go vet -tags ee ./...

check-web:
	cd web && npm run typecheck && npm run lint && npm run test

check-generated:
	$(SQLC) diff
	cd tools && npm run types:check

check-licenses:
	cd web && npm run licenses

test: test-db
	go test ./...

# A throwaway server for tests: it keeps its data in memory. CI brings its own.
test-db:
ifndef CI
	@docker start $(TEST_DB_CONTAINER) >/dev/null 2>&1 || docker run -d --name $(TEST_DB_CONTAINER) \
		--tmpfs /var/lib/postgresql -e POSTGRES_PASSWORD=postgres -p 127.0.0.1:$(TEST_DB_PORT):5432 \
		postgres:18.7-alpine -c fsync=off -c synchronous_commit=off -c full_page_writes=off -c max_connections=300 >/dev/null
	@for i in $$(seq 60); do docker exec $(TEST_DB_CONTAINER) pg_isready -q -h 127.0.0.1 -U postgres && exit 0; sleep 0.5; done; \
		echo "the test database does not start"; exit 1
endif

test-db-stop:
	docker rm -f $(TEST_DB_CONTAINER)

e2e:
	e2e/run.sh

# Backs up and restores a running installation. It also runs the tests that need pg_dump.
e2e-backup:
	e2e/backup.sh

# Upgrades an old version, first with a migration that fails, and goes back.
e2e-upgrade:
	e2e/upgrade.sh

# Measures how fast 50 people can read 100,000 work items. It takes some minutes, and the result
# only means something on a machine that does nothing else.
load:
	e2e/load.sh
