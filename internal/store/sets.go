package store

import (
	"errors"
	"sort"
)

// A version carries metadata (key=value). A caller that wants several files to go back together puts one tag on
// the version of each - the store has no notion of what the files are for. Tag adds the tag to a version that
// already exists, Find lists the versions that carry it, Rewind puts them back.

// Tag adds meta to version n of file (n = 0: the latest). A key that is already there takes the new value.
// A tagged version is one somebody chose to keep, so it becomes a saved version: prune never removes it.
// Tagging a version that already carries exactly these values changes nothing.
func (s *Store) Tag(file string, n int, meta map[string]string) (Version, error) {
	abs, err := absPath(file)
	if err != nil {
		return Version{}, err
	}
	if _, err := s.index(abs); err != nil { // before locking: a lock would create the directory
		return Version{}, err
	}
	dir := s.fileDir(abs)
	unlock, err := lockFile(dir, s.LockTimeout)
	if err != nil {
		return Version{}, err
	}
	defer unlock()
	ix, err := s.index(abs)
	if err != nil {
		return Version{}, err
	}
	var v *Version
	if n == 0 {
		v = ix.Latest()
	} else {
		v = ix.Find(n)
	}
	if v == nil {
		return Version{}, errf(CodeVersionNotFound, "version #%d not found for %s", n, abs)
	}
	changed := v.Kind != KindManual
	for k, val := range meta {
		if v.Meta[k] != val {
			changed = true
		}
	}
	if !changed {
		return *v, nil
	}
	if v.Meta == nil {
		v.Meta = map[string]string{}
	}
	for k, val := range meta {
		v.Meta[k] = val
	}
	v.Kind = KindManual
	if err := s.saveIx(ix, dir); err != nil {
		return Version{}, err
	}
	return *v, nil
}

// Match is one version that carries the metadata asked for.
type Match struct {
	Path    string  `json:"path"`
	Version Version `json:"version"`
}

func carries(v Version, where map[string]string) bool {
	if len(where) == 0 {
		return false // asking for nothing is not asking for everything
	}
	for k, want := range where {
		if got, ok := v.Meta[k]; !ok || got != want {
			return false
		}
	}
	return true
}

// Find lists, across the whole store, the versions whose metadata has every key=value in where, ordered by path
// and then by version. Histories whose index cannot be read are reported, not skipped silently.
func (s *Store) Find(where map[string]string) ([]Match, []Unreadable, error) {
	ixs, bad, err := s.Files()
	if err != nil {
		return nil, nil, err
	}
	out := []Match{}
	for _, ix := range ixs {
		for _, v := range ix.Versions {
			if carries(v, where) {
				out = append(out, Match{Path: ix.Path, Version: v})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Version.N < out[j].Version.N
	})
	return out, bad, nil
}

// Pick says which version to use when a file has more than one that carries the metadata.
type Pick string

const (
	PickNone     Pick = ""         // more than one match for a file is an error
	PickEarliest Pick = "earliest" // the oldest: the state from before a series of changes began
	PickLatest   Pick = "latest"
)

// RewindOptions describes a Rewind.
type RewindOptions struct {
	Where  map[string]string
	Pick   Pick
	DryRun bool
	Save   SaveOptions // actor and metadata of the safety version each restore may keep
}

// RewindItem is one file of a Rewind.
type RewindItem struct {
	Path        string   `json:"path"`
	Version     int      `json:"version"`
	Restored    bool     `json:"restored"`
	SavedBefore *Version `json:"savedBefore,omitempty"`
}

// RewindFailure names the file a Rewind stopped at.
type RewindFailure struct {
	Path    string `json:"path"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

// RewindReport says what a Rewind did. It stops at the first failure and reports what had already come back and what it
// did not reach: every file that came back has its own safety version, so nothing is lost either way.
type RewindReport struct {
	DryRun       bool           `json:"dryRun"`
	Items        []RewindItem   `json:"items"`
	Failed       *RewindFailure `json:"failed"`
	NotAttempted []string       `json:"notAttempted"`
	Unreadable   []Unreadable   `json:"unreadable"`
}

// Rewind puts every file that has a version carrying where back to that version. A file with no such version is left
// alone. All the affected histories are locked, in a fixed order, for the whole call, so a save cannot slip in between
// two restores and two Rewinds cannot deadlock. As in Restore, content on disk that matches no version is kept as a
// saved version first. Nothing is written with DryRun.
func (s *Store) Rewind(o RewindOptions) (RewindReport, error) {
	rep := RewindReport{DryRun: o.DryRun, Items: []RewindItem{}, NotAttempted: []string{}, Unreadable: []Unreadable{}}
	if len(o.Where) == 0 {
		return rep, errors.New("rewind needs at least one key=value to look for")
	}
	cands, bad, err := s.Find(o.Where)
	if err != nil {
		return rep, err
	}
	rep.Unreadable = append(rep.Unreadable, bad...)
	paths := []string{}
	seen := map[string]bool{}
	for _, m := range cands {
		if !seen[m.Path] {
			seen[m.Path] = true
			paths = append(paths, m.Path)
		}
	}
	// lock every affected history, ordered by directory, before reading anything again
	type target struct{ abs, dir string }
	targets := make([]target, 0, len(paths))
	for _, p := range paths {
		targets = append(targets, target{abs: p, dir: s.fileDir(p)})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].dir < targets[j].dir })
	if !o.DryRun {
		for _, t := range targets {
			unlock, err := lockFile(t.dir, s.LockTimeout)
			if err != nil {
				return rep, err
			}
			defer unlock()
		}
	}
	// choose the version for each file from the index as it is now, under the locks
	type step struct {
		abs, dir string
		n        int
	}
	steps := make([]step, 0, len(targets))
	for _, t := range targets {
		ix, err := s.loadIx(t.dir)
		if err != nil {
			return rep, err
		}
		if ix == nil {
			continue
		}
		var hits []int
		for _, v := range ix.Versions {
			if carries(v, o.Where) {
				hits = append(hits, v.N)
			}
		}
		switch {
		case len(hits) == 0:
			continue
		case len(hits) > 1 && o.Pick == PickNone:
			return rep, errf(CodeAmbiguous, "%s has %d versions that carry this; say which with --pick earliest or --pick latest", ix.Path, len(hits))
		case len(hits) > 1 && o.Pick == PickLatest:
			steps = append(steps, step{ix.Path, t.dir, hits[len(hits)-1]})
		default: // one match, or earliest (versions are stored oldest first)
			steps = append(steps, step{ix.Path, t.dir, hits[0]})
		}
	}
	if o.DryRun {
		for _, st := range steps {
			rep.Items = append(rep.Items, RewindItem{Path: st.abs, Version: st.n})
		}
		return rep, nil
	}
	for i, st := range steps {
		r, err := s.restoreLocked(st.abs, st.dir, st.n, o.Save)
		if err != nil {
			f := &RewindFailure{Path: st.abs, Message: err.Error()}
			if c := CodeOf(err); c != "" {
				f.Code = string(c)
			}
			rep.Failed = f
			for _, rest := range steps[i+1:] {
				rep.NotAttempted = append(rep.NotAttempted, rest.abs)
			}
			return rep, nil
		}
		rep.Items = append(rep.Items, RewindItem{Path: st.abs, Version: st.n, Restored: true, SavedBefore: r.SavedBefore})
	}
	return rep, nil
}
