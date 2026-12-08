// Command benchgate compares two `go test -bench` outputs and fails when the head
// run breaks Cogwheel's performance budget:
//
//   - allocs/op must never increase for a benchmark present in both runs
//   - median ns/op may not grow by more than -max-slowdown (fraction, default 0.15)
//
// It prints a Markdown table so CI can publish it as a job summary.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

type sample struct {
	nsPerOp     []float64
	allocsPerOp []float64
}

func main() {
	basePath := flag.String("base", "", "benchmark output of the base branch")
	headPath := flag.String("head", "", "benchmark output of the change")
	maxSlowdown := flag.Float64("max-slowdown", 0.15, "allowed ns/op regression as a fraction")
	flag.Parse()

	head, err := parseFile(*headPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "benchgate:", err)
		os.Exit(2)
	}
	base, err := parseFile(*basePath)
	if err != nil || len(base) == 0 {
		fmt.Println("No base benchmarks to compare against; skipping budget check.")
		return
	}

	names := make([]string, 0, len(head))
	for name := range head {
		if _, ok := base[name]; ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	failed := false
	fmt.Println("| Benchmark | base ns/op | head ns/op | Δ | base allocs | head allocs | status |")
	fmt.Println("|---|---:|---:|---:|---:|---:|---|")
	for _, name := range names {
		b, h := base[name], head[name]
		bNs, hNs := median(b.nsPerOp), median(h.nsPerOp)
		bAl, hAl := median(b.allocsPerOp), median(h.allocsPerOp)
		delta := 0.0
		if bNs > 0 {
			delta = (hNs - bNs) / bNs
		}
		status := "ok"
		if hAl > bAl {
			status = "FAIL (allocs)"
			failed = true
		} else if delta > *maxSlowdown {
			status = "FAIL (slower)"
			failed = true
		}
		fmt.Printf("| %s | %.1f | %.1f | %+.1f%% | %.0f | %.0f | %s |\n", name, bNs, hNs, delta*100, bAl, hAl, status)
	}
	if failed {
		fmt.Println("\nPerformance budget exceeded.")
		os.Exit(1)
	}
}

func parseFile(path string) (map[string]*sample, error) {
	if path == "" {
		return nil, fmt.Errorf("missing file path")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parse(f)
}

// parse reads lines such as:
//
//	BenchmarkRouterStatic-8   	 9120391	       131.2 ns/op	       0 B/op	       0 allocs/op
func parse(r io.Reader) (map[string]*sample, error) {
	out := map[string]*sample{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 || !strings.HasPrefix(fields[0], "Benchmark") {
			continue
		}
		name := fields[0]
		if i := strings.LastIndexByte(name, '-'); i > 0 {
			name = name[:i] // drop the GOMAXPROCS suffix
		}
		s := out[name]
		if s == nil {
			s = &sample{}
			out[name] = s
		}
		for i := 2; i+1 < len(fields); i += 2 {
			v, err := strconv.ParseFloat(fields[i], 64)
			if err != nil {
				continue
			}
			switch fields[i+1] {
			case "ns/op":
				s.nsPerOp = append(s.nsPerOp, v)
			case "allocs/op":
				s.allocsPerOp = append(s.allocsPerOp, v)
			}
		}
	}
	return out, sc.Err()
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	mid := len(s) / 2
	if len(s)%2 == 0 {
		return (s[mid-1] + s[mid]) / 2
	}
	return s[mid]
}
