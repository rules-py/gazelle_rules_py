// Command analyze prints statistics of the Python import graph for a repository.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/xangcastle/gazelle_rules_py/graph"
)

func splitCSV(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	rootsFlag := flag.String("roots", ".", "comma-separated Python import roots relative to repo root")
	skipFlag := flag.String("skip", "", "comma-separated directories to skip")
	stringRefsFlag := flag.String("string-refs", "", "comma-separated directories whose dotted strings name modules")
	flag.Parse()

	repoRoot := "."
	if flag.NArg() > 0 {
		repoRoot = flag.Arg(0)
	}
	roots := splitCSV(*rootsFlag)
	if len(roots) == 0 {
		roots = []string{"."}
	}

	res, err := graph.Analyze(repoRoot, graph.Config{
		Roots:         roots,
		Skip:          splitCSV(*skipFlag),
		StringRefDirs: splitCSV(*stringRefsFlag),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var lazySizes []int
	deps, lazy, types := 0, 0, 0
	third := map[string]bool{}
	for _, f := range res.Files {
		deps += len(f.Deps)
		lazy += len(f.LazyDeps)
		types += len(f.TypeDeps)
		if len(f.LazyDeps) > 0 {
			lazySizes = append(lazySizes, len(f.LazyDeps))
		}
		for m := range f.ThirdParty {
			third[m] = true
		}
	}
	sort.Ints(lazySizes)
	q := func(p float64) int {
		if len(lazySizes) == 0 {
			return 0
		}
		return lazySizes[int(p*float64(len(lazySizes)-1))]
	}
	maxLazy := 0
	if len(lazySizes) > 0 {
		maxLazy = lazySizes[len(lazySizes)-1]
	}
	biggest := 0
	for _, b := range res.Bundles {
		if len(b.Members) > biggest {
			biggest = len(b.Members)
		}
	}
	fmt.Printf("files=%d bundles=%d biggest_bundle=%d\n", len(res.Files), len(res.Bundles), biggest)
	fmt.Printf("deps=%d lazy_deps=%d type_deps=%d third_party_modules=%d\n", deps, lazy, types, len(third))
	fmt.Printf("libs_with_lazy=%d lazy_deps_per_lib p50=%d p90=%d p99=%d max=%d\n", len(lazySizes), q(.5), q(.9), q(.99), maxLazy)
}
