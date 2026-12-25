// Package pia talks to the WireGuard provisioning web API.
//
// The API is "stateless": one POST mints a fresh keypair + peer config
// server-side and returns a complete wg-quick INI config in the body.
// There is no separate key-registration step.
package pia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Client mints WireGuard configs from the web API.
type Client struct {
	APIURL string
	HTTP   *http.Client
}

// New builds a Client. If wanIP is non-empty, outbound requests are bound to
// that local source address (useful when re-minting while a tunnel is up, so
// the API call is not trapped inside the tunnel).
func New(apiURL, wanIP string) (*Client, error) {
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

	return &Client{
		APIURL: apiURL,
		HTTP:   &http.Client{Transport: transport, Timeout: 30 * time.Second},
	}, nil
}

// Mint requests a fresh wg-quick config for the given region. The token is
// sent as a bearer header and never logged. The returned string is the raw
// INI config body, validated to look like a real wg-quick config.
func (c *Client) Mint(ctx context.Context, region, token string) (string, error) {
	if c.APIURL == "" {
		return "", fmt.Errorf("api_url is not set (config file or --api-url)")
	}
	if region == "" {
		return "", fmt.Errorf("no region given (config file or --region)")
	}
	if token == "" {
		return "", fmt.Errorf("no API token (set WG_SUPERSIMPLE_TOKEN, WG_SUPERSIMPLE_TOKEN_FILE, --token-file, or token_file in config)")
	}

	body, err := json.Marshal(map[string]string{"region": region})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/plain, */*")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("request to API failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("reading API response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// Deliberately do not echo the request (it carried the token).
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 300 {
			snippet = snippet[:300] + "…"
		}
		return "", fmt.Errorf("API returned HTTP %d: %s", resp.StatusCode, snippet)
	}

	conf := string(raw)
	if err := Validate(conf); err != nil {
		return "", fmt.Errorf("API response is not a usable wg config: %w", err)
	}
	return conf, nil
}

// Validate rejects partial/garbage responses, mirroring the reference
// watchdog's checks: it must have an [Interface] section with a PrivateKey,
// and a Peer Endpoint.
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
