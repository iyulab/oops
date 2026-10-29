package cmd

import (
	"fmt"

	"github.com/iyulab/oops/internal/store"
	"github.com/spf13/cobra"
)

func (a *app) tagCmd() *cobra.Command {
	var meta []string
	c := &cobra.Command{
		Use:     "tag <file> [version]",
		Aliases: []string{"mark"},
		Short:   "🏷️  Add key=value to a version (the latest by default) and keep it from being pruned",
		Args:    usageArgs(cobra.RangeArgs(1, 2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := parseMeta(meta)
			if err != nil {
				return err
			}
			if len(m) == 0 {
				return usage(fmt.Errorf("tag needs at least one --meta key=value"))
			}
			n := 0
			if len(args) == 2 {
				if n, err = parseVersion(args[1]); err != nil {
					return err
				}
			}
			s, err := a.storeFor(args[0])
			if err != nil {
				return err
			}
			v, err := s.Tag(args[0], n, m)
			if err != nil {
				return err
			}
			a.emit(map[string]any{"path": args[0], "version": v}, func() {
				a.say("🏷️  #%d of %s is tagged", v.N, args[0])
			})
			return nil
		},
	}
	c.Flags().StringArrayVar(&meta, "meta", nil, "key=value to add (repeatable)")
	return c
}

func (a *app) findCmd() *cobra.Command {
	var where []string
	c := &cobra.Command{
		Use:   "find",
		Short: "🔎 List the versions in the store whose metadata has key=value",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := parseMeta(where)
			if err != nil {
				return err
			}
			if len(w) == 0 {
				return usage(fmt.Errorf("find needs at least one --where key=value"))
			}
			s, err := a.storeHere()
			if err != nil {
				return err
			}
			ms, bad, err := s.Find(w)
			if err != nil {
				return err
			}
			if bad == nil {
				bad = []store.Unreadable{}
			}
			a.emit(map[string]any{"store": s.Root, "matches": ms, "unreadable": bad}, func() {
				if len(ms) == 0 {
					a.say("  Nothing in %s carries that", s.Root)
				}
				for _, m := range ms {
					a.say("  %s  #%d", m.Path, m.Version.N)
				}
				for _, u := range bad {
					a.say("  ⚠️  cannot read %s: %s", u.Dir, u.Error)
				}
			})
			return nil
		},
	}
	c.Flags().StringArrayVar(&where, "where", nil, "Only versions whose metadata has key=value (repeatable)")
	return c
}

func (a *app) rewindCmd() *cobra.Command {
	var where, meta []string
	var pick, actor string
	var dry bool
	c := &cobra.Command{
		Use:   "rewind",
		Short: "⏮️  Put every file back to the version that carries key=value (unsaved changes are kept first)",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := parseMeta(where)
			if err != nil {
				return err
			}
			if len(w) == 0 {
				return usage(fmt.Errorf("rewind needs at least one --where key=value"))
			}
			p := store.Pick(pick)
			if p != store.PickNone && p != store.PickEarliest && p != store.PickLatest {
				return usage(fmt.Errorf("--pick must be earliest or latest"))
			}
			m, err := parseMeta(meta)
			if err != nil {
				return err
			}
			s, err := a.storeHere()
			if err != nil {
				return err
			}
			r, err := s.Rewind(store.RewindOptions{Where: w, Pick: p, DryRun: dry,
				Save: store.SaveOptions{Actor: actor, Meta: m}})
			if err != nil {
				return err
			}
			a.emit(r, func() {
				verb := "back at"
				if r.DryRun {
					verb = "would go back to"
				}
				for _, it := range r.Items {
					a.say("⏮️  %s %s #%d", it.Path, verb, it.Version)
				}
				if len(r.Items) == 0 && r.Failed == nil {
					a.say("  Nothing in the store carries that")
				}
				if r.Failed != nil {
					a.say("✗ Stopped at %s: %s", r.Failed.Path, r.Failed.Message)
					for _, p := range r.NotAttempted {
						a.say("  not reached: %s", p)
					}
				}
				for _, u := range r.Unreadable {
					a.say("  ⚠️  cannot read %s: %s", u.Dir, u.Error)
				}
			})
			if r.Failed != nil {
				return rewindStopped{r.Failed}
			}
			return nil
		},
	}
	c.Flags().StringArrayVar(&where, "where", nil, "Version metadata to look for, key=value (repeatable)")
	c.Flags().StringVar(&pick, "pick", "", "When a file has several such versions: earliest or latest (default: refuse)")
	c.Flags().BoolVar(&dry, "dry-run", false, "Say what would go back, change nothing")
	c.Flags().StringVar(&actor, "actor", "", "Who is rewinding (recorded on the safety versions)")
	c.Flags().StringArrayVar(&meta, "meta", nil, "key=value metadata for the safety versions (repeatable)")
	return c
}

// rewindStopped is the error of a rewind that stopped at a file: the report is already printed, so the exit code
// carries the failure.
type rewindStopped struct{ f *store.RewindFailure }

func (e rewindStopped) Error() string { return "rewind stopped at " + e.f.Path + ": " + e.f.Message }
