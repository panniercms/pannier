// Command pannier-new makes a new site from a Pannier starter (ADR 0037):
//
//	go run github.com/panniercms/pannier/cmd/pannier-new@latest mysite --starter journal
//
// It downloads the starter at the same version as itself through the Go
// module proxy, as `go get` does, and copies it into the new directory. It
// then gives the copy its own module path, makes it depend on that Pannier
// release, writes .env with a new key, and with --setup creates the
// database and loads the demo content.
//
// The new site is the user's own application; nothing ties it to the
// starter afterwards. It imports only the standard library, so `go run
// …@latest` downloads nothing but Pannier's module.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// starters lists the starters with one line each, for --list. Each is a
// directory under starters/ in Pannier's repository, and a nested module,
// github.com/panniercms/pannier/starters/<name>, tagged with every release.
var starters = []struct{ name, about string }{
	{"studio", "A small studio's site in English, in three themes: services, team, testimonials, pages built from blocks, a contact form."},
	{"journal", "A magazine in English, in three themes: articles, authors, topics, pages built from blocks, forms, Atom feeds."},
	{"fernhallow", "A six-room guesthouse in English, French and German where guests book a room: pages built from sections, rooms, bookings as data with overlap and capacity rules, a confirmation email."},
}

const (
	pannierModule = "github.com/panniercms/pannier"
	startersPath  = pannierModule + "/starters/"
	defaultSource = "studio"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		var usage usageError
		if errors.As(err, &usage) {
			fmt.Fprintf(os.Stderr, "pannier-new: %v\n\nRun pannier-new -h for help.\n", err)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "pannier-new: %v\n", err)
		os.Exit(1)
	}
}

type usageError struct{ error }

// options are the command line's.
type options struct {
	dir     string
	starter string
	module  string
	version string
	from    string
	setup   bool
	noSeed  bool
	list    bool
	// starterSet is whether --starter was given, rather than its default.
	starterSet bool
}

func parse(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("pannier-new", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.starter, "starter", defaultSource, "the starter to copy; --list shows them")
	fs.StringVar(&o.module, "module", "", "the new site's module path, such as example.com/mysite (default: the directory's name)")
	fs.StringVar(&o.version, "version", "", "the Pannier release to use, such as v0.1.0 (default: pannier-new's own version)")
	fs.StringVar(&o.from, "from", "", "copy the starter from this directory, such as ./starters/journal in a Pannier checkout, and build against that checkout")
	fs.BoolVar(&o.setup, "setup", false, "also create the database and load the demo content")
	fs.BoolVar(&o.noSeed, "no-seed", false, "leave out the demo content (seed/)")
	fs.BoolVar(&o.list, "list", false, "list the starters and stop")
	fs.Usage = func() {
		say(stderr, "Usage: pannier-new [flags] <directory>\n\nMakes a new Pannier site in <directory> from a starter.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	// Flags may come before or after the directory.
	for {
		if err := fs.Parse(args); err != nil {
			return o, err
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		if o.dir != "" {
			return o, usageError{fmt.Errorf("one directory only, not %q and %q", o.dir, args[0])}
		}
		o.dir, args = args[0], args[1:]
	}
	fs.Visit(func(f *flag.Flag) { o.starterSet = o.starterSet || f.Name == "starter" })
	if o.list {
		return o, nil
	}
	if o.dir == "" {
		return o, usageError{errors.New("name the directory to make the site in, such as pannier-new mysite")}
	}
	if o.from != "" && o.version != "" {
		return o, usageError{errors.New("--from and --version cannot be used together: --from builds against the checkout the starter is in")}
	}
	if !validName(o.starter) {
		return o, usageError{fmt.Errorf("%q is not a starter's name; --list shows them", o.starter)}
	}
	return o, nil
}

func run(args []string, stdout, stderr io.Writer) error {
	o, err := parse(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if o.list {
		for _, s := range starters {
			say(stdout, "%-10s %s\n", s.name, s.about)
		}
		return nil
	}
	site, err := install(o, stdout)
	if err != nil {
		return err
	}
	say(stdout, "\nMade %s from the %s starter, with Pannier %s.\n", o.dir, site.starter, site.version)
	if o.setup {
		say(stdout, "\nNext:\n\n    cd %s\n    go run .\n\nThen open http://localhost:8000, and the admin at http://localhost:8000/admin.\n", o.dir)
		return nil
	}
	say(stdout, "\nNext:\n\n    cd %s\n    make dev\n\n", o.dir)
	say(stdout, "make dev creates the database, loads the demo content, prints the admin's password once and serves the site on http://localhost:8000. Without make:\n\n    go run . migrate && go run . pannier:migrate -n && go run . db:seed\n    go run .\n")
	return nil
}

// validName reports whether s may be a starter's name: lower-case letters,
// digits and hyphens, as directories under starters/ are named.
func validName(s string) bool {
	if s == "" || len(s) > 40 || strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return false
	}
	return s[0] != '-'
}

// say writes a line of the installer's output. A failed write to the
// terminal is not worth stopping for.
func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
