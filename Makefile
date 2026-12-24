.PHONY: build test check

build:
	go build -trimpath -o bin/yhmcli ./cmd/yhmcli

test:
	go test -race -count=1 ./...

check: test
	go mod verify
	go vet ./...
	test -z "$$(gofmt -l cmd internal)"
