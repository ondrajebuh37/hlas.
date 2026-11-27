# Convenience targets. Everything also works with plain `go` commands.
.PHONY: run test e2e build build-arm64 docker vet

run:            ## start locally on http://localhost:8080 (no config needed)
	go run ./cmd/hlas

test:           ## unit + integration tests
	go vet ./...
	go test ./...

e2e: build      ## browser tests (needs node + playwright)
	rm -rf /tmp/hlas-e2e && mkdir -p /tmp/hlas-e2e
	HLAS_DB=/tmp/hlas-e2e/hlas.db HLAS_ADDR=127.0.0.1:8090 ./hlas & echo $$! > /tmp/hlas-e2e/pid; sleep 1; \
	HLAS_URL=http://127.0.0.1:8090 node tests/e2e/e2e.js; s=$$?; kill `cat /tmp/hlas-e2e/pid`; exit $$s

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o hlas ./cmd/hlas

build-arm64:    ## e.g. Oracle Cloud Ampere / Raspberry Pi
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/hlas-linux-arm64 ./cmd/hlas

docker:
	docker build -t hlas .
