package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/gnolang/gno/tm2/pkg/commands"
)

func newExplainCmd(io commands.IO) *commands.Command {
	return commands.NewCommand(
		commands.Metadata{
			Name:       "explain",
			ShortUsage: "explain [<code>]",
			ShortHelp:  "explains a diagnostic code such as GNO2007",
			LongHelp:   "Without arguments, lists every code. Codes appear in `gno lint -format=human|json` output.",
		},
		commands.NewEmptyConfig(),
		func(_ context.Context, args []string) error {
			return execExplain(args, io)
		},
	)
}

func execExplain(args []string, io commands.IO) error {
	switch len(args) {
	case 0:
		for _, ci := range sortedCodes() {
			io.Printfln("%s  %s", ci.Code, ci.Title)
		}
		return nil
	case 1:
	default:
		return flag.ErrHelp
	}
	ci := codeIndex[strings.ToUpper(strings.TrimSpace(args[0]))]
	if ci == nil {
		return fmt.Errorf("unknown code %q; run `gno explain` to list codes", args[0])
	}
	io.Printfln("%s: %s\n", ci.Code, ci.Title)
	io.Printfln("%s\n", ci.Text)
	io.Printfln("Wrong:\n\n%s\n", indent(ci.Wrong))
	io.Printfln("Right:\n\n%s\n", indent(ci.Right))
	io.Printfln("Fix: %s", ci.Help)
	if u := ci.DocURL(); u != "" {
		io.Printfln("See: %s", u)
	}
	return nil
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}
