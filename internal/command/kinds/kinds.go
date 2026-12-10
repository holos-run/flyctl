// Package kinds is the holos-run fork's fly kinds: the kinds of app a
// Holos platform makes, which fly apps create and fly launch take with
// --kind.
package kinds

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/superfly/flyctl/internal/command"
	"github.com/superfly/flyctl/internal/config"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/holos"
	"github.com/superfly/flyctl/internal/render"
	"github.com/superfly/flyctl/iostreams"
)

// New is fly kinds.
func New() *cobra.Command {
	const (
		short = "List and show the kinds of app a Holos platform makes"
		long  = `List and show the kinds of app a Holos platform makes. fly apps create
and fly launch take a kind with --kind, its parameters with --param name=value,
and, for a kind that joins a set, the root app with --root.`
	)
	cmd := command.New("kinds", short, long, nil)
	cmd.AddCommand(newList(), newShow())
	return cmd
}

func newList() *cobra.Command {
	const (
		short = "List the kinds of app the platform makes"
		long  = short + `. Only the kinds that are ready are listed.

--selector lists only the kinds whose labels match a Kubernetes label
selector, as kubectl's --selector does: capability.holos.run/sets lists the
kinds that have the label, capability.holos.run/sleep-wake=true those where
it has that value, and !capability.holos.run/sets those without it.`
	)
	cmd := command.New("list", short, long, runList, command.RequireSession)
	cmd.Aliases = []string{"ls"}
	cmd.Args = cobra.NoArgs
	cmd.Example = `  fly kinds list
  fly kinds list --json`
	flag.Add(cmd, flag.JSONOutput(), flag.String{
		Name:        selectorFlag,
		Shorthand:   "l",
		Description: "List only the kinds whose labels match this label selector, such as capability.holos.run/sets",
	})
	return cmd
}

// selectorFlag is fly kinds list's label selector.
const selectorFlag = "selector"

func newShow() *cobra.Command {
	const (
		short = "Show a kind of app: its parameters, its caps and the roots it can join"
		long  = short + `.

Use it before fly launch or fly apps create to see what --param and --root
accept for the kind. fly kinds list names the kinds.`
	)
	cmd := command.New("show <kind>", short, long, runShow, command.RequireSession)
	cmd.Args = cobra.ExactArgs(1)
	cmd.Example = `  fly kinds show web
  fly kinds show web --json`
	flag.Add(cmd, flag.JSONOutput())
	return cmd
}

// notHolos explains a 404 from a platform with no kinds: of the list, or
// of a kind with no refusal of machines-api's own, which opens "No kind ".
func notHolos(err error, list bool) error {
	if holos.IsNotFound(err) && (list || !strings.HasPrefix(err.Error(), "No kind ")) {
		return fmt.Errorf("this platform has no kinds of app; fly kinds needs a Holos platform, so run eval \"$(kubectl machines env)\" first (%w)", err)
	}
	return err
}

func runList(ctx context.Context) error {
	kinds, err := holos.SelectKinds(ctx, flapsutil.ClientFromContext(ctx), flag.GetString(ctx, selectorFlag))
	if err != nil {
		return notHolos(err, true)
	}
	out := iostreams.FromContext(ctx).Out
	if config.FromContext(ctx).JSONOutput {
		return render.JSON(out, kinds)
	}
	return listTable(out, kinds)
}

// listTable writes the kinds as fly kinds list shows them.
func listTable(w io.Writer, kinds []holos.Kind) error {
	rows := make([][]string, 0, len(kinds))
	for _, k := range kinds {
		def := ""
		if k.Default {
			def = "yes"
		}
		rows = append(rows, []string{k.Name, def, sets(k), capabilities(k), k.Description})
	}
	return render.Table(w, "", rows, "Name", "Default", "Sets", "Capabilities", "Description")
}

// capabilityPrefix opens the capability labels the platform puts on a
// kind, such as capability.holos.run/sets: "true".
const capabilityPrefix = "capability.holos.run/"

