// Command studiobench generates Studio performance fixtures and summarizes Viva traces.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"motty/internal/studio/benchdata"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "studiobench:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: studiobench fixture [-kind 100KLines] OUTPUT | trace [-reason scroll] INPUT")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch args[0] {
	case "fixture":
		kind := flags.String("kind", benchdata.Lines100K, "fixture kind")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("usage: studiobench fixture [-kind 100KLines] OUTPUT")
		}
		return writeFixture(*kind, flags.Arg(0), out)
	case "trace":
		reason := flags.String("reason", "", "exact Viva frame reason (empty: all)")
		metric := flags.String("metric", "cpu", "cpu, input-to-present, or present")
		budget := flags.Duration("budget", 33*time.Millisecond, "long-frame threshold")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 || *budget <= 0 {
			return errors.New("usage: studiobench trace [-reason scroll] [-metric cpu|input-to-present|present] [-budget 33ms] INPUT")
		}
		file, err := os.Open(flags.Arg(0))
		if err != nil {
			return err
		}
		defer file.Close()
		return summarize(file, out, *reason, *metric, *budget)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func writeFixture(kind, output string, out io.Writer) error {
	fixture, err := benchdata.Make(kind)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(file, fixture.Source)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(output))
	}
	_, err = fmt.Fprintf(out, "%s: %d bytes, %d source lines\n", kind, len(fixture.Source), fixture.Lines)
	return err
}
