.PHONY: test test-short race cover lint bench bench-compare fmt vet example install

test:
	go test -count=1 ./...

# Skips the end-to-end CLI test, which generates and compiles a project.
test-short:
	go test -short -count=1 ./...

install:
	go install ./cmd/torque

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

# Torque's own micro-benchmarks (router, context, middleware).
bench:
	go test -run='^$$' -bench=. -benchmem ./http/...

# Head-to-head comparison with Gin, Echo, chi and net/http ServeMux (separate module).
bench-compare:
	cd benchmarks && go test -run='^$$' -bench=. -benchmem

example:
	go run ./examples/hello
