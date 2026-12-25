package pia

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const goodConf = `[Interface]
PrivateKey = aGVsbG8=
Address = 10.0.0.2/32
DNS = 10.0.0.1

[Peer]
PublicKey = d29ybGQ=
Endpoint = 203.0.113.5:1337
AllowedIPs = 0.0.0.0/0
`

func TestValidate(t *testing.T) {
	if err := Validate(goodConf); err != nil {
		t.Fatalf("good config rejected: %v", err)
	}
	cases := map[string]string{
		"missing interface":  "PrivateKey = x\nEndpoint = y:1\n",
		"missing privatekey": "[Interface]\nEndpoint = y:1\n",
		"missing endpoint":   "[Interface]\nPrivateKey = x\n",
		"empty":              "",
	}
	for name, conf := range cases {
		if err := Validate(conf); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}

func TestStripDNS(t *testing.T) {
	out := StripDNS(goodConf)
	if strings.Contains(strings.ToLower(out), "dns") {
		t.Errorf("DNS line not stripped:\n%s", out)
	}
	if err := Validate(out); err != nil {
		t.Errorf("stripped config no longer valid: %v", err)
	}
}

func TestMint(t *testing.T) {
	var gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Write([]byte(goodConf))
	}))
	defer srv.Close()

	c, err := New(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := c.Mint(context.Background(), "de_germany-so", "sekret")
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	if conf != goodConf {
		t.Errorf("config mismatch")
	}
	if gotAuth != "Bearer sekret" {
		t.Errorf("auth header = %q", gotAuth)
	}
	if !strings.Contains(gotBody, `"region":"de_germany-so"`) {
		t.Errorf("body = %q", gotBody)
	}
}

func TestMintRejectsGarbage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not a wg config"))
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "")
	if _, err := c.Mint(context.Background(), "r", "t"); err == nil {
		t.Fatal("expected error for garbage response")
	}
}

func TestMintErrorDoesNotLeakToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "")
	_, err := c.Mint(context.Background(), "r", "super-secret-token")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("error leaked token: %v", err)
	}
}
