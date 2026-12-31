# Build and check yhmcli

[Home](../README.md) · [Contributing](../CONTRIBUTING.md)

Use an Apple silicon Mac running macOS 15 or later with Go 1.27.5 or newer, cgo enabled and the Xcode Command Line Tools. The executable uses Security.framework for Keychain access and AppKit and WebKit for guided setup. An embedded JavaScript for Automation file talks to Apple Mail. No JavaScript package manager is required.

```sh
git clone --branch v1.0.0-beta.4 https://github.com/sghanna/yhmcli.git
cd yhmcli
go mod verify
go test -race -count=1 ./...
go vet ./...
go build -trimpath -o ./yhmcli ./cmd/yhmcli
./yhmcli --version
./yhmcli mail list --dry-run --json
```

To work on current development, clone without the branch argument. Go may download modules on the first build. The test suite uses temporary directories, synthetic mail, in-memory connections and test doubles for macOS services. No Yahoo account is needed.

| Directory | Responsibility |
| --- | --- |
| `cmd/yhmcli` | Process entry point |
| `internal/cli` | Commands, environment policy, confirmation and display |
| `internal/model` | Request and result types |
| `internal/setup` | Guided local Mac sign-in and embedded HTML |
| `internal/account` | Address registry and macOS Keychain |
| `internal/apple` | Mail automation, account checks and IDs |
| `internal/mailbox` | IMAP, TLS checks, folders and delta tracking |
| `internal/message` | MIME, attachment handling, composition and SMTP |

## Release checks

Starting with 1.0.0-beta.3, yhmcli supports only Apple silicon Macs running macOS 15 or later. Beta.2 was the last release with an Intel download. Keep all prior assets and checksums intact.

1. Start with a clean checkout on Apple silicon. Run `make check` and `make release-build`. The release target builds `dist/darwin_arm64/yhmcli` with cgo and checks that the only architecture is `arm64`. Ordinary `make build` uses the local development environment.
2. Sign the executable. Check `go version -m`, the Security.framework link in `otool -L` and the signature with `codesign --verify --strict`.
3. Package the executable, license, dependency notices, README and guides in a fresh directory. Create one archive named `yhmcli_<version>_darwin_arm64.tar.gz` and generate `SHA256SUMS` for that archive alone. Update the version, tag and installation examples together. Mark beta releases as prereleases on GitHub.
4. Extract the archive in an empty directory and use an isolated home without credentials. Check help, preview output, policy denials, documentation and the checksum. Verify the public download against that checksum after publication.

Live-account checks are separate from offline tests. Use only a dedicated, authorized test account, confirm recipients and avoid personal data in logs. Never put an app password in a CI job, issue, fixture or command line.
