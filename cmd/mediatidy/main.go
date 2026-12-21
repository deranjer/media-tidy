// Command mediatidy inspects and rewrites the audio and subtitle tracks
// of media files without re-encoding.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/rules"
)

const usage = `mediatidy: reorder and remove audio and subtitle tracks, no re-encoding.

Usage:
  mediatidy probe [-json] FILE...
  mediatidy plan  (-rules RULES.json | -tracks LIST) FILE...
  mediatidy apply (-rules RULES.json | -tracks LIST) (-out NEW_FILE | -in-place [-backup-dir DIR]) FILE...

  -tracks lists the tracks to keep, in order: v0, a1, s2 are the first video,
  second audio and third subtitle track. Add * for default, ! for forced.
  Example: -tracks "a1*,a0,s0!"  keeps audio 2 (default) then audio 1, and
  subtitle 1 marked forced; other audio and subtitles are dropped.

  -in-place writes a copy, checks it, moves the original into
  .media-tidy-trash next to the file (or -backup-dir), then puts the
  copy in its place.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "probe":
		err = probe(os.Args[2:])
	case "plan":
		err = run(ctx, os.Args[2:], false)
	case "apply":
		err = run(ctx, os.Args[2:], true)
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func probe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("no files given")
	}
	var all []*media.File
	for _, p := range fs.Args() {
		f, err := probeFile(p)
		if err != nil {
			return err
		}
		if *asJSON {
			all = append(all, f)
			continue
		}
		fmt.Printf("%s  (%s, %.0fs)\n", f.Path, f.Container, f.Duration)
		printTracks(os.Stdout, "  ", f.Tracks)
		fmt.Println()
	}
	if *asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(all)
	}
	return nil
}

func probeFile(p string) (*media.File, error) {
	b, err := apply.BackendFor(p)
	if err != nil {
		return nil, err
	}
	return b.Probe(p)
}

func flags(t media.Track) string {
	var f []string
	if t.Default {
		f = append(f, "default")
	}
	if t.Forced {
		f = append(f, "forced")
	}
	if t.HearingImpaired {
		f = append(f, "sdh")
	}
	if t.Commentary {
		f = append(f, "commentary")
	}
	return strings.Join(f, ",")
}

func printTracks(w io.Writer, prefix string, ts []media.Track) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, prefix+"TRACK\tTYPE\tLANG\tCODEC\tCH\tFLAGS\tNAME")
	for _, t := range ts {
		ch := ""
		if t.Channels > 0 {
			ch = fmt.Sprint(t.Channels)
		}
		fmt.Fprintf(tw, prefix+"%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.Selector(), t.Type, t.Language, t.Codec, ch, flags(t), t.Name)
	}
	tw.Flush()
}

// planned shows the output tracks as the source tracks with new flags.
func planned(f *media.File, p media.Plan) []media.Track {
	var out []media.Track
	for _, pt := range p.Tracks {
		t, _ := f.Track(pt.Number)
		t.Default, t.Forced = pt.Default, pt.Forced
		if pt.Name != nil {
			t.Name = *pt.Name
		}
		out = append(out, t)
	}
	return out
}

func run(ctx context.Context, args []string, doApply bool) error {
	name := "plan"
	if doApply {
		name = "apply"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	rulesPath := fs.String("rules", "", "rules JSON file")
	tracks := fs.String("tracks", "", "tracks to keep, in order, e.g. \"a1*,a0,s0\"")
	out := fs.String("out", "", "write the new file here (one input only)")
	inPlace := fs.Bool("in-place", false, "replace the file, keeping the original in the backup folder")
	backupDir := fs.String("backup-dir", "", "where originals go (default .media-tidy-trash next to each file)")
	noVerify := fs.Bool("no-verify", false, "skip checking the new file")
	fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("no files given")
	}
	if (*rulesPath == "") == (*tracks == "") {
		return errors.New("give exactly one of -rules or -tracks")
	}
	if doApply && (*out == "") == !*inPlace {
		return errors.New("give exactly one of -out or -in-place")
	}
	if *out != "" && fs.NArg() != 1 {
		return errors.New("-out takes one input file")
	}
	var rl rules.Rules
	if *rulesPath != "" {
		var err error
		if rl, err = rules.Load(*rulesPath); err != nil {
			return err
		}
	}
	failed := 0
	for _, p := range fs.Args() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := one(ctx, p, rl, *rulesPath != "", *tracks, doApply, *out, *backupDir, !*noVerify); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d files failed", failed, fs.NArg())
	}
	return nil
}

func one(ctx context.Context, path string, rl rules.Rules, useRules bool, tracks string, doApply bool, out, backupDir string, verify bool) error {
	b, err := apply.BackendFor(path)
	if err != nil {
		return err
	}
	src, err := b.Probe(path)
	if err != nil {
		return err
	}
	var plan media.Plan
	if useRules {
		plan = rules.Build(src, rl)
	} else if plan, err = rules.Manual(src, tracks); err != nil {
		return err
	}
	if err := plan.Validate(src); err != nil {
		return err
	}
	fmt.Printf("%s\n  before:\n", path)
	printTracks(os.Stdout, "    ", src.Tracks)
	if plan.IsNoop(src) {
		fmt.Println("  no change needed")
		return nil
	}
	fmt.Println("  after:")
	printTracks(os.Stdout, "    ", planned(src, plan))
	if !doApply {
		return nil
	}
	if out != "" {
		res, err := apply.ToFile(ctx, b, src, out, plan, verify)
		if err != nil {
			return err
		}
		fmt.Printf("  wrote %s (%d MB)\n", out, res.BytesOut>>20)
		return nil
	}
	o, err := apply.InPlace(ctx, b, src, plan, apply.Options{BackupDir: backupDir, NoVerify: !verify})
	if err != nil {
		return err
	}
	fmt.Printf("  replaced; original kept at %s\n", o.Backup)
	return nil
}
