package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadParses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := `# comment
api_url = "https://api.example.com/x"
interface = wg3   # inline comment
region = 'de_germany-so'
regions = "a, b  c,,d"
wan_ip = 1.2.3.4
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIURL != "https://api.example.com/x" {
		t.Errorf("APIURL = %q", cfg.APIURL)
	}
	if cfg.Interface != "wg3" {
		t.Errorf("Interface = %q", cfg.Interface)
	}
	if cfg.Region != "de_germany-so" {
		t.Errorf("Region = %q", cfg.Region)
	}
	if cfg.WANIP != "1.2.3.4" {
		t.Errorf("WANIP = %q", cfg.WANIP)
	}
	if want := []string{"a", "b", "c", "d"}; !reflect.DeepEqual(cfg.Regions, want) {
		t.Errorf("Regions = %#v, want %#v", cfg.Regions, want)
	}
}

func TestLoadMissingReturnsDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err == nil {
		t.Fatal("expected error for explicit missing path")
	}
	_ = cfg
}

func TestLoadUnknownKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.toml")
	os.WriteFile(path, []byte("bogus = 1\n"), 0o600)
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for unknown key")
	}
}

func TestScaffoldAnonymous(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.toml")
	if err := Scaffold(path); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("scaffolded config does not parse: %v", err)
	}
	// Must be a placeholder, never a real host.
	if cfg.APIURL != "https://your-wg-api.example.com/wg/v1/stateless/configs" {
		t.Errorf("scaffold api_url not a placeholder: %q", cfg.APIURL)
	}
	if err := Scaffold(path); err == nil {
		t.Error("Scaffold should refuse to overwrite")
	}
}
