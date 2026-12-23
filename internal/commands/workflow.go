package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/store"
)

// workflowCommand lists, shows, sets and deletes review workflows (ADR
// 0031, phase 3b), for scripts and deployments; people edit them in the
// admin's Workflows tool. A workflow is the JSON the API takes: name,
// label, collections and stages.
type workflowCommand struct {
	inst *Install
	file string
}

func (*workflowCommand) Name() string { return brand.Slug + ":workflows" }

// Aliases is the name it had until 0.7, which goes in 0.8.
func (*workflowCommand) Aliases() []string { return []string{brand.Slug + ":workflow"} }
func (*workflowCommand) Description() string {
	return "List, show, set or delete the review workflows"
}

func (*workflowCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "action", Description: "list, show, set or delete", Required: true},
		{Name: "name", Description: "The workflow's name, for show and delete"},
	}
}

func (wc *workflowCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&wc.file, "file", "", "set: the JSON `file` of the workflow (name, label, collections, stages), or - for standard input")
}

func (wc *workflowCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) == 0 {
		return console.Usagef("give an action: %s:workflows list, show <name>, set --file workflow.json, or delete <name>", brand.Slug)
	}
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	s, p := wc.inst.Store, cli.SystemActor(cli.CommandLine)
	switch c.Args[0] {
	case "list":
		list, err := s.Workflows(ctx, p)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			c.Line("No workflows. Collections publish without approval.")
			return nil
		}
		for _, w := range list {
			keys := make([]string, 0, len(w.Stages))
			for _, st := range w.Stages {
				keys = append(keys, st.Key)
			}
			c.Linef("%s (%s): %s; stages %s", w.Name, w.Label, collectionList(w.Collections), strings.Join(keys, " → "))
		}
		return nil
	case "show":
		if len(c.Args) != 2 {
			return console.Usagef("give the workflow's name: %s:workflows show editorial", brand.Slug)
		}
		w, err := s.Workflow(ctx, p, c.Args[1])
		if errors.Is(err, store.ErrNotFound) {
			return console.Usagef("there is no workflow called %q", c.Args[1])
		}
		if err != nil {
			return err
		}
		out, err := json.MarshalIndent(store.WorkflowInput{Name: w.Name, Label: w.Label, Collections: w.Collections, Stages: w.Stages}, "", "  ")
		if err != nil {
			return err
		}
		c.Line(string(out))
		return nil
	case "set":
		if wc.file == "" {
			return console.Usagef("give the workflow's JSON: %s:workflows set --file workflow.json", brand.Slug)
		}
		in, err := readWorkflow(wc.file)
		if err != nil {
			return console.Usagef("%s", err)
		}
		existing, err := s.Workflow(ctx, p, in.Name)
		switch {
		case err == nil:
			if _, err := s.UpdateWorkflow(ctx, p, existing.ID, in); err != nil {
				return cli.Explain(c, err)
			}
			c.Successf("Updated the %s workflow.", in.Name)
		case errors.Is(err, store.ErrNotFound):
			if _, err := s.CreateWorkflow(ctx, p, in); err != nil {
				return cli.Explain(c, err)
			}
			c.Successf("Created the %s workflow.", in.Name)
		default:
			return err
		}
		return nil
	case "delete":
		if len(c.Args) != 2 {
			return console.Usagef("give the workflow's name: %s:workflows delete editorial", brand.Slug)
		}
		if err := s.DeleteWorkflow(ctx, p, c.Args[1]); errors.Is(err, store.ErrNotFound) {
			return console.Usagef("there is no workflow called %q", c.Args[1])
		} else if err != nil {
			return err
		}
		c.Successf("Deleted the %s workflow. Its collections publish without approval again.", c.Args[1])
		return nil
	}
	return console.Usagef("unknown action %q: use list, show, set or delete", c.Args[0])
}

// readWorkflow reads a workflow's JSON from a file, or standard input for
// "-".
func readWorkflow(path string) (store.WorkflowInput, error) {
	var r io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return store.WorkflowInput{}, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var in store.WorkflowInput
	if err := dec.Decode(&in); err != nil {
		return store.WorkflowInput{}, fmt.Errorf("the workflow's JSON could not be read: %w", err)
	}
	return in, nil
}

func collectionList(list []string) string {
	if len(list) == 0 {
		return "no collections"
	}
	return strings.Join(list, ", ")
}
