.PHONY: deps build test race vet vuln linux freebsd clean

deps:
	go mod tidy

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -o bin/fedispan ./cmd/fedispan

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

vuln:
	govulncheck ./...

linux:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/fedispan-linux-amd64 ./cmd/fedispan

freebsd:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build -trimpath -o bin/fedispan-freebsd-amd64 ./cmd/fedispan

clean:
	rm -rf bin
