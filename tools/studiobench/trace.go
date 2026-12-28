package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

type frame struct {
	id, reasons string
	took        time.Duration
}

func summarize(input io.Reader, out io.Writer, reason, metric string, budget time.Duration) error {
	if metric != "cpu" && metric != "input-to-present" && metric != "present" {
		return fmt.Errorf("unknown metric %q", metric)
	}
	var frames []frame
	lines := bufio.NewScanner(input)
	for lines.Scan() {
		f, ok, err := frameFromLine(lines.Text(), reason, metric)
		if err != nil {
			return err
		}
		if ok {
			frames = append(frames, f)
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	if len(frames) == 0 {
		return errors.New("no matching Viva frame samples with the requested metric")
	}
	slices.SortStableFunc(frames, func(a, b frame) int { return cmp.Compare(a.took, b.took) })
	n := len(frames)
	pct := func(p int) time.Duration { return frames[(n*p+99)/100-1].took }
	firstSlow := 0
	for firstSlow < n && frames[firstSlow].took <= budget {
		firstSlow++
	}
	if _, err := fmt.Fprintf(out, "reason=%q metric=%s frames=%d p50=%s p95=%s max=%s budget=%s long=%d\n",
		reason, metric, n, pct(50), pct(95), pct(100), budget, n-firstSlow); err != nil {
		return err
	}
	for _, f := range frames[firstSlow:] {
		if _, err := fmt.Fprintf(out, "%s reason=%s %s=%s\n", f.id, f.reasons, metric, f.took); err != nil {
			return err
		}
	}
	return nil
}

func frameFromLine(line, reason, metric string) (frame, bool, error) {
	line, prefixed := strings.CutPrefix(line, "viva trace: ")
	if !prefixed {
		return frame{}, false, nil
	}
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[1] != "frame" {
		return frame{}, false, nil
	}
	values := make(map[string]string, len(fields)-3)
	for _, field := range fields[3:] {
		if name, value, ok := strings.Cut(field, "="); ok {
			values[name] = value
		}
	}
	reasons := values["reason"]
	if reason != "" && !slices.Contains(strings.Split(reasons, ","), reason) {
		return frame{}, false, nil
	}
	id := strings.Join(fields[:3], " ")
	var took time.Duration
	var err error
	if metric == "cpu" {
		paint, paintErr := time.ParseDuration(values["paint"])
		publish, publishErr := time.ParseDuration(values["publish"])
		took, err = paint+publish, errors.Join(paintErr, publishErr)
	} else if values[metric] == "" {
		return frame{}, false, nil // headless trace has no native presentation
	} else {
		took, err = time.ParseDuration(values[metric])
	}
	if err != nil {
		return frame{}, false, fmt.Errorf("%s: %w", id, err)
	}
	return frame{id, reasons, took}, true, nil
}
