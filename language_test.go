package gazelle_rules_py

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bazelbuild/bazel-gazelle/config"
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/resolve"
	"github.com/bazelbuild/bazel-gazelle/rule"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, src := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func configureRoot(t *testing.T, root string, rootBuild string) (*config.Config, language.Language) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "BUILD.bazel"), []byte(rootBuild), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := rule.LoadFile(filepath.Join(root, "BUILD.bazel"), "")
	if err != nil {
		t.Fatal(err)
	}
	c := config.New()
	c.RepoRoot = root
	rc := &resolve.Configurer{}
	rc.RegisterFlags(flag.NewFlagSet("test", flag.ContinueOnError), "update", c)
	rc.Configure(c, "", f)
	lang := NewLanguage()
	lang.Configure(c, "", f)
	return c, lang
}

func findRule(rules []*rule.Rule, kind, name string) *rule.Rule {
	for _, r := range rules {
		if r.Kind() == kind && r.Name() == name {
			return r
		}
	}
	return nil
}

func TestDirectivesAndTypeDepsToggle(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"modules.json":    `{"mypy_ext": "@pypi//mypy_ext"}`,
		"pkg/__init__.py": "",
		"pkg/a.py":        "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from pkg import b\n    import mypy_ext\ndef run():\n    from pkg import b\n    return b\n",
		"pkg/b.py":        "from pkg import a\n",
	})

	cDefault, langDefault := configureRoot(t, root, "# gazelle:rules_py_bundles bazel/bundles\n# gazelle:rules_py_modules modules.json\n")
	resDefault := langDefault.GenerateRules(language.GenerateArgs{
		Config:       cDefault,
		Dir:          filepath.Join(root, "pkg"),
		Rel:          "pkg",
		RegularFiles: []string{"__init__.py", "a.py", "b.py"},
	})
	aRule := findRule(resDefault.Gen, "py_library", "a")
	if aRule == nil {
		t.Fatalf("missing py_library a")
	}
	if got := aRule.AttrStrings("type_deps"); len(got) != 0 {
		t.Errorf("default type_deps = %v, want empty", got)
	}
	if got := aRule.AttrStrings("lazy_deps"); !reflect.DeepEqual(got, []string{"//bazel/bundles:cycle_pkg_a"}) {
		t.Errorf("lazy_deps = %v, want [//bazel/bundles:cycle_pkg_a]", got)
	}

	cEnabled, langEnabled := configureRoot(t, root, "# gazelle:rules_py_bundles bazel/bundles\n# gazelle:rules_py_modules  modules.json  \n# gazelle:rules_py_emit_type_deps true\n")
	resEnabled := langEnabled.GenerateRules(language.GenerateArgs{
		Config:       cEnabled,
		Dir:          filepath.Join(root, "pkg"),
		Rel:          "pkg",
		RegularFiles: []string{"__init__.py", "a.py", "b.py"},
	})
	aRuleEnabled := findRule(resEnabled.Gen, "py_library", "a")
	if got := aRuleEnabled.AttrStrings("type_deps"); !reflect.DeepEqual(got, []string{":b", "@pypi//mypy_ext"}) {
		t.Errorf("enabled type_deps = %v, want [:b @pypi//mypy_ext]", got)
	}
}

func TestDirectiveValidation(t *testing.T) {
	s := &settings{roots: []string{"."}, bundlesPackage: "bazel/lazy_bundles"}
	for _, tc := range []struct {
		key, value string
	}{
		{rootsDirective, ""},
		{rootsDirective, " , / "},
		{sharedRootsDirective, ""},
		{sharedRootsDirective, " , "},
		{bundlesDirective, ""},
		{bundlesDirective, "/"},
		{bundlesDirective, "  ///  "},
		{emitTypeDepsDirective, "notabool"},
	} {
		if err := applyDirective(s, tc.key, tc.value); err == nil {
			t.Errorf("applyDirective(%q, %q) = nil, want error", tc.key, tc.value)
		}
	}
	if err := applyDirective(s, modulesDirective, "  bazel/modules.json  "); err != nil {
		t.Fatalf("applyDirective(%q) unexpected error: %v", modulesDirective, err)
	}
	if s.modulesFile != "bazel/modules.json" {
		t.Errorf("modulesFile = %q, want %q", s.modulesFile, "bazel/modules.json")
	}
}

func TestGeneratesBundleAndPytestRuleWithInitsAndConftest(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"modules.json":        `{"pytest": "@pypi//pytest"}`,
		"app/__init__.py":     "",
		"app/conftest.py":     "",
		"app/sub/__init__.py": "",
		"app/sub/test_ok.py":  "def test_it():\n    from app.sub import helper\n",
		"app/sub/helper.py":   "VALUE = 1\n",
	})

	c, lang := configureRoot(t, root, "# gazelle:rules_py_modules modules.json\n")
	res := lang.GenerateRules(language.GenerateArgs{
		Config:       c,
		Dir:          filepath.Join(root, "app/sub"),
		Rel:          "app/sub",
		RegularFiles: []string{"__init__.py", "helper.py", "test_ok.py"},
	})
	testRule := findRule(res.Gen, "py_pytest_test", "test_ok")
	if testRule == nil {
		t.Fatalf("missing py_pytest_test test_ok")
	}
	wantDeps := []string{"//app:__init__", "//app:conftest", ":__init__", ":helper", "@pypi//pytest"}
	if got := testRule.AttrStrings("deps"); !reflect.DeepEqual(got, wantDeps) {
		t.Errorf("test deps = %v, want %v", got, wantDeps)
	}
	if got := testRule.AttrStrings("lazy_deps"); len(got) != 0 {
		t.Errorf("test lazy_deps = %v, want empty", got)
	}
}

func TestDisabledDirectoryKeepsItsRules(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"legacy/BUILD.bazel": "# gazelle:rules_py_extension disabled\n\npy_library(\n    name = \"a\",\n    srcs = [\"a.py\"],\n)\n",
		"legacy/a.py":        "",
	})
	c, lang := configureRoot(t, root, "")
	f, err := rule.LoadFile(filepath.Join(root, "legacy/BUILD.bazel"), "legacy")
	if err != nil {
		t.Fatal(err)
	}
	lang.Configure(c, "legacy", f)
	res := lang.GenerateRules(language.GenerateArgs{
		Config:       c,
		Dir:          filepath.Join(root, "legacy"),
		Rel:          "legacy",
		File:         f,
		RegularFiles: []string{"BUILD.bazel", "a.py"},
	})
	if len(res.Gen) != 0 || len(res.Empty) != 0 {
		t.Errorf("GenerateRules in a disabled directory: Gen = %d, Empty = %d, want none", len(res.Gen), len(res.Empty))
	}
}

func TestRootOnlyDirectivesAreRejectedElsewhere(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"app/BUILD.bazel": "# gazelle:rules_py_roots app\n# gazelle:rules_py_extension enabled\n"})
	f, err := rule.LoadFile(filepath.Join(root, "app/BUILD.bazel"), "app")
	if err != nil {
		t.Fatal(err)
	}
	err = checkRootOnlyDirectives("app", f)
	if err == nil || err.Error() != "app/BUILD.bazel: rules_py_roots is only allowed in the root BUILD file" {
		t.Errorf("checkRootOnlyDirectives = %v", err)
	}
	if err := checkRootOnlyDirectives("", f); err != nil {
		t.Errorf("checkRootOnlyDirectives at the root = %v, want nil", err)
	}
}
