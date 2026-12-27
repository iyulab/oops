package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDamagedContentIsAnErrorAndSavingRepairsIt(t *testing.T) {
	data := []byte("the content of a version")
	for _, was := range []bool{false, true} {
		for _, now := range []bool{false, true} {
			for _, damage := range []string{"", "something else"} {
				dir := t.TempDir()
				h, err := putBlob(dir, data, was)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(blobPath(dir, h, was), []byte(damage), 0o644); err != nil {
					t.Fatal(err)
				}
				if b, err := getBlob(dir, h); CodeOf(err) != CodeVersionNotFound {
					t.Fatalf("gz=%v: damaged content read as %q, %v", was, b, err)
				}
				if _, err := putBlob(dir, data, now); err != nil {
					t.Fatal(err)
				}
				if b, err := getBlob(dir, h); err != nil || string(b) != string(data) {
					t.Fatalf("not repaired: %q, %v", b, err)
				}
				if es, _ := os.ReadDir(filepath.Join(dir, "blobs")); len(es) != 1 {
					t.Fatalf("copies left: %v", es)
				}
			}
		}
	}
}

func TestRestoreRefusesDamagedContent(t *testing.T) {
	s, dir := newTestStore(t)
	f := filepath.Join(dir, "a.txt")
	write(t, f, "v1")
	s.Save(f, SaveOptions{})
	write(t, f, "v2")
	s.Save(f, SaveOptions{})
	h := HashBytes([]byte("v1"))
	for _, gz := range []bool{false, true} {
		if p := blobPath(s.fileDir(f), h, gz); os.Truncate(p, 0) == nil {
			t.Logf("emptied %s", p)
		}
	}
	if _, err := s.Restore(f, 1, SaveOptions{}); CodeOf(err) != CodeVersionNotFound {
		t.Fatalf("restore of damaged content: %v", err)
	}
	if b, _ := os.ReadFile(f); string(b) != "v2" {
		t.Fatalf("file changed: %q", b)
	}
}
