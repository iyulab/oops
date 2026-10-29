package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// two files in one store: both saved, tagged set=A, then both changed and saved again
func taggedPair(t *testing.T) (st string, files []string) {
	t.Helper()
	dir := t.TempDir()
	st = filepath.Join(dir, "st")
	for _, n := range []string{"a.txt", "b.txt"} {
		f := filepath.Join(dir, n)
		files = append(files, f)
		os.WriteFile(f, []byte("good "+n), 0o644)
		run(t, "--store", st, "save", f, "--auto")
		if r := run(t, "--store", st, "--json", "tag", f, "--meta", "set=A"); r.code != 0 {
			t.Fatalf("tag: %+v", r)
		}
		os.WriteFile(f, []byte("bad "+n), 0o644)
		run(t, "--store", st, "save", f, "--auto")
	}
	return st, files
}

func TestTagFindRewindRoundTrip(t *testing.T) {
	st, files := taggedPair(t)

	m := jsonOf(t, run(t, "--store", st, "--json", "find", "--where", "set=A").stdout)
	if ms := m["matches"].([]any); len(ms) != 2 {
		t.Fatalf("find: %v", m)
	}

	r := run(t, "--store", st, "--json", "rewind", "--where", "set=A", "--dry-run")
	m = jsonOf(t, r.stdout)
	if r.code != 0 || m["dryRun"] != true || len(m["items"].([]any)) != 2 {
		t.Fatalf("dry run: %s", r.stdout)
	}
	if b, _ := os.ReadFile(files[0]); string(b) != "bad a.txt" {
		t.Fatalf("dry run wrote: %q", b)
	}

	r = run(t, "--store", st, "--json", "rewind", "--where", "set=A", "--actor", "me")
	m = jsonOf(t, r.stdout)
	if r.code != 0 || m["failed"] != nil || len(m["items"].([]any)) != 2 {
		t.Fatalf("rewind: %s", r.stdout)
	}
	for _, f := range files {
		if b, _ := os.ReadFile(f); !strings.HasPrefix(string(b), "good ") {
			t.Fatalf("%s: %q", f, b)
		}
	}
}

func TestTagAndRewindUsageErrors(t *testing.T) {
	st, files := taggedPair(t)
	if r := run(t, "--store", st, "tag", files[0]); r.code != 2 {
		t.Fatalf("tag without --meta: %+v", r)
	}
	if r := run(t, "--store", st, "find"); r.code != 2 {
		t.Fatalf("find without --where: %+v", r)
	}
	if r := run(t, "--store", st, "rewind"); r.code != 2 {
		t.Fatalf("rewind without --where: %+v", r)
	}
	if r := run(t, "--store", st, "rewind", "--where", "set=A", "--pick", "middle"); r.code != 2 {
		t.Fatalf("bad --pick: %+v", r)
	}
	if r := run(t, "--store", st, "--json", "tag", files[0], "9", "--meta", "x=y"); r.code != 4 {
		t.Fatalf("tag of a missing version is version_not_found (4): %+v", r)
	}
}

func TestRewindAmbiguousIsExit8AndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	st := filepath.Join(dir, "st")
	f := filepath.Join(dir, "a.txt")
	for _, c := range []string{"one", "two", "three"} {
		os.WriteFile(f, []byte(c), 0o644)
		run(t, "--store", st, "save", f, "--auto", "--meta", "run=R")
	}
	r := run(t, "--store", st, "--json", "rewind", "--where", "run=R")
	if r.code != 8 || jsonOf(t, r.stdout)["error"].(map[string]any)["code"] != "ambiguous" {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(f); string(b) != "three" {
		t.Fatalf("wrote on ambiguity: %q", b)
	}
	if r := run(t, "--store", st, "rewind", "--where", "run=R", "--pick", "earliest"); r.code != 0 {
		t.Fatalf("earliest: %+v", r)
	}
	if b, _ := os.ReadFile(f); string(b) != "one" {
		t.Fatalf("earliest: %q", b)
	}
}

func TestRewindStoppedIsExit9WithOneJSONObject(t *testing.T) {
	st, files := taggedPair(t)
	// lose the stored content of a tagged version: that restore cannot happen
	blobs, _ := filepath.Glob(filepath.Join(st, "files", "*", "blobs", "*"))
	for _, b := range blobs {
		os.Remove(b) // every blob of the store: the first restore already fails
	}
	_ = files
	r := run(t, "--store", st, "--json", "rewind", "--where", "set=A")
	m := jsonOf(t, r.stdout) // exactly one object, the report - not a report and an error
	if r.code != 9 || m["failed"] == nil {
		t.Fatalf("%d %s", r.code, r.stdout)
	}
}
