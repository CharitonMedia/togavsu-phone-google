package phonegoogle_test

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func files(t *testing.T) map[string][]byte {
	t.Helper()
	f, err := modulekit.ReadDir("package")
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := phonegoogle.Files()
	if err != nil {
		t.Fatal(err)
	}
	if len(f) != len(embedded) {
		t.Fatalf("package dir %d files, embedded %d", len(f), len(embedded))
	}
	for k, v := range f {
		if string(embedded[k]) != string(v) {
			t.Fatalf("embedded %s differs from package directory", k)
		}
	}
	return f
}

func TestPackageCheck(t *testing.T) {
	f := files(t)
	ip, err := modulekit.Installable(f)
	if err != nil {
		t.Fatalf("pending.yaml doesn't cover every refusal: %v", err)
	}
	if _, ok := ip.Files[modulekit.PendingFile]; ok {
		t.Fatal("installable package ships pending.yaml")
	}
	if refs := modulekit.CheckAll(ip.Files); len(refs) != 0 {
		t.Fatalf("installable refused: %v", refs)
	}
	for _, e := range ip.Unused {
		t.Errorf("pending %s (%s) holds nothing back; delete its entry", e.Part(), e.Core)
	}
}

func TestPackageSign(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signed, ip, err := modulekit.BuildInstallable(priv, files(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(ip.Files) == 0 {
		t.Fatal("empty installable")
	}
	if _, _, err := modulekit.VerifyFile(signed, []modulekit.TrustedKey{modulekit.Trust(pub)}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSource(t *testing.T) {
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	if err := modulekit.CheckSource(root); err != nil {
		t.Fatal(err)
	}
}

func TestGuardedClientRefusesGoogle(t *testing.T) {
	c := phonegoogle.GuardedClient(nil)
	_, err := c.Get("https://www.googleapis.com/calendar/v3/calendars/primary/events")
	if err == nil || !strings.Contains(err.Error(), "refusing Google host") {
		t.Fatalf("want refuse Google host, got %v", err)
	}
}

func TestNoCredentialsInTree(t *testing.T) {
	err := filepath.Walk(".", func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		base := filepath.Base(path)
		if base == ".env" || strings.Contains(strings.ToLower(base), "credential") {
			t.Errorf("credential-like file %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
