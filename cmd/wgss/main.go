// Command wgss (wg-supersimple) is a tiny wg-quick-style tool that mints a
// fresh WireGuard config from a web API and applies it.
//
// It does the minimum: fetch a ready-to-use wg-quick config from the API,
// validate it, write it to /etc/wireguard/<iface>.conf, and hand the actual
// interface bring-up/tear-down to the system wg-quick.
//
// Usage:
//
//	wgss                      show status (same as `wgss status`)
//	wgss up      [--region R] mint a fresh config and bring the interface up
//	wgss refresh [--region R] re-mint and re-apply the same region
//	wgss next    [--all|--random] switch to another region and apply
//	wgss down                 bring the interface down
//	wgss status               show interface state
//	wgss regions              list selectable regions from the API (alias: list)
//	wgss print   [--region R] mint and print the config; apply nothing
//	wgss config               create a starter config if none exists
//	wgss version
package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/zrthstr/wg-supersimple/internal/config"
	"github.com/zrthstr/wg-supersimple/internal/pia"
)

// version is set by the release workflow via -ldflags "-X main.version=...".
// For a plain `go install module@vX`, ldflags don't apply, so we fall back to
// the module version recorded in the build info.
var version = "dev"

func resolveVersion() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return version
}

func main() {
	cmd := "status"
	var args []string
	if len(os.Args) >= 2 {
		cmd, args = os.Args[1], os.Args[2:]
	}

	var err error
	switch cmd {
	case "up":
		err = run(args, true)
	case "print":
		err = run(args, false)
	case "refresh":
		err = run(args, true)
	case "next":
		err = runNext(args)
	case "down":
		err = runDown(args)
	case "status":
		err = runStatus(args)
	case "regions", "list":
		err = runRegions(args)
	case "config":
		err = runConfig(args)
	case "version", "-v", "--version":
		fmt.Println("wgss", resolveVersion())
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wgss: error:", err)
		os.Exit(1)
	}
}

// commonFlags defines flags shared across minting commands.
type commonFlags struct {
	configPath string
	apiURL     string
	iface      string
	region     string
	tokenFile  string
	wanIP      string
	noDNS      bool
	cfg        config.Config
	token      string
}

func registerCommon(fs *flag.FlagSet, cf *commonFlags) {
	fs.StringVar(&cf.configPath, "config", "", "path to config file (default search: ./config.toml, ~/.config/wg-supersimple/config.toml, /etc/wg-supersimple/config.toml)")
	fs.StringVar(&cf.apiURL, "api-url", "", "override api_url from config")
	fs.StringVar(&cf.iface, "interface", "", "override interface name from config")
	fs.StringVar(&cf.region, "region", "", "region to request (override config)")
	fs.StringVar(&cf.tokenFile, "token-file", "", "file containing the API bearer token")
	fs.StringVar(&cf.wanIP, "wan-ip", "", "bind API requests to this source IP (for re-minting while a tunnel is up)")
	fs.BoolVar(&cf.noDNS, "no-dns", false, "strip DNS= lines from the minted config")
}

// resolve loads config, merges flag overrides, and resolves the token.
func (cf *commonFlags) resolve() error {
	cfg, err := config.Load(cf.configPath)
	if err != nil {
		return err
	}
	if cf.apiURL != "" {
		cfg.APIURL = cf.apiURL
	}
	if cf.iface != "" {
		cfg.Interface = cf.iface
	}
	if cf.region != "" {
		cfg.Region = cf.region
	}
	if cf.tokenFile != "" {
		cfg.TokenFile = cf.tokenFile
	}
	if cf.wanIP != "" {
		cfg.WANIP = cf.wanIP
	}
	cf.cfg = cfg

	tok, err := resolveToken(cfg.TokenFile)
	if err != nil {
		return err
	}
	cf.token = tok
	return nil
}

