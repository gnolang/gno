# Installation

Install the Gno toolchain: `gnokey` (key & transaction CLI),
`gno` (language tooling), `gnodev` (local development node with hot reload),
`gnobro` (package browser), and `gnoweb` (realm explorer).

For IDE / LSP support, see [Editor setup](./editor-setup.md).

## One-line installer

Install precompiled `gno`, `gnokey`, `gnodev`, and `gnoweb`
(Linux/macOS, amd64/arm64) from [GitHub Releases](https://github.com/gnolang/gno/releases)
into `~/.gno/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/gnolang/gno/master/misc/install.sh | sh
```

To pin a version:

```sh
curl -fsSL https://raw.githubusercontent.com/gnolang/gno/master/misc/install.sh | sh -s -- --version <tag>
```

To also install the validator node (`gnoland`), pass `--full`:

```sh
curl -fsSL https://raw.githubusercontent.com/gnolang/gno/master/misc/install.sh | sh -s -- --full
```

To uninstall:

```sh
curl -fsSL https://raw.githubusercontent.com/gnolang/gno/master/misc/uninstall.sh | sh
```

Scripts used by the one-line installer:

- [misc/install.sh](https://github.com/gnolang/gno/blob/master/misc/install.sh)
- [misc/uninstall.sh](https://github.com/gnolang/gno/blob/master/misc/uninstall.sh)

### Environment variables

| Variable | Equivalent flag | Description |
|---|---|---|
| `GNO_VERSION` | `--version` | Release tag to install (default: latest) |
| `GNO_INSTALL_DIR` | `--dir` | Installation directory (default: `~/.gno/bin`) |
| `GITHUB_TOKEN` | (none) | Authenticates GitHub API requests; raises the 60 requests/hour anonymous rate limit |

## Install from source

Building from source requires:

- **Go**: version **1.25+** (see [`go.mod`](https://github.com/gnolang/gno/blob/master/go.mod)). Install from [go.dev/dl](https://go.dev/dl/).
- **Git**
- **Make**

```sh
# Clone the repository
git clone https://github.com/gnolang/gno.git
cd gno

# Install core tools (gnokey, gno, gnodev)
make install
```

You can also install individual tools:

```sh
make install.gno                 # Only gno
make install.gnokey              # Only gnokey
make install.gnodev              # Only gnodev
make install.gnobro              # Only gnobro (not among the installer's precompiled binaries)
make -C gno.land install.gnoweb  # Only gnoweb
```

Make sure `$GOPATH/bin` is in your `PATH` if `gno`/`gnokey`/`gnodev` are not
found after install. See [Troubleshooting](#troubleshooting).

## Docker

Official Docker images are published under [`ghcr.io/gnolang/gno`](https://ghcr.io/gnolang/gno)
([full list](https://github.com/gnolang/gno/packages)). Run individual tools
without installing from source:

```sh
# Run gnokey (the CLI tools have a `latest` tag: the release mainnet runs or has scheduled)
docker run -it ghcr.io/gnolang/gno/gnokey:latest --help

# Run a gnoland node: always an explicit version, never `latest`
docker run -it ghcr.io/gnolang/gno/gnoland:v1.7.0 start
```

`gnoland` has no `latest` tag on purpose: the version a network runs changes at each coordinated upgrade, and once the upgrade's halt is scheduled a node refuses to start a newer version before the upgrade height. Take the version from the network's upgrade ledger — for mainnet, `UPGRADES.md` in [`misc/deployments/mainnet.gno.land/`](https://github.com/gnolang/gno/tree/chain/mainnet/misc/deployments/mainnet.gno.land).

You can also build locally from the repository root:

```sh
docker build -t gno .
```

## Verify installation

After installing, verify that the tools are available:

```sh
# Confirm the binaries are on PATH
command -v gno gnokey gnodev

# Confirm each binary runs
gno version
gnokey version
gnodev --help
```

## Troubleshooting

**`command not found`**: the install directory is not in your `PATH`. Add it:

```sh
# One-line installer (default)
export PATH="$PATH:$HOME/.gno/bin"

# Install from source (make install)
export PATH="$PATH:$(go env GOPATH)/bin"
```

Append the `export` line to your shell rc file (`~/.bashrc`, `~/.zshrc`, …) to
persist it. If you installed to a custom `--dir`, add that directory instead.

**Stale binary on `PATH`**: older install shadows the new one. Check with
`command -v gno`; fix by reordering `PATH` or running `hash -r`.

**Go version too old**: `make install` fails on missing language features.
Requires Go **1.25+**: check with `go version`, upgrade from [go.dev/dl](https://go.dev/dl/).

**GitHub API rate limit during one-line install**: anonymous requests are
capped at 60/hour. Set `GITHUB_TOKEN` to authenticate:

```sh
GITHUB_TOKEN=<token> curl -fsSL https://raw.githubusercontent.com/gnolang/gno/master/misc/install.sh | sh
```

## Next steps

- [Editor setup](./editor-setup.md): configure your editor with LSP support for `.gno` files
- [Getting started](./getting-started.md): build, run, and deploy your first realm
- [Using the `gnokey` wallet](../users/using-gnokey.md): manage keys and send transactions
