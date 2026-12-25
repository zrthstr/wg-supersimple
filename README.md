# wg-supersimple

A tiny `wg-quick`-style tool (`wgss`) that mints a fresh WireGuard config from a
web API and applies it — pick a region, get a tunnel. No daemon, no heavy
dependencies (stdlib Go only).

## Install

```sh
go install github.com/zrthstr/wg-supersimple/cmd/wgss@latest
```

Installs the `wgss` binary into `$(go env GOPATH)/bin`. No Go toolchain? Grab a
prebuilt binary from [Releases](https://github.com/zrthstr/wg-supersimple/releases).

Needs `wireguard-tools` (`wg`, `wg-quick`), and root to apply configs.

## Quick start

```sh
sudo wgss config                            # writes /etc/wg-supersimple/config.toml
sudo $EDITOR /etc/wg-supersimple/config.toml  # set api_url (and region)
export WG_SUPERSIMPLE_TOKEN=...              # your API token (see below)
sudo -E wgss up                             # -E keeps the token env var under sudo
```

## Commands

| command | what it does |
|---|---|
| `wgss` / `wgss status` | show interface, active region, and `wg show` |
| `wgss up` | mint a config for the region and bring the interface up |
| `wgss refresh` | re-mint the **same** region (configs are short-lived) |
| `wgss next` | switch region: cycles `favorites`, else the full catalog |
| `wgss down` | bring the interface down |
| `wgss regions` | list selectable regions from the API (alias: `list`) |
| `wgss print` | mint and print the config to stdout — applies nothing |
| `wgss config` | create a starter config if none exists |

`up`, `refresh`, `next` take `--region <id>`; see `wgss help` for all flags.

```sh
wgss regions                 # * marks the current default
# * de_germany-so    DE  Germany Streaming Optimized
#   swiss            CH  Switzerland  [port-forward]

sudo wgss next               # next region (wraps); --all = full catalog, --random = random
wgss print > wg0.conf        # just fetch a config, don't apply it
```

## Configuration

`config.toml` (see [`config.example.toml`](config.example.toml); it holds **no
secrets or private hostnames**). Searched at `./config.toml`,
`~/.config/wg-supersimple/config.toml`, then `/etc/wg-supersimple/config.toml`.

```toml
api_url   = "https://host/wg"          # API base; tool appends the endpoint paths
interface = "wg0"
region    = "de_germany-so"            # default; discover ids with `wgss regions`
favorites = "de_germany-so, swiss"     # optional: the list `wgss next` cycles
```

**API token** — never stored in the committed config. Resolved at runtime, in
order: `$WG_SUPERSIMPLE_TOKEN`, `$WG_SUPERSIMPLE_TOKEN_FILE`, `--token-file`,
then `token_file` in the config. It is never written to argv, logs, or errors.

## Gotchas

- **Short-lived configs** — the API re-mints often; `refresh` rather than cache.
- **Re-minting over a live tunnel** — if the default route is already the VPN, the
  API call can get trapped in it; set `wan_ip` / `--wan-ip` to your WAN source IP.
- **DNS** — configs may carry `DNS=` (applied by `wg-quick` via resolvconf). Pass
  `--no-dns` if you manage `/etc/resolv.conf` yourself.
- **WG-over-WG** — `wg-quick`'s auto-MTU is too big through a second tunnel; set
  `MTU = 1280` in the config when nesting.

## Development

```sh
go test ./...
go build ./cmd/wgss
```

MIT — see [LICENSE](LICENSE).