// resolveToken finds the bearer token without ever logging it.
// Precedence: WG_SUPERSIMPLE_TOKEN env > WG_SUPERSIMPLE_TOKEN_FILE env > token_file config.
func resolveToken(configTokenFile string) (string, error) {
	if t := strings.TrimSpace(os.Getenv("WG_SUPERSIMPLE_TOKEN")); t != "" {
		return t, nil
	}
	path := os.Getenv("WG_SUPERSIMPLE_TOKEN_FILE")
	if path == "" {
		path = configTokenFile
	}
	if path == "" {
		return "", nil // caller produces a helpful "no token" error
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading token file: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

func (cf *commonFlags) mint() (string, error) {
	client, err := pia.New(cf.cfg.APIURL, cf.cfg.WANIP)
	if err != nil {
		return "", err
	}
	conf, err := client.Mint(context.Background(), cf.cfg.Region, cf.token)
	if err != nil {
		return "", err
	}
	if cf.noDNS {
		conf = pia.StripDNS(conf)
	}
	return conf, nil
}

// run handles `up`/`refresh` (apply=true) and `print` (apply=false).
func run(args []string, apply bool) error {
	fs := flag.NewFlagSet("up", flag.ExitOnError)
	var cf commonFlags
	registerCommon(fs, &cf)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := cf.resolve(); err != nil {
		return err
	}

	if !apply {
		conf, err := cf.mint()
		if err != nil {
			return err
		}
		fmt.Print(conf)
		if !strings.HasSuffix(conf, "\n") {
			fmt.Println()
		}
		return nil
	}
	return applyRegion(&cf)
}

// applyRegion mints a config for cf.cfg.Region, writes it, brings the
// interface up (replacing any current one), and records the region so `next`
// and `status` know what is active.
func applyRegion(cf *commonFlags) error {
	conf, err := cf.mint()
	if err != nil {
		return err
	}
	path, err := writeConf(cf.cfg.Interface, conf)
	if err != nil {
		return err
	}
	fmt.Printf("minted fresh config for region %q -> %s\n", cf.cfg.Region, path)

	// If the interface is already up, wg-quick up fails; take it down first.
	// Quiet: a "not a WireGuard interface" message here is expected and noise.
	_ = wgQuickQuiet("down", cf.cfg.Interface)
	if err := wgQuick("up", cf.cfg.Interface); err != nil {
		return err
	}
	fmt.Printf("interface %s is up\n", cf.cfg.Interface)
	recordRegion(cf.cfg.Interface, cf.cfg.Region)
	return nil
}

// runNext switches to another region and applies it. It cycles the configured
// `favorites` shortlist if present (unless --all), otherwise the full API
// catalog; --random jumps to a random region instead of the next in order.
func runNext(args []string) error {
	fs := flag.NewFlagSet("next", flag.ExitOnError)
	var cf commonFlags
	registerCommon(fs, &cf)
	var all, random bool
	fs.BoolVar(&all, "all", false, "cycle the full API catalog even if favorites are configured")
	fs.BoolVar(&random, "random", false, "pick a random region instead of the next one in order")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := cf.resolve(); err != nil {
		return err
	}

	// Build the list of candidate region ids.
	var source []string
	useFavorites := !all && len(cf.cfg.Favorites) > 0
	if useFavorites {
		source = cf.cfg.Favorites
	} else {
		client, err := pia.New(cf.cfg.APIURL, cf.cfg.WANIP)
		if err != nil {
			return err
		}
		regions, err := client.Regions(context.Background(), cf.token)
		if err != nil {
			return err
		}
		for _, r := range regions {
			source = append(source, r.ID)
		}
	}
	if len(source) == 0 {
		return fmt.Errorf("no regions to cycle through")
	}

	current := readRegion(cf.cfg.Interface)
	if current == "" {
		current = cf.cfg.Region
	}
	next := chooseNext(source, current, random)
	cf.cfg.Region = next

	via := "full catalog"
	if useFavorites {
		via = "favorites"
	}
	if current != "" {
		fmt.Printf("switching region: %s -> %s (%s)\n", current, next, via)
	} else {
		fmt.Printf("switching region: -> %s (%s)\n", next, via)
	}
	return applyRegion(&cf)
}

// chooseNext returns the region to switch to. In order mode it returns the
// element after current (wrapping); if current is absent it returns the first.
// In random mode it returns a random element, avoiding current when possible.
func chooseNext(source []string, current string, random bool) string {
	if random {
		if len(source) == 1 {
			return source[0]
		}
		for {
			if r := source[rand.Intn(len(source))]; r != current {
				return r
			}
		}
	}
	for i, r := range source {
		if r == current {
			return source[(i+1)%len(source)]
		}
	}
	return source[0]
}

func runDown(args []string) error {
	cfg, err := loadMinimal(args)
	if err != nil {
		return err
	}
	if err := validateIface(cfg.Interface); err != nil {
		return err
	}
	if err := wgQuick("down", cfg.Interface); err != nil {
		return err
	}
	fmt.Printf("interface %s is down\n", cfg.Interface)
	return nil
}

func runStatus(args []string) error {
	cfg, err := loadMinimal(args)
	if err != nil {
		return err
	}
	fmt.Printf("interface: %s\n", cfg.Interface)
	if p := config.FoundPath(); p != "" {
		fmt.Printf("config:    %s\n", p)
	} else {
		fmt.Printf("config:    (none found — run `wgss config`)\n")
	}
	if r := readRegion(cfg.Interface); r != "" {
		fmt.Printf("region:    %s\n", r)
	}
	// `wg show <iface>` exits non-zero if the interface is absent/down.
	out, err := exec.Command("wg", "show", cfg.Interface).CombinedOutput()
	if err != nil {
		fmt.Printf("state:     down\n")
		return nil
	}
	fmt.Printf("state:     up\n\n%s", out)
	return nil
}

func runRegions(args []string) error {
	fs := flag.NewFlagSet("regions", flag.ExitOnError)
	var cf commonFlags
	registerCommon(fs, &cf)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := cf.resolve(); err != nil {
		return err
	}
	client, err := pia.New(cf.cfg.APIURL, cf.cfg.WANIP)
	if err != nil {
		return err
	}
	regions, err := client.Regions(context.Background(), cf.token)
	if err != nil {
		return err
	}
	if len(regions) == 0 {
		fmt.Println("the API returned no regions")
		return nil
	}
	// marker | id | country | name | flags
	for _, r := range regions {
		marker := " "
		if r.ID == cf.cfg.Region {
			marker = "*" // current default
		}
		var flags []string
		if r.PortForward {
			flags = append(flags, "port-forward")
		}
		if r.Geo {
			flags = append(flags, "geo")
		}
		extra := ""
		if len(flags) > 0 {
			extra = "  [" + strings.Join(flags, ",") + "]"
		}
		fmt.Printf("%s %-22s %-3s %s%s\n", marker, r.ID, r.Country, r.Name, extra)
	}
	fmt.Printf("\n%d regions (* = current default; set with --region or `region` in config)\n", len(regions))
	return nil
}

func runConfig(args []string) error {
	fs := flag.NewFlagSet("config", flag.ExitOnError)
	var path string
	fs.StringVar(&path, "path", "", "where to write the config (default: /etc/wg-supersimple/config.toml as root, else ~/.config/wg-supersimple/config.toml)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if existing := config.FoundPath(); existing != "" {
		fmt.Printf("config already present: %s\n", existing)
		return nil
	}
	if path == "" {
		path = config.ScaffoldTarget()
	}
	if err := config.Scaffold(path); err != nil {
		return err
	}
	fmt.Printf("wrote starter config: %s\nedit it to set api_url, then add your token via $WG_SUPERSIMPLE_TOKEN or token_file.\n", path)
	return nil
}

// loadMinimal parses just --config/--interface for non-minting commands.
func loadMinimal(args []string) (config.Config, error) {
	fs := flag.NewFlagSet("", flag.ExitOnError)
	var configPath, iface string
	fs.StringVar(&configPath, "config", "", "path to config file")
	fs.StringVar(&iface, "interface", "", "override interface name from config")
	if err := fs.Parse(args); err != nil {
		return config.Config{}, err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return cfg, err
	}
	if iface != "" {
		cfg.Interface = iface
	}
	return cfg, nil
}

// confDir is where interface configs are written. Overridable for tests/dev.
var confDir = "/etc/wireguard"

// ifaceRE matches the interface names wg-quick accepts:
// 1–15 chars from [A-Za-z0-9_=+.-]. (See wg-quick's own check.)
var ifaceRE = regexp.MustCompile(`^[a-zA-Z0-9_=+.-]{1,15}$`)

func validateIface(iface string) error {
	if iface == "" {
		return fmt.Errorf("no interface name set")
	}
	if !ifaceRE.MatchString(iface) {
		return fmt.Errorf("invalid interface name %q: must be 1-15 chars of [A-Za-z0-9_=+.-] (wg-quick rule)", iface)
	}
	return nil
}

func writeConf(iface, conf string) (string, error) {
	if err := validateIface(iface); err != nil {
		return "", err
	}
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		return "", fmt.Errorf("creating %s: %w", confDir, err)
	}
	path := filepath.Join(confDir, iface+".conf")
	if !strings.HasSuffix(conf, "\n") {
		conf += "\n"
	}
	if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
		return "", fmt.Errorf("writing %s (need root?): %w", path, err)
	}
	return path, nil
}

