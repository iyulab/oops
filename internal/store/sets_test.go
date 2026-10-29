package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// three files saved at "good", each latest version tagged set=A, then all edited and saved again
func setUpTaggedSet(t *testing.T) (*Store, string, []string) {
	t.Helper()
	s, dir := newTestStore(t)
	var files []string
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		f := filepath.Join(dir, n)
		files = append(files, f)
		write(t, f, "good "+n)
		if _, err := s.Save(f, SaveOptions{Kind: KindAuto}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Tag(f, 0, map[string]string{"set": "A"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		write(t, f, "bad "+filepath.Base(f))
		if _, err := s.Save(f, SaveOptions{Kind: KindAuto}); err != nil {
			t.Fatal(err)
		}
	}
	return s, dir, files
}

func TestTagAddsMetaPromotesAndIsIdempotent(t *testing.T) {
	s, dir := newTestStore(t)
	f := filepath.Join(dir, "a.txt")
	write(t, f, "one")
	s.Save(f, SaveOptions{Kind: KindAuto, Meta: map[string]string{"run": "r1"}})
	write(t, f, "two")
	s.Save(f, SaveOptions{Kind: KindAuto})

	v, err := s.Tag(f, 1, map[string]string{"set": "A"})
	if err != nil || v.N != 1 || v.Kind != KindManual || v.Meta["set"] != "A" || v.Meta["run"] != "r1" {
		t.Fatalf("tag #1 keeps what was there and promotes it: %+v %v", v, err)
	}
	ix, _ := s.History(f)
	if ix.Versions[1].Kind != KindAuto || ix.Versions[1].Meta != nil {
		t.Fatalf("a tag touches only its own version: %+v", ix.Versions[1])
	}
	again, err := s.Tag(f, 1, map[string]string{"set": "A"})
	if err != nil || again.N != 1 {
		t.Fatalf("tagging twice: %+v %v", again, err)
	}
	latest, err := s.Tag(f, 0, map[string]string{"set": "B"})
	if err != nil || latest.N != 2 {
		t.Fatalf("0 means the latest: %+v %v", latest, err)
	}
	if _, err := s.Tag(f, 9, map[string]string{"x": "y"}); CodeOf(err) != CodeVersionNotFound {
		t.Fatalf("want version_not_found, got %v", err)
	}
	if _, err := s.Tag(filepath.Join(dir, "none.txt"), 0, map[string]string{"x": "y"}); CodeOf(err) != CodeNotTracked {
		t.Fatalf("want not_tracked, got %v", err)
	}
}

func TestTaggedVersionIsNeverPruned(t *testing.T) {
	s, dir := newTestStore(t)
	f := filepath.Join(dir, "a.txt")
	saveN(t, s, f, KindAuto, "1", "2", "3")
	if _, err := s.Tag(f, 1, map[string]string{"set": "A"}); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if _, err := s.Prune(PrunePolicy{MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	ix, _ := s.History(f)
	found := false
	for _, v := range ix.Versions {
		if v.N == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("the tagged version must survive prune: %+v", ix.Versions)
	}
}

func TestFindAcrossFilesNeedsSomethingToLookFor(t *testing.T) {
	s, _, files := setUpTaggedSet(t)
	ms, bad, err := s.Find(map[string]string{"set": "A"})
	if err != nil || len(bad) != 0 || len(ms) != 3 {
		t.Fatalf("%+v %+v %v", ms, bad, err)
	}
	for i := 1; i < len(ms); i++ {
		if ms[i-1].Path >= ms[i].Path {
			t.Fatalf("matches are ordered by path: %+v", ms)
		}
	}
	if ms, _, _ := s.Find(map[string]string{}); len(ms) != 0 {
		t.Fatalf("asking for nothing finds nothing: %+v", ms)
	}
	if ms, _, _ := s.Find(map[string]string{"set": "B"}); len(ms) != 0 {
		t.Fatalf("no such tag: %+v", ms)
	}
	_ = files
}

func TestRewindPutsTheWholeSetBackAndKeepsWhatWasThere(t *testing.T) {
	s, dir, files := setUpTaggedSet(t)
	other := filepath.Join(dir, "other.txt") // versioned but not in the set: untouched
	write(t, other, "keep me")
	s.Save(other, SaveOptions{})
	write(t, files[1], "bad and unsaved") // b has changes no version holds

	rep, err := s.Rewind(RewindOptions{Where: map[string]string{"set": "A"}, Save: SaveOptions{Actor: "me"}})
	if err != nil || rep.Failed != nil || len(rep.Items) != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	for _, f := range files {
		if got := readFile(t, f); got != "good "+filepath.Base(f) {
			t.Fatalf("%s: %q", f, got)
		}
	}
	if readFile(t, other) != "keep me" {
		t.Fatal("a file outside the set must not be touched")
	}
	// the unsaved edit of b is a saved version now
	ix, _ := s.History(files[1])
	var kept bool
	for _, v := range ix.Versions {
		if v.Kind == KindManual && v.Actor == "me" {
			if b, _ := s.Content(files[1], v.N); string(b) == "bad and unsaved" {
				kept = true
			}
		}
	}
	if !kept {
		t.Fatalf("unsaved content must be kept first: %+v", ix.Versions)
	}
}

func TestRewindLeavesAFileThatAlreadyMatches(t *testing.T) {
	s, _, files := setUpTaggedSet(t)
	// c goes back by hand first, so the rewind finds it already equal
	if _, err := s.Restore(files[2], 1, SaveOptions{}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.History(files[2])
	rep, err := s.Rewind(RewindOptions{Where: map[string]string{"set": "A"}})
	if err != nil || rep.Failed != nil || len(rep.Items) != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	after, _ := s.History(files[2])
	if len(after.Versions) != len(before.Versions) {
		t.Fatalf("an equal file gains no version: %d -> %d", len(before.Versions), len(after.Versions))
	}
}

func TestRewindDryRunChangesNothing(t *testing.T) {
	s, _, files := setUpTaggedSet(t)
	rep, err := s.Rewind(RewindOptions{Where: map[string]string{"set": "A"}, DryRun: true})
	if err != nil || !rep.DryRun || len(rep.Items) != 3 || rep.Items[0].Restored {
		t.Fatalf("%+v %v", rep, err)
	}
	for _, f := range files {
		if got := readFile(t, f); got != "bad "+filepath.Base(f) {
			t.Fatalf("dry run wrote %s: %q", f, got)
		}
	}
}

func TestRewindRefusesAmbiguityUnlessToldWhichOne(t *testing.T) {
	s, dir := newTestStore(t)
	f := filepath.Join(dir, "a.txt")
	for _, c := range []string{"before the run", "mid run", "after"} {
		write(t, f, c)
		meta := map[string]string{}
		if c != "after" {
			meta["run"] = "R" // two versions of this file belong to run R
		}
		s.Save(f, SaveOptions{Kind: KindAuto, Meta: meta})
	}
	w := map[string]string{"run": "R"}
	if _, err := s.Rewind(RewindOptions{Where: w}); CodeOf(err) != CodeAmbiguous {
		t.Fatalf("want ambiguous, got %v", err)
	}
	if readFile(t, f) != "after" {
		t.Fatal("an ambiguous rewind must write nothing")
	}
	if _, err := s.Rewind(RewindOptions{Where: w, Pick: PickEarliest}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, f); got != "before the run" {
		t.Fatalf("earliest: %q", got)
	}
	s.Save(f, SaveOptions{Kind: KindAuto}) // keep the safety state as is
	if _, err := s.Rewind(RewindOptions{Where: w, Pick: PickLatest}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, f); got != "mid run" {
		t.Fatalf("latest: %q", got)
	}
}

func TestRewindNeedsSomethingToLookFor(t *testing.T) {
	s, _, _ := setUpTaggedSet(t)
	if _, err := s.Rewind(RewindOptions{}); err == nil {
		t.Fatal("a rewind with no key=value would touch everything")
	}
}

func TestRewindStopsAtAFailureAndSaysWhatCameBackAndWhatDidNot(t *testing.T) {
	s, _, files := setUpTaggedSet(t)
	// lose the stored content of b's tagged version: that restore cannot happen
	ix, _ := s.History(files[1])
	v := ix.Find(1)
	dir := s.fileDir(files[1])
	for _, gz := range []bool{false, true} {
		os.Remove(blobPath(dir, v.Hash, gz))
	}
	rep, err := s.Rewind(RewindOptions{Where: map[string]string{"set": "A"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed == nil || rep.Failed.Path != files[1] {
		t.Fatalf("it must stop at b: %+v", rep)
	}
	if len(rep.Items)+1+len(rep.NotAttempted) != 3 {
		t.Fatalf("every file is either back, the failure, or not reached: %+v", rep)
	}
	for _, it := range rep.Items {
		if !it.Restored || readFile(t, it.Path) != "good "+filepath.Base(it.Path) {
			t.Fatalf("what is reported as back must be back: %+v", it)
		}
	}
	for _, p := range rep.NotAttempted {
		if readFile(t, p) != "bad "+filepath.Base(p) {
			t.Fatalf("what was not reached must be untouched: %s", p)
		}
	}
}
