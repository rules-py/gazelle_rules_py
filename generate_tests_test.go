package gazelle_rules_py

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bazelbuild/bazel-gazelle/config"
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/rule"
)

func configureNested(t *testing.T, parent *config.Config, lang language.Language, root, rel, build string) (*config.Config, *rule.File) {
	t.Helper()
	writeFiles(t, root, map[string]string{filepath.Join(rel, "BUILD.bazel"): build})
	f, err := rule.LoadFile(filepath.Join(root, rel, "BUILD.bazel"), rel)
	if err != nil {
		t.Fatal(err)
	}
	c := parent.Clone()
	lang.Configure(c, rel, f)
	return c, f
}

func kinds(rules []*rule.Rule) []string {
	var out []string
	for _, r := range rules {
		out = append(out, r.Kind()+":"+r.Name())
	}
	return out
}

func generate(c *config.Config, lang language.Language, root, rel string, f *rule.File, files ...string) language.GenerateResult {
	return lang.GenerateRules(language.GenerateArgs{Config: c, Dir: filepath.Join(root, rel), Rel: rel, File: f, RegularFiles: files})
}

func TestGenerateTestsFalseEmitsTestFilesAsLibraries(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"modules.json":    `{"pytest": "@pypi//pytest"}`,
		"app/__init__.py": "",
		"app/test_ok.py":  "import pytest\n",
		"app/ok_test.py":  "",
	})
	c, lang := configureRoot(t, root, "# gazelle:rules_py_modules modules.json\n# gazelle:rules_py_generate_tests false\n")
	appC, _ := configureNested(t, c, lang, root, "app", "")
	res := generate(appC, lang, root, "app", nil, "__init__.py", "ok_test.py", "test_ok.py")
	if got, want := kinds(res.Gen), []string{"py_library:__init__", "py_library:ok_test", "py_library:test_ok"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Gen = %v, want %v", got, want)
	}
	lib := findRule(res.Gen, "py_library", "test_ok")
	if lib == nil {
		t.Fatalf("missing py_library test_ok")
	}
	if got, want := lib.AttrStrings("deps"), []string{"@pypi//pytest"}; !reflect.DeepEqual(got, want) {
		t.Errorf("test_ok deps = %v, want %v", got, want)
	}
}

func TestGenerateTestsIsInheritedAndCanBeTurnedBackOn(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"app/test_a.py":        "",
		"app/sub/test_b.py":    "",
		"app/sub/on/test_c.py": "",
		"tools/test_d.py":      "",
	})
	c, lang := configureRoot(t, root, "")
	appC, _ := configureNested(t, c, lang, root, "app", "# gazelle:rules_py_generate_tests false\n")
	subC, _ := configureNested(t, appC, lang, root, "app/sub", "")
	onC, _ := configureNested(t, subC, lang, root, "app/sub/on", "# gazelle:rules_py_generate_tests true\n")
	toolsC, _ := configureNested(t, c, lang, root, "tools", "")
	for _, tc := range []struct {
		c    *config.Config
		rel  string
		file string
		want string
	}{
		{appC, "app", "test_a.py", "py_library:test_a"},
		{subC, "app/sub", "test_b.py", "py_library:test_b"},
		{onC, "app/sub/on", "test_c.py", testKind + ":test_c"},
		{toolsC, "tools", "test_d.py", testKind + ":test_d"},
	} {
		if got := kinds(generate(tc.c, lang, root, tc.rel, nil, tc.file).Gen); !reflect.DeepEqual(got, []string{tc.want}) {
			t.Errorf("%s: Gen = %v, want [%s]", tc.rel, got, tc.want)
		}
	}
}

func TestGenerateTestsFalseReplacesGeneratedTestsButKeepsHandWrittenOnes(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"app/test_ok.py": "",
		"app/manual.py":  "",
	})
	c, lang := configureRoot(t, root, "")
	build := "# gazelle:rules_py_generate_tests false\n\n" +
		"py_pytest_test(\n    name = \"test_ok\",\n    srcs = [\"test_ok.py\"],\n)\n\n" +
		"py_test(\n    name = \"tests\",\n    srcs = [\"manual.py\"],\n    main = \"manual.py\",\n)\n"
	appC, f := configureNested(t, c, lang, root, "app", build)
	res := generate(appC, lang, root, "app", f, "BUILD.bazel", "manual.py", "test_ok.py")
	if got, want := kinds(res.Gen), []string{"py_library:manual", "py_library:test_ok"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Gen = %v, want %v", got, want)
	}
	if got, want := kinds(res.Empty), []string{testKind + ":test_ok"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Empty = %v, want %v", got, want)
	}
}

func TestGenerateTestsRejectsANonBoolean(t *testing.T) {
	err := applyDirective(&settings{}, generateTestsDirective, "sometimes")
	if err == nil || !strings.Contains(err.Error(), generateTestsDirective) {
		t.Errorf("applyDirective = %v, want an error naming %s", err, generateTestsDirective)
	}
}

func TestGenerateTestsFalseKeepsAHandWrittenPytestTarget(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"app/test_ok.py":  "",
		"app/test_two.py": "",
	})
	c, lang := configureRoot(t, root, "")
	build := "# gazelle:rules_py_generate_tests false\n\n" +
		"py_pytest_test(\n    name = \"tests\",\n    srcs = glob([\"test_*.py\"]),\n)\n\n" +
		"py_pytest_test(\n    name = \"test_ok\",\n    srcs = [\"test_ok.py\"],\n)\n"
	appC, f := configureNested(t, c, lang, root, "app", build)
	res := generate(appC, lang, root, "app", f, "BUILD.bazel", "test_ok.py", "test_two.py")
	if got, want := kinds(res.Empty), []string{testKind + ":test_ok"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Empty = %v, want %v", got, want)
	}
}
