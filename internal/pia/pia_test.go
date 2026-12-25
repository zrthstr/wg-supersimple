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

const regionsJSON = `[{"ID":"de_germany-so","Name":"Germany Streaming Optimized","Country":"DE","PortForward":false,"Geo":false},{"ID":"swiss","Name":"Switzerland","Country":"CH","PortForward":true,"Geo":false}]`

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

func TestNormalizeBase(t *testing.T) {
	cases := map[string]string{
		"https://h/wg":                       "https://h/wg",
		"https://h/wg/":                      "https://h/wg",
		"https://h/wg/v1/stateless/configs":  "https://h/wg",
		"https://h/wg/v1/pia/regions":        "https://h/wg",
		"https://h/wg/v1/stateless/configs/": "https://h/wg",
	}
	for in, want := range cases {
		if got := normalizeBase(in); got != want {
			t.Errorf("normalizeBase(%q) = %q, want %q", in, got, want)
		}
	}
}

func newMock(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var auths []string
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/stateless/configs", func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"region":"de_germany-so"`) {
			http.Error(w, "bad region", http.StatusBadRequest)
			return
		}
		w.Write([]byte(goodConf))
	})
	mux.HandleFunc("/v1/pia/regions", func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(regionsJSON))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &auths
}

func TestMint(t *testing.T) {
	srv, auths := newMock(t)
	c, err := New(srv.URL+"/", "") // trailing slash tolerated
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
	if len(*auths) != 1 || (*auths)[0] != "Bearer sekret" {
		t.Errorf("auth = %v", *auths)
	}
}

func TestRegions(t *testing.T) {
	srv, _ := newMock(t)
	c, _ := New(srv.URL, "")
	regions, err := c.Regions(context.Background(), "tok")
	if err != nil {
		t.Fatalf("Regions: %v", err)
	}
	if len(regions) != 2 {
		t.Fatalf("got %d regions", len(regions))
	}
	// sorted by ID: "de_germany-so" < "swiss"
	if regions[0].ID != "de_germany-so" || regions[1].ID != "swiss" {
		t.Errorf("unexpected order: %+v", regions)
	}
	if !regions[1].PortForward {
		t.Errorf("swiss should be port-forward: %+v", regions[1])
	}
}

func TestRegionsAndMintRequireToken(t *testing.T) {
	srv, _ := newMock(t)
	c, _ := New(srv.URL, "")
	if _, err := c.Regions(context.Background(), ""); err == nil {
		t.Error("Regions with no token should error")
	}
	if _, err := c.Mint(context.Background(), "de_germany-so", ""); err == nil {
		t.Error("Mint with no token should error")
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

func TestErrorEnvelopeDoesNotLeakToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"code":"unauthorized","message":"bad token"}}`))
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "")
	_, err := c.Mint(context.Background(), "r", "super-secret-token")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "unauthorized") {
		t.Errorf("want parsed error code, got: %v", err)
	}
	if strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("error leaked token: %v", err)
	}
}

func TestNewRequiresAPIURL(t *testing.T) {
	if _, err := New("", ""); err == nil {
		t.Fatal("expected error for empty api_url")
	}
}
