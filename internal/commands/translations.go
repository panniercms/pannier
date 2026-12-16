package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/labels"
)

// translationsCommand writes and checks the translation files of the
// labels an application writes in Go (ADR 0036, section 4a), for a
// translator who does not read Go.
type translationsCommand struct {
	inst  *Install
	lang  string
	dir   string
	check bool
	empty bool
}

func (*translationsCommand) Name() string { return brand.Slug + ":translations" }
func (*translationsCommand) Description() string {
	return "Write a translation file of the admin's labels for a language, or add the missing keys to it"
}

func (tc *translationsCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&tc.lang, "lang", "", "The `language` of the file, such as el or pt-PT")
	flags.StringVar(&tc.dir, "dir", "lang", "The `directory` of the files, the one Config.AdminTranslations embeds")
	flags.BoolVar(&tc.check, "check", false, "Write nothing; list the missing and stale keys of the files Config.AdminTranslations holds, and fail when there are any (for CI)")
	flags.BoolVar(&tc.empty, "empty", false, "Write a missing label as \"\" rather than its English, so what is left to translate stands out")
}

func (tc *translationsCommand) Run(_ context.Context, c *console.Console) error {
	if tc.check {
		return tc.runCheck(c)
	}
	if tc.lang == "" {
		return errors.New("name the language with --lang, such as --lang el")
	}
	tag := adminui.Canonical(tc.lang)
	path := filepath.Join(tc.dir, tag+".json")
	existing := map[string]string{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if existing, err = labels.Parse(data); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	collections := tc.inst.Store.Registry().Collections()
	added, total := 0, 0
	for _, l := range labels.Keys(collections, tc.inst.AppLabels...) {
		if l.Builtin {
			continue
		}
		total++
		if _, ok := existing[l.Key]; !ok {
			added++
		}
	}
	if err := os.MkdirAll(tc.dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, labels.Write(collections, existing, !tc.empty, tc.inst.AppLabels...), 0o644); err != nil {
		return err
	}
	switch {
	case len(existing) == 0:
		c.Successf("Wrote %s with %s in English. Translate the values; keep the keys.", path, cli.Counted(total, "label", "labels"))
	case added == 0:
		c.Successf("%s already has all %s.", path, cli.Counted(total, "label", "labels"))
	default:
		c.Successf("Added %s to %s, in English. Translate them; keep the keys.", cli.Counted(added, "missing label", "missing labels"), path)
	}
	if !tc.inst.TranslationsSet {
		c.Infof("Embed the directory and pass it as Config.AdminTranslations, so the admin reads it. See docs/translating.md.")
	}
	return nil
}

// runCheck lists, for each file the application embeds (or the one named
// with --lang), the labels it lacks and the keys no label has any more.
func (tc *translationsCommand) runCheck(c *console.Console) error {
	collections := tc.inst.Store.Registry().Collections()
	report := tc.inst.Translations.Check(collections, tc.inst.AppLabels...)
	if tc.lang != "" {
		tag := adminui.Canonical(tc.lang)
		var only []labels.Coverage
		for _, r := range report {
			if r.File.Tag == tag {
				only = append(only, r)
			}
		}
		if len(only) == 0 {
			c.Errorf("Config.AdminTranslations has no file for %s.", tag)
			return console.Exit(1)
		}
		report = only
	}
	if len(report) == 0 {
		c.Infof("Config.AdminTranslations has no files: labels are shown as written.")
		return nil
	}
	problems := 0
	for _, r := range report {
		if len(r.Missing) == 0 && len(r.Stale) == 0 {
			c.Successf("%s translates all %s.", r.File.Path, cli.Counted(r.Total, "label", "labels"))
			continue
		}
		problems++
		for _, key := range r.Missing {
			c.Errorf("%s: %s is missing", r.File.Path, key)
		}
		for _, key := range r.Stale {
			c.Errorf("%s: %s matches no label", r.File.Path, key)
		}
	}
	if problems > 0 {
		c.Errorf("Run %s:translations --lang <tag> to add the missing keys; move or delete the keys that match no label.", brand.Slug)
		return console.Exit(1)
	}
	return nil
}
