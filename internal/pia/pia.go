// Package pia talks to the WireGuard provisioning web API.
//
// Two endpoints are used, both under one base URL (e.g. https://host/wg):
//
//	POST <base>/v1/stateless/configs  -> a complete wg-quick INI config
//	GET  <base>/v1/pia/regions        -> the list of selectable regions
//
// The configs endpoint is "stateless": one POST mints a fresh keypair + peer
// config server-side and returns it; there is no separate registration step.
package pia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	pathConfigs = "/v1/stateless/configs"
	pathRegions = "/v1/pia/regions"
)

// Client mints WireGuard configs and lists regions from the web API.
type Client struct {
	base string
	http *http.Client
}

// Region is one selectable location. Field names match the API's JSON exactly.
type Region struct {
	ID          string
	Name        string
	Country     string
	PortForward bool
	Geo         bool
}

// New builds a Client. apiURL is the API base (e.g. https://host/wg); a full
// endpoint path, if given, is tolerated and trimmed back to the base. If wanIP
// is non-empty, outbound requests are bound to that local source address
// (useful when re-minting while a tunnel is up, so the call is not trapped
// inside the tunnel).
func New(apiURL, wanIP string) (*Client, error) {
	base := normalizeBase(apiURL)
	if base == "" {
		return nil, fmt.Errorf("api_url is not set (config file or --api-url)")
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	if wanIP != "" {
		ip := net.ParseIP(wanIP)
		if ip == nil {
			return nil, fmt.Errorf("wan_ip %q is not a valid IP address", wanIP)
		}
		dialer.LocalAddr = &net.TCPAddr{IP: ip}
	}
	transport.DialContext = dialer.DialContext

	return &Client{base: base, http: &http.Client{Transport: transport, Timeout: 30 * time.Second}}, nil
}

// normalizeBase trims trailing slashes and a trailing known endpoint path, so
// both "https://host/wg" and "https://host/wg/v1/stateless/configs" work.
func normalizeBase(u string) string {
	b := strings.TrimRight(strings.TrimSpace(u), "/")
	b = strings.TrimSuffix(b, pathConfigs)
	b = strings.TrimSuffix(b, pathRegions)
	return strings.TrimRight(b, "/")
}

// Mint requests a fresh wg-quick config for the given region. The token is sent
// as a bearer header and never logged. The returned string is the raw INI
// config body, validated to look like a real wg-quick config.
func (c *Client) Mint(ctx context.Context, region, token string) (string, error) {
	if region == "" {
		return "", fmt.Errorf("no region given (config file or --region; see `wgss regions`)")
	}
	if token == "" {
		return "", errNoToken
	}
	body, err := json.Marshal(map[string]string{"region": region})
	if err != nil {
		return "", err
	}
	raw, err := c.do(ctx, http.MethodPost, pathConfigs, token, "text/plain, */*", body)
	if err != nil {
		return "", err
	}
	conf := string(raw)
	if err := Validate(conf); err != nil {
		return "", fmt.Errorf("API response is not a usable wg config: %w", err)
	}
	return conf, nil
}

// Regions fetches the selectable regions. The endpoint needs any valid token.
func (c *Client) Regions(ctx context.Context, token string) ([]Region, error) {
	if token == "" {
		return nil, errNoToken
	}
	raw, err := c.do(ctx, http.MethodGet, pathRegions, token, "application/json", nil)
	if err != nil {
		return nil, err
	}
	var regions []Region
	if err := json.Unmarshal(raw, &regions); err != nil {
		return nil, fmt.Errorf("decoding regions response: %w", err)
	}
	sort.Slice(regions, func(i, j int) bool { return regions[i].ID < regions[j].ID })
	return regions, nil
}

var errNoToken = fmt.Errorf("no API token (set WG_SUPERSIMPLE_TOKEN, WG_SUPERSIMPLE_TOKEN_FILE, --token-file, or token_file in config)")

// do performs one request and returns the body, mapping non-200s to a readable
// error (the API's {"error":{code,message}} envelope when present). It never
// echoes the request, which carried the token.
func (c *Client) do(ctx context.Context, method, path, token, accept string, body []byte) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request to API failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("reading API response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp.StatusCode, raw)
	}
	return raw, nil
}

func apiError(status int, body []byte) error {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && env.Error.Code != "" {
		return fmt.Errorf("API error (HTTP %d, %s): %s", status, env.Error.Code, env.Error.Message)
	}
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 300 {
		snippet = snippet[:300] + "…"
	}
	return fmt.Errorf("API returned HTTP %d: %s", status, snippet)
}

// Validate rejects partial/garbage responses, mirroring the reference
// watchdog's checks: an [Interface] section with a PrivateKey, and a Peer
// Endpoint.
func Validate(conf string) error {
	hasInterface, hasPrivateKey, hasEndpoint := false, false, false
	for _, line := range strings.Split(conf, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.EqualFold(t, "[Interface]"):
			hasInterface = true
		case strings.HasPrefix(strings.ToLower(t), "privatekey"):
			hasPrivateKey = true
		case strings.HasPrefix(strings.ToLower(t), "endpoint"):
			hasEndpoint = true
		}
	}
	var missing []string
	if !hasInterface {
		missing = append(missing, "[Interface]")
	}
	if !hasPrivateKey {
		missing = append(missing, "PrivateKey")
	}
	if !hasEndpoint {
		missing = append(missing, "Endpoint")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing: %s", strings.Join(missing, ", "))
	}
	return nil
}

// StripDNS removes DNS= lines from a wg-quick config. wg-quick's DNS handling
// needs resolvconf/resolvectl; strip it if you manage resolv.conf yourself.
func StripDNS(conf string) string {
	var out []string
	for _, line := range strings.Split(conf, "\n") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "dns") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