// capabilities names a kind's capabilities compactly, the names of its
// capability labels that are "true" without their prefix, in order: "sets,
// sleep-wake". fly kinds show and --json show every label.
func capabilities(k holos.Kind) string {
	var names []string
	for key, value := range k.Labels {
		if name, ok := strings.CutPrefix(key, capabilityPrefix); ok && value == "true" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// sets says how a kind's records take part in sets.
func sets(k holos.Kind) string {
	switch {
	case k.Root:
		return "root"
	case len(k.Joins) > 0:
		return "joins " + strings.Join(k.Joins, ", ")
	}
	return ""
}

func runShow(ctx context.Context) error {
	k, err := holos.ShowKind(ctx, flapsutil.ClientFromContext(ctx), flag.FirstArg(ctx))
	if err != nil {
		return notHolos(err, false)
	}
	out := iostreams.FromContext(ctx).Out
	if config.FromContext(ctx).JSONOutput {
		return render.JSON(out, k)
	}
	return showText(out, k)
}

// showText writes a kind as fly kinds show shows it. It trims the spaces
// that end each line: the tables pad every row to their widest value, so a
// long description would make each short row wrap onto a blank line.
func showText(w io.Writer, k *holos.Kind) error {
	var b strings.Builder
	if err := writeKind(&b, k); err != nil {
		return err
	}
	for line := range strings.Lines(b.String()) {
		if _, err := fmt.Fprintln(w, strings.TrimRight(line, " \r\n")); err != nil {
			return err
		}
	}
	return nil
}

// writeKind writes the tables of showText.
func writeKind(w io.Writer, k *holos.Kind) error {
	def := "no"
	if k.Default {
		def = "yes"
	}
	rows := [][]string{{k.Name, k.Description, def, k.Record, orNone(sets(*k))}}
	if err := render.VerticalTable(w, "Kind", rows, "Name", "Description", "Default", "Record", "Sets"); err != nil {
		return err
	}

	if len(k.Labels) == 0 {
		fmt.Fprintln(w, "Labels: none")
		fmt.Fprintln(w)
	} else {
		labels := make([][]string, 0, len(k.Labels))
		for _, key := range slices.Sorted(maps.Keys(k.Labels)) {
			labels = append(labels, []string{key, k.Labels[key]})
		}
		if err := render.Table(w, "Labels", labels, "Key", "Value"); err != nil {
			return err
		}
	}

	params := make([][]string, 0, len(k.Params))
	for _, p := range k.Params {
		value := ""
		switch {
		case p.Required:
			value = "required"
		case p.Default != nil:
			value = "default " + *p.Default
		}
		typ := p.Type
		if len(p.Enum) > 0 {
			typ += " (" + strings.Join(p.Enum, ", ") + ")"
		}
		params = append(params, []string{p.Name, typ, value, p.Description})
	}
	if len(params) == 0 {
		fmt.Fprintln(w, "Parameters: none")
		fmt.Fprintln(w)
	} else if err := render.Table(w, "Parameters", params, "Name", "Type", "Value", "Description"); err != nil {
		return err
	}

	if c := k.Caps; c != nil {
		records := "the organization's cap"
		if c.Records != nil {
			records = strconv.Itoa(int(*c.Records))
		}
		member := "no"
		if c.CountsTowardMember {
			member = "yes"
		}
		rows := [][]string{{strconv.Itoa(int(c.CPUs)), strconv.Itoa(int(c.MemoryMB)), strconv.Itoa(int(c.Machines)), records, member}}
		if err := render.VerticalTable(w, "Caps", rows, "CPUs per Machine", "Memory per Machine (MB)", "Machines per app", "Apps of the kind", "Counts toward your apps"); err != nil {
			return err
		}
	}

	if len(k.Joins) > 0 {
		roots := make([][]string, 0, len(k.Roots))
		for _, r := range k.Roots {
			roots = append(roots, []string{r.Name, r.Kind})
		}
		if len(roots) == 0 {
			fmt.Fprintf(w, "Roots it can join: none yet of kind %s\n\n", strings.Join(k.Joins, " or "))
		} else if err := render.Table(w, "Roots it can join", roots, "Name", "Kind"); err != nil {
			return err
		}
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
