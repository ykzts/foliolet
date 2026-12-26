// Command benchmark measures a Foliolet binary with generated seeds.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		stop()
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "benchmark: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	flags := flag.NewFlagSet("benchmark", flag.ContinueOnError)
	flags.SetOutput(stderr)
	binary := flags.String("binary", "./foliolet", "path to the Foliolet binary")
	sizeList := flags.String("sizes", "100,1000,10000", "comma-separated entry counts")
	workers := flags.Int("workers", 4, "processes in the parallel scenario")
	seeds := flags.String("seeds", "", "directory that keeps the generated seeds (default: temporary)")
	options := settings{}
	flags.IntVar(&options.starts, "starts", 10, "process starts and resets for each worker")
	flags.IntVar(&options.samples, "samples", 100, "timed requests of each kind for each worker")
	flags.IntVar(&options.warmup, "warmup", 10, "untimed requests before each kind")
	flags.DurationVar(&options.settle, "settle", time.Second, "pause before the idle memory measurement")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *workers < 1 || options.starts < 1 || options.samples < 1 || options.warmup < 0 {
		return errors.New("-workers, -starts and -samples must be positive, and -warmup must not be negative")
	}
	var sizes []int
	for value := range strings.SplitSeq(*sizeList, ",") {
		size, err := strconv.Atoi(value)
		if err != nil || size < minEntries {
			return fmt.Errorf("-sizes expects integers of at least %d, got %q", minEntries, value)
		}
		sizes = append(sizes, size)
	}
	target, err := inspect(*binary)
	if err != nil {
		return err
	}

	workdir, err := os.MkdirTemp("", "foliolet-benchmark-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(workdir)) }()
	if *seeds == "" {
		*seeds = workdir
	}
	var datasets []dataset
	for _, size := range sizes {
		data, err := generate(*seeds, size)
		if err != nil {
			return fmt.Errorf("generate %d entries: %w", size, err)
		}
		datasets = append(datasets, data)
	}

	counts := []int{1}
	if *workers > 1 {
		counts = append(counts, *workers)
	}
	var results [][]measurement
	for _, count := range counts {
		var row []measurement
		for _, data := range datasets {
			fmt.Fprintf(stderr, "Measuring %d entries with %d worker(s)\n", data.entries, count)
			result, err := measure(ctx, *binary, workdir, data, count, options)
			if err != nil {
				return fmt.Errorf("measure %d entries with %d worker(s): %w", data.entries, count, err)
			}
			row = append(row, result)
		}
		results = append(results, row)
	}
	return report(stdout, target, datasets, options, results)
}
