package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ykzts/foliolet/internal/management"
	"github.com/ykzts/foliolet/internal/seed"
)

func validateSeed(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	const commandUsage = "Usage: foliolet validate-seed --seed <path>"
	flags := flag.NewFlagSet("validate-seed", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	seedPath := flags.String("seed", "", "path to the seed directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(stdout, commandUsage)
			return err
		}
		return fmt.Errorf("%w\n%s", err, commandUsage)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), commandUsage)
	}
	if *seedPath == "" {
		return fmt.Errorf("--seed must have a nonempty value\n%s", commandUsage)
	}
	fixture, warnings, err := seed.Load(*seedPath)
	if err != nil {
		return err
	}
	report(stderr, warnings)
	return management.CheckPublishedSeed(ctx, fixture)
}
