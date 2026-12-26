package main

import (
	"bytes"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestGenerateReproducesValidSeeds(t *testing.T) {
	// A new digest makes earlier baselines incomparable. Measure them again
	// after an intended change.
	for size, digest := range map[int]string{
		100:  "26c45774e01658450b0d22bfe8a16029178d70aab4520468194da76bf802defe",
		1000: "b4f39c52c4cb9d1c6364773d91aa4a5fdcd3bf58e94f4c6e81aad84ddd3982cb",
	} {
		data, err := generate(t.TempDir(), size)
		if err != nil {
			t.Fatal(err)
		}
		if data.digest != digest {
			t.Errorf("seed with %d entries has digest %s, want %s", size, data.digest, digest)
		}
		fixture, _, err := seed.Load(data.dir)
		if err != nil {
			t.Fatal(err)
		}
		published := 0
		for _, entry := range fixture.Entries {
			if entry.ContentType == "article" && entry.Published != nil {
				published++
			}
		}
		if len(fixture.Entries) != size || published != len(data.published) {
			t.Errorf("seed has %d entries and %d published articles, want %d and %d",
				len(fixture.Entries), published, size, len(data.published))
		}
	}
}

// TestRunMeasuresParallelWorkers keeps the opt-in benchmark working with the
// smallest dataset. It does not check any timing.
func TestRunMeasuresParallelWorkers(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "foliolet")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if output, err := exec.Command("go", "build", "-o", binary, "../../cmd/foliolet").CombinedOutput(); err != nil {
		t.Fatalf("build Foliolet: %v\n%s", err, output)
	}
	var stdout bytes.Buffer
	err := run(t.Context(), []string{
		"-binary", binary, "-sizes", "100", "-workers", "2", "-starts", "1", "-samples", "2", "-warmup", "1", "-settle", "0s",
	}, &stdout, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"### Workers: 1\n", "### Workers: 2\n", "| Publish through event enqueue |", "| Peak after all operations |"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("report does not contain %q:\n%s", want, stdout.String())
		}
	}
}

func TestPercentileUsesNearestRank(t *testing.T) {
	samples := []time.Duration{40, 10, 30, 20}
	for percent, want := range map[int]time.Duration{50: 20, 95: 40, 100: 40} {
		if got := percentile(samples, percent); got != want {
			t.Errorf("percentile %d = %d, want %d", percent, got, want)
		}
	}
}
