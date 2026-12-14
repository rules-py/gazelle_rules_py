package gazelle_rules_py

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bazelbuild/bazel-gazelle/config"
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/resolve"
	"github.com/bazelbuild/bazel-gazelle/rule"
)

// configureTree runs the resolve configurer and this language over the root BUILD.bazel and
// then over each given directory, cloning the config per directory like Gazelle does.
func configureTree(t *testing.T, root string, builds map[string]string) (map[string]*config.Config, language.Language) {
	t.Helper()
	lang := NewLanguage()
	rc := &resolve.Configurer{}
	c := config.New()
	c.RepoRoot = root
	rc.RegisterFlags(flag.NewFlagSet("test", flag.ContinueOnError), "update", c)
	configs := map[string]*config.Config{}
	configureDir := func(c *config.Config, rel string) {
		var f *rule.File
		if src, ok := builds[rel]; ok {
			file := filepath.Join(root, rel, "BUILD.bazel")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			loaded, err := rule.LoadFile(file, rel)
			if err != nil {
				t.Fatal(err)
			}
			f = loaded
		}
		rc.Configure(c, rel, f)
		lang.Configure(c, rel, f)
		configs[rel] = c
	}
	configureDir(c, "")
	for rel := range builds {
		if rel != "" {
			configureDir(c.Clone(), rel)
		}
	}
	return configs, lang
}

func generatedDeps(t *testing.T, root string, c *config.Config, lang language.Language, rel, file, attr string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, e.Name())
		}
	}
	res := lang.GenerateRules(language.GenerateArgs{Config: c, Dir: filepath.Join(root, rel), Rel: rel, RegularFiles: files})
	r := findRule(res.Gen, "py_library", targetName(file))
	if r == nil {
		t.Fatalf("missing py_library for %s/%s", rel, file)
	}
	return r.AttrStrings(attr)
}

func TestResolveDirectiveReplacesAFirstPartyImport(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/util.py":     "",
		"shared/text.py":     "",
		"app/main.py":        "import shared.util\nfrom shared import text\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:resolve py shared.util //legacy:util\n",
	})
	got := generatedDeps(t, root, configs[""], lang, "app", "main.py", "deps")
	want := []string{"//legacy:util", "//shared:text"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("deps = %v, want %v", got, want)
	}
}

func TestResolveDirectiveMatchesTheClosestParentModule(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/util.py":     "",
		"app/main.py":        "from shared.util import helper\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:resolve py shared //legacy:shared\n# gazelle:resolve py shared.util //legacy:util\n",
	})
	if got, want := generatedDeps(t, root, configs[""], lang, "app", "main.py", "deps"), []string{"//legacy:util"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deps = %v, want %v", got, want)
	}
}

func TestResolveDirectiveKeepsATargetAnotherImportStillReaches(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/util.py":     "",
		"shared/other.py":    "import shared.util\nfrom . import util\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:resolve py shared.util //legacy:util\n",
	})
	if got, want := generatedDeps(t, root, configs[""], lang, "shared", "other.py", "deps"), []string{"//legacy:util", ":util"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deps = %v, want %v", got, want)
	}
}

func TestResolveDirectiveWinsOverTheThirdPartyMap(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"modules.json": `{"yaml": "@pypi//pyyaml", "requests": "@pypi//requests"}`,
		"app/main.py":  "import yaml\nimport requests\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:rules_py_modules modules.json\n# gazelle:resolve py yaml //third_party:yaml\n",
	})
	if got, want := generatedDeps(t, root, configs[""], lang, "app", "main.py", "deps"), []string{"//third_party:yaml", "@pypi//requests"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deps = %v, want %v", got, want)
	}
}

func TestResolveDirectiveAppliesOnlyBelowItsDirectory(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/util.py":     "",
		"app/main.py":        "import shared.util\n",
		"app/local.py":       "",
		"tools/main.py":      "import shared.util\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"":      "",
		"app":   "# gazelle:resolve py shared.util //app:local\n",
		"tools": "",
	})
	if got, want := generatedDeps(t, root, configs["app"], lang, "app", "main.py", "deps"), []string{":local"}; !reflect.DeepEqual(got, want) {
		t.Errorf("app deps = %v, want %v", got, want)
	}
	if got, want := generatedDeps(t, root, configs["tools"], lang, "tools", "main.py", "deps"), []string{"//shared:util"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tools deps = %v, want %v", got, want)
	}
}

func TestResolveDirectiveOnADeferredImportGoesToLazyDeps(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/util.py":     "",
		"app/main.py":        "def run():\n    import shared.util\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:resolve py shared.util //legacy:util\n",
	})
	if got := generatedDeps(t, root, configs[""], lang, "app", "main.py", "deps"); len(got) != 0 {
		t.Errorf("deps = %v, want none", got)
	}
	if got, want := generatedDeps(t, root, configs[""], lang, "app", "main.py", "lazy_deps"), []string{"//legacy:util"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lazy_deps = %v, want %v", got, want)
	}
}

func TestResolveDirectiveOnADeferredImportIntoABundleKeepsTheBundle(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/a.py":        "import shared.b\n",
		"shared/b.py":        "def run():\n    import shared.a\n",
		"app/main.py":        "def run():\n    import shared.a\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:resolve py shared.a //legacy:a\n",
	})
	got := generatedDeps(t, root, configs[""], lang, "app", "main.py", "lazy_deps")
	if len(got) != 2 || !strings.HasPrefix(got[0], "//bazel/lazy_bundles:") || got[1] != "//legacy:a" {
		t.Errorf("lazy_deps = %v, want the cycle bundle and //legacy:a", got)
	}
}

func TestResolveDirectiveOnATypeOnlyImportGoesToTypeDeps(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"shared/__init__.py": "",
		"shared/util.py":     "",
		"app/main.py":        "from typing import TYPE_CHECKING\n\nif TYPE_CHECKING:\n    import shared.util\n",
	})
	configs, lang := configureTree(t, root, map[string]string{
		"": "# gazelle:rules_py_emit_type_deps true\n# gazelle:resolve py shared.util //legacy:util\n",
	})
	if got := generatedDeps(t, root, configs[""], lang, "app", "main.py", "deps"); len(got) != 0 {
		t.Errorf("deps = %v, want none", got)
	}
	if got, want := generatedDeps(t, root, configs[""], lang, "app", "main.py", "type_deps"), []string{"//legacy:util"}; !reflect.DeepEqual(got, want) {
		t.Errorf("type_deps = %v, want %v", got, want)
	}
}
