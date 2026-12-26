package main

import (
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
)

// binaryInfo describes the measured binary and its build settings.
type binaryInfo struct {
	size     int64
	goBuild  string
	settings []string
}

func inspect(path string) (binaryInfo, error) {
	file, err := os.Stat(path)
	if err != nil {
		return binaryInfo{}, err
	}
	build, err := buildinfo.ReadFile(path)
	if err != nil {
		return binaryInfo{}, err
	}
	info := binaryInfo{size: file.Size(), goBuild: build.GoVersion}
	for _, setting := range build.Settings {
		switch setting.Key {
		case "CGO_ENABLED", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "-ldflags", "-race", "-tags", "-trimpath", "vcs.revision", "vcs.modified":
			info.settings = append(info.settings, setting.Key+"="+setting.Value)
		}
	}
	return info, nil
}

// report writes Markdown that can be copied into the baseline.
func report(w io.Writer, binary binaryInfo, datasets []dataset, options settings, results [][]measurement) error {
	var out strings.Builder
	fmt.Fprintf(&out, "- Platform: %s/%s, %d logical CPUs%s\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), processor())
	fmt.Fprintf(&out, "- Binary: %s, %s, %s\n", mebibytes(binary.size), binary.goBuild, strings.Join(binary.settings, " "))
	fmt.Fprintf(&out, "- Samples per worker: %d starts and resets, %d requests of each kind after %d warm-up requests\n",
		options.starts, options.samples, options.warmup)
	for _, data := range datasets {
		fmt.Fprintf(&out, "- Seed with %d entries: SHA-256 `%s`\n", data.entries, data.digest)
	}

	for _, row := range results {
		fmt.Fprintf(&out, "\n### Workers: %d\n\n| p50 / p95 / max in ms |", row[0].workers)
		for _, result := range row {
			fmt.Fprintf(&out, " %d entries |", result.data.entries)
		}
		fmt.Fprintf(&out, "\n| --- |%s\n", strings.Repeat(" --- |", len(row)))
		for _, line := range []struct {
			name    string
			samples func(measurement) []time.Duration
		}{
			{"Start to readiness", func(m measurement) []time.Duration { return m.readiness }},
			{"Reset", func(m measurement) []time.Duration { return m.reset }},
			{"Read by ID", func(m measurement) []time.Duration { return m.idRead }},
			{"Filtered page", func(m measurement) []time.Duration { return m.page }},
			{"Linked entries", func(m measurement) []time.Duration { return m.linked }},
			{"Publish through event enqueue", func(m measurement) []time.Duration { return m.publish }},
			{"Publish to receiver arrival", func(m measurement) []time.Duration { return m.dispatch }},
		} {
			fmt.Fprintf(&out, "| %s |", line.name)
			for _, result := range row {
				samples := line.samples(result)
				fmt.Fprintf(&out, " %s / %s / %s |", milliseconds(percentile(samples, 50)),
					milliseconds(percentile(samples, 95)), milliseconds(percentile(samples, 100)))
			}
			out.WriteString("\n")
		}

		fmt.Fprintf(&out, "\n| Total RSS |%s\n| --- |%s\n", strings.Repeat(" |", len(row)), strings.Repeat(" --- |", len(row)))
		for _, line := range []struct {
			name  string
			bytes func(measurement) int64
		}{
			{"Idle", func(m measurement) int64 { return m.idle }},
			{"Peak at readiness", func(m measurement) int64 { return m.startupPeak }},
			{"Peak after all operations", func(m measurement) int64 { return m.peak }},
		} {
			fmt.Fprintf(&out, "| %s |", line.name)
			for _, result := range row {
				fmt.Fprintf(&out, " %s |", mebibytes(line.bytes(result)))
			}
			out.WriteString("\n")
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// percentile returns the nearest-rank percentile of a nonempty sample.
func percentile(samples []time.Duration, percent int) time.Duration {
	sorted := slices.Sorted(slices.Values(samples))
	rank := (len(sorted)*percent + 99) / 100
	return sorted[max(rank, 1)-1]
}

func milliseconds(value time.Duration) string {
	return fmt.Sprintf("%.2f", float64(value)/float64(time.Millisecond))
}

func mebibytes(value int64) string {
	if value == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f MiB", float64(value)/(1<<20))
}

// processor names the CPU where /proc/cpuinfo provides it.
func processor() string {
	content, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(content)) {
		if name, value, _ := strings.Cut(line, ":"); strings.TrimSpace(name) == "model name" {
			return ", " + strings.TrimSpace(value)
		}
	}
	return ""
}
