package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestIsNewer(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"v0.10.0", "0.9.0", true},
		{"0.9.0", "0.10.0", false},
		{"v0.5.0", "v0.5.0", false},
		{"0.5.1", "0.5.0", true},
		{"1.0", "0.9.9", true},
		{"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.1", "1.0.0", false},
		{"1.0.0-rc.10", "1.0.0-rc.9", true},
		{"1.0.0-rc.1", "1.0.0-rc", true},
		{"1.0.0+b2", "1.0.0+b1", false},
		{"v1.0.0", "dev", false},
		{"nightly", "0.5.0", false},
	} {
		if got := isNewer(tt.a, tt.b); got != tt.want {
			t.Errorf("isNewer(%q, %q) = %v", tt.a, tt.b, got)
		}
	}
}

// TestHelperRunning is not a test: it is the binary that is replaced while it runs.
func TestHelperRunning(t *testing.T) {
	if os.Getenv("OOPS_TEST_HELPER") == "" {
		t.Skip("helper process")
	}
	fmt.Println("running")
	os.Stdin.Read(make([]byte, 1)) // until the parent closes stdin
}

func TestReplaceRunningExecutable(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "oops.exe")
	if err := os.WriteFile(target, body, 0o755); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(target, "-test.run=TestHelperRunning$")
	c.Env = append(os.Environ(), "OOPS_TEST_HELPER=1")
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Wait()
	defer in.Close()
	if _, err := out.Read(make([]byte, 7)); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(t.TempDir(), "new")
	os.WriteFile(src, []byte("new binary"), 0o600)
	if err := replaceExecutable(src, target); err != nil {
		t.Fatalf("replace while running: %v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "new binary" {
		t.Fatalf("content: %d bytes", len(got))
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o755 {
			t.Fatalf("mode %v", fi.Mode())
		}
		if es, _ := os.ReadDir(dir); len(es) != 1 {
			t.Fatalf("left behind: %v", es)
		}
	}
}

func archive(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		z := zip.NewWriter(&buf)
		w, _ := z.Create("oops.exe")
		w.Write([]byte(content))
		z.Close()
		return buf.Bytes()
	}
	g := gzip.NewWriter(&buf)
	w := tar.NewWriter(g)
	w.WriteHeader(&tar.Header{Name: "oops", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))})
	w.Write([]byte(content))
	w.Close()
	g.Close()
	return buf.Bytes()
}

func TestDownloadAndInstallChecksTheDownload(t *testing.T) {
	name := GetAssetName()
	body := archive(t, "new binary")
	good := fmt.Sprintf("%x", sha256.Sum256(body))
	for _, tt := range []struct {
		name, sums, wantErr string
	}{
		{"match", "aa  other.zip\n" + good + "  " + name + "\n", ""},
		{"binary mode, upper case, CRLF", strings.ToUpper(good) + " *" + name + "\r\n", ""},
		{"mismatch", strings.Repeat("0", 64) + "  " + name + "\n", "does not match"},
		{"not listed", good + "  other.zip\n", "does not list"},
		{"no checksum file", "", "has no SHA256SUMS"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/sums" {
					w.Write([]byte(tt.sums))
					return
				}
				w.Write(body)
			}))
			defer srv.Close()
			rel := &Release{Assets: []Asset{{Name: name, BrowserDownloadURL: srv.URL + "/asset"}}}
			if tt.sums != "" {
				rel.Assets = append(rel.Assets, Asset{Name: ChecksumsName, BrowserDownloadURL: srv.URL + "/sums"})
			}
			target := filepath.Join(t.TempDir(), "oops")
			os.WriteFile(target, []byte("old binary"), 0o755)

			err := downloadAndInstall(rel, FindAsset(rel), target)
			want := "new binary"
			if tt.wantErr != "" {
				want = "old binary"
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("want %q, got %v", tt.wantErr, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(target); string(got) != want {
				t.Fatalf("installed %q, want %q", got, want)
			}
		})
	}
}
