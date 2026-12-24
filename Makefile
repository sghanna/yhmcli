.PHONY: build release-build test check

build:
	go build -trimpath -o bin/yhmcli ./cmd/yhmcli

# Supported release target after beta.2. Keep ordinary builds host-native.
release-build:
	mkdir -p dist/darwin_arm64
	MACOSX_DEPLOYMENT_TARGET=15.0 CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/darwin_arm64/yhmcli ./cmd/yhmcli
	test "$$(lipo -archs dist/darwin_arm64/yhmcli)" = arm64

test:
	go test -race -count=1 ./...

check: test
	go mod verify
	go vet ./...
	test -z "$$(gofmt -l cmd internal)"