func wgQuick(action, iface string) error {
	cmd := exec.Command("wg-quick", action, iface)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("wg-quick %s %s failed (need root?): %w", action, iface, err)
	}
	return nil
}

// wgQuickQuiet runs wg-quick discarding its output; used for best-effort steps.
func wgQuickQuiet(action, iface string) error {
	return exec.Command("wg-quick", action, iface).Run()
}

// stateDir holds the per-interface record of the active region (the minted wg
// config does not embed it). Overridable for tests.
var stateDir = "/var/lib/wg-supersimple"

func regionStatePath(iface string) string {
	return filepath.Join(stateDir, iface+".region")
}

// readRegion returns the recorded active region for iface, or "" if unknown.
func readRegion(iface string) string {
	b, err := os.ReadFile(regionStatePath(iface))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// recordRegion best-effort persists the active region; a failure only warns,
// since the tunnel is already up and this is just bookkeeping for `next`.
func recordRegion(iface, region string) {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not record region state: %v\n", err)
		return
	}
	if err := os.WriteFile(regionStatePath(iface), []byte(region+"\n"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not record region state: %v\n", err)
	}
}

func usage(w *os.File) {
	fmt.Fprintf(w, `wgss %s — mint a fresh WireGuard config from the web API and apply it

usage:
  wgss                    show status (same as "wgss status")
  wgss up      [flags]    mint a fresh config and bring the interface up
  wgss refresh [flags]    re-mint and re-apply the SAME region (configs are short-lived)
  wgss next    [flags]    switch to another region (favorites, else full catalog) and apply
  wgss down    [flags]    bring the interface down
  wgss status  [flags]    show interface state
  wgss regions [flags]    list selectable regions from the API (alias: list)
  wgss print   [flags]    mint and print the config; apply nothing
  wgss config            create a starter config if none exists
  wgss version

common flags:
  --config PATH       config file (default search: ./config.toml,
                      ~/.config/wg-supersimple/config.toml, /etc/wg-supersimple/config.toml)
  --region R          region to request, e.g. de_germany-so
  --interface NAME    WireGuard interface name (default wg0)
  --api-url URL       override api_url
  --token-file PATH   file holding the API bearer token
  --wan-ip IP         bind API requests to this source IP (re-mint while tunnel is up)
  --no-dns            strip DNS= lines from the minted config

next flags:
  --all               cycle the full API catalog even if favorites are set
  --random            jump to a random region instead of the next in order

the API token is read from (in order): $WG_SUPERSIMPLE_TOKEN,
$WG_SUPERSIMPLE_TOKEN_FILE, --token-file, or token_file in the config.
It is never written to the config file, argv, or logs.
`, resolveVersion())
}
