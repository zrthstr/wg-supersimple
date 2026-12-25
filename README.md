# wg-supersimple

A tiny `wg-quick`-style tool that **mints a fresh WireGuard config from a web API
and applies it**. It fetches a ready-to-use config for a chosen region, validates
it, writes `/etc/wireguard/<iface>.conf`, and lets the system `wg-quick` do the
actual interface bring-up.

No daemon, no state, no heavy dependencies — stdlib Go only.

## Install

With a Go toolchain (simplest):

```sh
go install github.com/zrthstr/wg-supersimple/cmd/wgss@latest
```

This installs a binary named `wgss` into `$(go env GOPATH)/bin` (usually
`~/go/bin`). Add that to your `PATH`, or copy it to `/usr/local/bin`.

No Go? Grab a prebuilt binary from the [Releases](https://github.com/zrthstr/wg-supersimple/releases)
page (published on each tag by CI).

Requires `wireguard-tools` (`wg`, `wg-quick`) installed, and root to apply configs.

## Configure

Copy the anonymous example and set your real endpoint:

```sh
sudo install -D -m 600 /dev/stdin /etc/wg-supersimple/config.toml < config.example.toml
sudo $EDITOR /etc/wg-supersimple/config.toml   # set api_url (the base, e.g. https://host/wg) and region
```

`api_url` is the API **base** (e.g. `https://host/wg`); the tool appends
`/v1/stateless/configs` and `/v1/pia/regions` itself.

`config.example.toml` is committed and contains **no secrets and no private
hostnames** — just placeholders. Your real `config.toml` is git-ignored.

### The API token

The token is **never** stored in the committed config. Supply it at runtime, in
precedence order:

1. `WG_SUPERSIMPLE_TOKEN` — the token value directly in the environment
2. `WG_SUPERSIMPLE_TOKEN_FILE` — path to a file holding the token
3. `--token-file PATH`
4. `token_file = "..."` in the config

```sh
sudo install -D -m 600 /path/to/your.token /etc/wg-supersimple/token
echo 'token_file = "/etc/wg-supersimple/token"' | sudo tee -a /etc/wg-supersimple/config.toml
```

The token is never written to argv, logs, or error messages.

## Use

```sh
wgss                              # status (same as `wgss status`)
sudo wgss up                      # mint for the configured region, bring up
sudo wgss up --region de_germany-so
sudo wgss refresh                 # re-mint and re-apply the SAME region
sudo wgss next                    # switch to another region and apply
sudo wgss next --random           # jump to a random region
sudo wgss down                    # tear the interface down
wgss status                       # show interface state
wgss regions                      # list selectable regions from the API
wgss print --region de_germany-so # mint and print the config to stdout, apply NOTHING
wgss config                       # create a starter config if none exists
```

### Just print a config (don't apply)

`wgss print` mints a fresh config and writes it to stdout without touching
`/etc/wireguard` or any interface — handy for inspection or piping:

```sh
wgss print --region de_germany-so > wg0.conf     # save it yourself
wgss print --no-dns                               # without the DNS= line
```

### Switching regions with `next`

`wgss next` switches to another region and applies it. It cycles your
configured **favorites** shortlist if you have one, otherwise the **full API
catalog** (sorted):

```toml
# in config.toml
favorites = "de_germany-so, swiss, us_california"
```

```sh
sudo wgss next            # advance to the next region (wraps around)
sudo wgss next --all      # cycle the full catalog even if favorites are set
sudo wgss next --random   # pick a random region (avoids the current one)
```

The active region is remembered in `/var/lib/wg-supersimple/<iface>.region`
(the minted wg config doesn't record it), so `next` knows where it is and
`wgss status` shows it.

### Regions / locations

`wgss regions` fetches the selectable regions live from the API
(`GET <api_url>/v1/pia/regions`, needs your token) and marks your current
default with `*`. Pick an `id` and pass it with `--region`, or set `region` in
the config. (`wgss list` is an alias.)

```
* de_germany-so          DE  Germany Streaming Optimized
  swiss                  CH  Switzerland  [port-forward]
  ...
```

### First run

```sh
wgss config          # writes ~/.config/wg-supersimple/config.toml if none exists
$EDITOR ~/.config/wg-supersimple/config.toml   # set api_url
export WG_SUPERSIMPLE_TOKEN=...                 # or use a token_file
sudo -E wgss up      # -E so sudo keeps the token env var
```

## Notes / gotchas

- **Short-lived configs.** The API re-mints frequently; use `refresh` rather than
  caching a config for long.
- **Re-minting while a tunnel is up.** If the box's default route is already a VPN,
  the API call can get trapped in the tunnel. Set `wan_ip` (or `--wan-ip`) to your
  WAN source IP to bind the request to the real uplink.
- **DNS.** The minted config may include `DNS=`, which `wg-quick` applies via
  `resolvconf`/`resolvectl`. If you manage `/etc/resolv.conf` yourself, pass
  `--no-dns` to strip it.
- **Nested WireGuard (WG-over-WG).** `wg-quick`'s auto-MTU (1420) is too big through
  a second tunnel; set `MTU = 1280` in the config if you nest tunnels.

## Development

```sh
go test ./...
go build ./cmd/wgss
```

## License

MIT — see [LICENSE](LICENSE).
