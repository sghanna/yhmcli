# Build and check yhmcli

[Home](../README.md) · [Contributing](../CONTRIBUTING.md)

Use macOS with Go 1.26 or newer, cgo enabled and the Xcode Command Line Tools. The executable uses Security.framework through a small native bridge. An embedded JavaScript for Automation file talks to Apple Mail. No JavaScript package manager is required.

```sh
git clone --branch v1.0.0-beta.1 https://github.com/sghanna/yhmcli.git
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
| `internal/account` | Address registry and macOS Keychain |
| `internal/apple` | Mail automation, account checks and IDs |
| `internal/mailbox` | IMAP, TLS checks, folders and delta tracking |
| `internal/message` | MIME, attachment handling, composition and SMTP |

## Release checks

Verify a clean tree, module checksums, formatting, tests and vet. For this beta we used Go 1.27.5. Build both Mac targets with `CGO_ENABLED=1` and sign each executable. Check `go version -m`, confirm that `otool -L` lists Security.framework and run `codesign --verify --strict` on each binary. Confirm CPU architecture and signature for each executable. Test the native archive from an empty directory with an isolated home and no credentials. Check help, preview output, policy denials and the bundled documentation. A cross-build alone doesn't establish runtime support.

A release archive contains the executable, license, dependency notices, README and guides. Create SHA-256 checksums after packaging. Match the version constant, tag, release notes and download names. Mark testing releases as prereleases. Verify public downloads against the original hashes before sharing.

Live-account checks are separate from offline tests. Use only a dedicated, authorized test account, confirm recipients and avoid personal data in logs. Never put an app password in a CI job, issue, fixture or command line.
