# Install yhmcli on a Mac

[Home](../README.md) · [First read](authentication.md) · [Need help?](troubleshooting.md)

## Download a release

You need an **Apple silicon Mac running macOS 15 or later**. We tested this build on macOS 15.7.4. To check your Mac, open **Apple menu → About This Mac** and look for an Apple M-series chip.

Open the [beta.3 release](https://github.com/sghanna/yhmcli/releases/tag/v1.0.0-beta.3). Download `SHA256SUMS` and `yhmcli_1.0.0-beta.3_darwin_arm64.tar.gz` into a new folder. In Terminal, type `cd ` with a trailing space, drag that folder in and press Return.

```sh
name="yhmcli_1.0.0-beta.3_darwin_arm64"
shasum -a 256 -c SHA256SUMS
```

Continue only if you see your archive name followed by `OK`. A checksum detects a mismatched download. Obtain both files from the project release page you trust.

```sh
tar -xzf "$name.tar.gz"
cd "$name"
./yhmcli --version
```

Expect `yhmcli 1.0.0-beta.3`. This beta uses an ad hoc signature, without an Apple Developer ID or notarization. If macOS declines to run the download, leave the protection in place and use the source option below.

To make the command available outside that folder, first check whether `command -v yhmcli` already finds a copy. If it does, identify it before installing a second one. For a new install, run

```sh
mkdir -p "$HOME/.local/bin"
cp -n ./yhmcli "$HOME/.local/bin/yhmcli"
export PATH="$HOME/.local/bin:$PATH"
yhmcli --version
```

The export lasts for this shell. Add the export line to `~/.zshrc` if you want to keep it. You can also use `./yhmcli` from the extracted folder.

## Build from source

Use Go 1.27.5 or newer and Apple's Command Line Tools for the native Keychain bridge. Check them with `go version` and `xcode-select -p`. Use a normal macOS build with cgo enabled.

```sh
go install github.com/sghanna/yhmcli/cmd/yhmcli@v1.0.0-beta.3
bin="$(go env GOBIN)"
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
yhmcli --version
```

If a new tag hasn't reached your Go proxy yet, [build a tagged checkout](development.md). The prebuilt archive and the source install are alternatives. One is enough.

## Update or remove

Before updating, run `command -v yhmcli` and `yhmcli --version`. Check the release notes and verify the replacement in a separate folder. Keep your working copy until the new one passes an offline preview. A new build may prompt for Keychain access again.

To disconnect a direct account first, follow [the sign-out steps](authentication.md#disconnect). To remove the program, move only the `yhmcli` executable you installed to Trash. Remove any PATH entry you added solely for this tool. Removing the program leaves credentials, local account entries, exports and macOS permissions in place. There is no background service to stop.
