// Command gazelle runs Gazelle with only the rules_py language.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"

	"github.com/bazel-contrib/bazel-gazelle/v2/cmd/gazelle/update"
	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"

	gazelle_rules_py "github.com/xangcastle/gazelle_rules_py"
)

func main() {
	log.SetPrefix("gazelle: ")
	log.SetFlags(0)
	wd := os.Getenv("BUILD_WORKSPACE_DIRECTORY")
	if wd == "" {
		var err error
		if wd, err = os.Getwd(); err != nil {
			log.Fatal(err)
		}
	}
	langs := []language.Language{compat.LanguageV2(gazelle_rules_py.NewLanguage())}
	if err := update.Run(context.Background(), langs, wd, os.Args[1:]); err != nil && err != flag.ErrHelp {
		if errors.Is(err, update.ExitError) {
			os.Exit(1)
		}
		log.Fatal(err)
	}
}
