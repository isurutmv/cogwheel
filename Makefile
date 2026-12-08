.PHONY: test test-short race cover lint bench bench-compare bench-db fmt vet example install db-up db-down test-sqlite test-integration fuzz

test:
	go test -count=1 ./...

# Skips the end-to-end CLI test, which generates and compiles a project.
test-short:
	go test -short -count=1 ./...

install:
	go install ./cmd/cogwheel

race:
	go test -race -count=1 ./...

cover:
	go test -count=1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -n 1

vet:
	go vet ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -s -w .

# Cogwheel's own micro-benchmarks (router, context, middleware).
bench:
	go test -run='^$$' -bench=. -benchmem ./http/...

# Head-to-head comparison with Gin, Echo, chi and net/http ServeMux (separate module).
bench-compare:
	cd benchmarks && go test -run='^$$' -bench=. -benchmem

example:
	go run ./examples/hello

# ---- Database integration tests ----------------------------------------------
# SQLite always runs. `make db-up` starts throwaway PostgreSQL, MySQL and Redis
# containers; `make test-integration` then runs everything on all of them.

TEST_POSTGRES ?= postgres://postgres:secret@127.0.0.1:55432/cogwheel?sslmode=disable
TEST_MYSQL ?= root:secret@tcp(127.0.0.1:53306)/cogwheel?parseTime=true
TEST_REDIS ?= redis://127.0.0.1:56379/0

db-up:
	docker run -d --rm --name cogwheel-test-pg -e POSTGRES_PASSWORD=secret -e POSTGRES_DB=cogwheel -p 55432:5432 postgres:16-alpine
	docker run -d --rm --name cogwheel-test-mysql -e MYSQL_ROOT_PASSWORD=secret -e MYSQL_DATABASE=cogwheel -p 53306:3306 mysql:8.4
	docker run -d --rm --name cogwheel-test-redis -p 56379:6379 redis:7-alpine
	@echo "Give MySQL ~15 seconds to start before running tests."

db-down:
	docker rm -f cogwheel-test-pg cogwheel-test-mysql cogwheel-test-redis

test-sqlite:
	cd integration && go test -count=1 ./...
	cd examples/blog && go test -count=1 ./...

test-integration:
	COGWHEEL_TEST_REDIS='$(TEST_REDIS)' go test -count=1 ./...
	cd integration && COGWHEEL_TEST_POSTGRES='$(TEST_POSTGRES)' COGWHEEL_TEST_MYSQL='$(TEST_MYSQL)' COGWHEEL_TEST_REDIS='$(TEST_REDIS)' go test -count=1 ./...
	cd examples/blog && COGWHEEL_TEST_POSTGRES='$(TEST_POSTGRES)' COGWHEEL_TEST_MYSQL='$(TEST_MYSQL)' COGWHEEL_TEST_REDIS='$(TEST_REDIS)' go test -count=1 ./...

# ORM vs hand-written database/sql on SQLite.
bench-db:
	cd integration && go test -run='^$$' -bench=. -benchmem

# Run every fuzzer for FUZZTIME (default 30s each).
FUZZTIME ?= 30s
fuzz:
	@for t in "http FuzzRouter" "http FuzzParsePattern" "http FuzzBind" "validation FuzzRules" \
		"websocket FuzzReadMessage" "redis FuzzReadReply" "env FuzzParse" "schedule FuzzParseCron" \
		"database FuzzQuote" "storage FuzzClean" "tracing FuzzTraceparent" "crypt FuzzDecrypt"; do \
		set -- $$t; echo "== $$1 $$2"; go test -run='^$$' -fuzz="^$$2\$$" -fuzztime=$(FUZZTIME) ./$$1 || exit 1; \
	done
