package graph

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, root string, files map[string]string) {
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

func TestStringRefsBecomeLazyDepsOfTheirLongestModulePrefix(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"settings/__init__.py":   "",
		"settings/base.py":       "EXT = ['rendering.template.i18n', 'api.example.com', 'rendering', 'six.moves.x']\n",
		"rendering/__init__.py":  "",
		"rendering/template.py":  "",
		"core/__init__.py":       "",
		"core/logic/__init__.py": "",
		"core/logic/account.py":  "",
		"testing/__init__.py":    "",
		"testing/patches.py":     "def start():\n    mock.patch('core.logic.account.run').start()\n",
		"api/__init__.py":        "",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}, StringRefDirs: []string{"settings"}})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]string{
		"settings/base.py":   {"rendering/template.py"},
		"testing/patches.py": {"core/logic/account.py"},
	} {
		f := res.Files[path]
		if len(f.Deps) != 0 || len(f.TypeDeps) != 0 {
			t.Errorf("%s: Deps=%v TypeDeps=%v, want none", path, f.Deps, f.TypeDeps)
		}
		if !reflect.DeepEqual(f.LazyDeps, want) {
			t.Errorf("%s: LazyDeps=%v, want %v", path, f.LazyDeps, want)
		}
		if len(f.ThirdParty) != 0 {
			t.Errorf("%s: ThirdParty=%v, want none", path, f.ThirdParty)
		}
	}
}

func TestStringRefsChainButDoNotFormBundles(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"a/__init__.py": "",
		"a/x.py":        "REF = 'a.y.thing'\n",
		"a/y.py":        "REF = 'a.x.thing'\nOTHER = 'a.z.thing'\n",
		"a/z.py":        "",
		"b/__init__.py": "",
		"b/w.py":        "REF = 'a.z.thing'\n",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}, StringRefDirs: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Bundles) != 0 {
		t.Errorf("Bundles = %+v, want none", res.Bundles)
	}
	if got := res.Files["a/x.py"].LazyDeps; !reflect.DeepEqual(got, []string{"a/y.py", "a/z.py"}) {
		t.Errorf("a/x.py LazyDeps = %v, want [a/y.py a/z.py]", got)
	}
	if got := res.Files["b/w.py"].LazyDeps; len(got) != 0 {
		t.Errorf("b/w.py LazyDeps = %v, want none: b is not a string-ref dir", got)
	}
}

func TestDataOfTheSamePackage(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"flags/BUILD.bazel":    "",
		"flags/__init__.py":    "",
		"flags/utils.py":       "import os\nP = os.path.join(os.path.dirname(__file__), 'control.json')\nQ = 'sub/rules.yaml'\nR = '../other/x.json'\nS = 'missing.json'\n",
		"flags/control.json":   "{}",
		"flags/sub/rules.yaml": "",
		"other/BUILD.bazel":    "",
		"other/x.json":         "{}",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	f := res.Files["flags/utils.py"]
	if !reflect.DeepEqual(f.Data, []string{"control.json", "sub/rules.yaml"}) {
		t.Errorf("Data = %v, want [control.json sub/rules.yaml]", f.Data)
	}
	if !reflect.DeepEqual(f.DataPackages, []string{"other"}) {
		t.Errorf("DataPackages = %v, want [other]", f.DataPackages)
	}
	if got := res.Exports["other"]; !reflect.DeepEqual(got, []string{"x.json"}) {
		t.Errorf("Exports[other] = %v, want [x.json]", got)
	}
}

func TestDataOfASubpackageIsExported(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"catalog/BUILD.bazel":            "",
		"catalog/__init__.py":            "",
		"catalog/consts.py":              "from os import path\nP = path.join(path.dirname(__file__), 'eval/data/products.txt')\n",
		"catalog/eval/BUILD.bazel":       "",
		"catalog/eval/data/products.txt": "",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	f := res.Files["catalog/consts.py"]
	if len(f.Data) != 0 || !reflect.DeepEqual(f.DataPackages, []string{"catalog/eval"}) {
		t.Errorf("Data = %v, DataPackages = %v, want none and [catalog/eval]", f.Data, f.DataPackages)
	}
	if got := res.Exports["catalog/eval"]; !reflect.DeepEqual(got, []string{"data/products.txt"}) {
		t.Errorf("Exports[catalog/eval] = %v, want [data/products.txt]", got)
	}
}

func TestRepoRootPathsAreData(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"libs/t/BUILD.bazel":          "",
		"libs/t/test_img.py":          "IMG = 'tests/img/a.jpg'\nHTML = 'libs/t/data/page.html'\nROUTE = 'api/v3/users.json'\nDIR = 'tests/img/sub.d'\n",
		"libs/t/data/page.html":       "",
		"tests/img/BUILD.bazel":       "",
		"tests/img/a.jpg":             "",
		"tests/img/sub.d/BUILD.bazel": "",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	f := res.Files["libs/t/test_img.py"]
	if !reflect.DeepEqual(f.Data, []string{"data/page.html"}) || !reflect.DeepEqual(f.DataPackages, []string{"tests/img"}) {
		t.Errorf("Data = %v, DataPackages = %v, want [data/page.html] and [tests/img]", f.Data, f.DataPackages)
	}
	if got := res.Exports["tests/img"]; !reflect.DeepEqual(got, []string{"a.jpg"}) {
		t.Errorf("Exports[tests/img] = %v, want [a.jpg]", got)
	}
}

func TestUnresolvedSettingsStringsAreKeptForThirdPartyLookup(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"settings/__init__.py": "",
		"settings/base.py":     "INSTALLED_APPS = ['django_extensions', 'os', 'settings.base']\n",
		"libs/x.py":            "Y = 'django_extensions'\n",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}, StringRefDirs: []string{"settings"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Files["settings/base.py"].StringModules; !reflect.DeepEqual(got, []string{"django_extensions"}) {
		t.Errorf("settings StringModules = %v, want [django_extensions]", got)
	}
	if got := res.Files["libs/x.py"].StringModules; len(got) != 0 {
		t.Errorf("libs StringModules = %v, want none", got)
	}
}

func TestDataInNewPythonPackageWithoutExistingBuildFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"BUILD.bazel":       "",
		"app/models.py":     "import os\nP = os.path.join(os.path.dirname(__file__), 'defaults.json')\n",
		"app/defaults.json": "{}",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	f := res.Files["app/models.py"]
	if !reflect.DeepEqual(f.Data, []string{"defaults.json"}) {
		t.Errorf("Data = %v, want [defaults.json]", f.Data)
	}
	if len(f.DataPackages) != 0 {
		t.Errorf("DataPackages = %v, want none", f.DataPackages)
	}
}

func TestBundleNameCollisionDisambiguatedDeterministically(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"a/__init__.py":   "",
		"a/b_c.py":        "def f():\n    import a.other1\n",
		"a/other1.py":     "import a.b_c\n",
		"a_b/__init__.py": "",
		"a_b/c.py":        "def g():\n    import a_b.other2\n",
		"a_b/other2.py":   "import a_b.c\n",
	})
	res1, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res1.Bundles) != 2 {
		t.Fatalf("len(Bundles) = %d, want 2: %+v", len(res1.Bundles), res1.Bundles)
	}
	if res1.Bundles[0].Name == res1.Bundles[1].Name {
		t.Errorf("bundle names collided: %q", res1.Bundles[0].Name)
	}
	for _, b := range res1.Bundles {
		if !strings.HasPrefix(b.Name, "cycle_a_b_c_") {
			t.Errorf("bundle name %q does not have disambiguated prefix cycle_a_b_c_", b.Name)
		}
	}
	if !reflect.DeepEqual(res1.Bundles, res2.Bundles) {
		t.Errorf("non-deterministic bundles: %+v vs %+v", res1.Bundles, res2.Bundles)
	}
}

func TestDuplicateDataRefsAreDeduplicated(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"app/BUILD.bazel":   "",
		"app/models.py":     "import os\nA = os.path.join(os.path.dirname(__file__), 'defaults.json')\nB = './defaults.json'\nC = 'app/defaults.json'\n",
		"app/defaults.json": "{}",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Files["app/models.py"].Data; !reflect.DeepEqual(got, []string{"defaults.json"}) {
		t.Errorf("Data = %v, want [defaults.json]", got)
	}
}

func TestAnalyzePropagatesReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000 files")
	}
	root := t.TempDir()
	write(t, root, map[string]string{
		"app/unreadable.py": "import os\n",
	})
	target := filepath.Join(root, "app/unreadable.py")
	if err := os.Chmod(target, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(target, 0o644) })
	if _, err := Analyze(root, Config{Roots: []string{"."}}); err == nil {
		t.Errorf("Analyze() error = nil, want read error")
	}
}

func TestImportsResolveAgainstTheLongestOwnRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"svc_a/api/__init__.py":                        "",
		"svc_a/api/models.py":                          "",
		"svc_b/api/__init__.py":                        "",
		"svc_b/api/models.py":                          "",
		"svc_b/api/views.py":                           "from api import models\n",
		"svc_b/api/migrations/__init__.py":             "",
		"svc_b/api/migrations/0001_initial.py":         "from api import models\n",
		"svc_b/api/management/__init__.py":             "",
		"svc_b/api/management/commands/__init__.py":    "",
		"svc_b/api/management/commands/send-report.py": "from ...models import Thing\n",
	})
	res, err := Analyze(root, Config{Roots: []string{".", "svc_a", "svc_b"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"svc_b/api/models.py"}
	for _, path := range []string{
		"svc_b/api/views.py",
		"svc_b/api/migrations/0001_initial.py",
		"svc_b/api/management/commands/send-report.py",
	} {
		if got := res.Files[path].Deps; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Deps = %v, want %v", path, got, want)
		}
	}
}

func TestNestedRootWinsOverItsParentRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"apps/backend/__init__.py":         "",
		"apps/backend/models.py":           "",
		"apps/billing/backend/__init__.py": "",
		"apps/billing/backend/models.py":   "",
		"apps/billing/backend/views.py":    "from backend import models\n",
	})
	res, err := Analyze(root, Config{Roots: []string{"apps", "apps/billing"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"apps/billing/backend/models.py"}
	if got := res.Files["apps/billing/backend/views.py"].Deps; !reflect.DeepEqual(got, want) {
		t.Errorf("apps/billing/backend/views.py: Deps = %v, want %v", got, want)
	}
}

func TestSharedRootsKeepSiblingRootsApart(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"libs/common/__init__.py":           "",
		"apps/orders/notify/__init__.py":    "",
		"apps/orders/notify/email.py":       "",
		"apps/billing/invoices/__init__.py": "",
		"apps/billing/invoices/views.py":    "from notify import email\nfrom common import x\n",
		"apps/billing/reports/main.py":      "import invoices.views\n",
	})
	cfg := Config{Roots: []string{"apps/orders", "apps/billing", "libs"}}
	res, err := Analyze(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	views := "apps/billing/invoices/views.py"
	if got, want := res.Files[views].Deps, []string{"apps/orders/notify/email.py", "libs/common/__init__.py"}; !reflect.DeepEqual(got, want) {
		t.Errorf("without shared roots, %s: Deps = %v, want %v", views, got, want)
	}

	cfg.SharedRoots = []string{"libs"}
	res, err = Analyze(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := res.Files[views].Deps, []string{"libs/common/__init__.py"}; !reflect.DeepEqual(got, want) {
		t.Errorf("with shared roots, %s: Deps = %v, want %v", views, got, want)
	}
	if _, ok := res.Files[views].ThirdParty["notify.email"]; !ok {
		t.Errorf("with shared roots, %s: ThirdParty = %v, want notify.email unresolved", views, res.Files[views].ThirdParty)
	}
	main := "apps/billing/reports/main.py"
	if got, want := res.Files[main].Deps, []string{views}; !reflect.DeepEqual(got, want) {
		t.Errorf("with shared roots, %s: Deps = %v, want %v", main, got, want)
	}
}

func TestSharedRootsIncludeTheRootsAboveTheOwnRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"toolkit/__init__.py":   "",
		"apps/core/__init__.py": "",
		"apps/billing/views.py": "import toolkit\nimport core\n",
	})
	res, err := Analyze(root, Config{
		Roots:       []string{".", "apps", "apps/billing", "libs"},
		SharedRoots: []string{"libs"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"apps/core/__init__.py", "toolkit/__init__.py"}
	if got := res.Files["apps/billing/views.py"].Deps; !reflect.DeepEqual(got, want) {
		t.Errorf("apps/billing/views.py: Deps = %v, want %v", got, want)
	}
}

func TestSharedRootMustBeARoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"a.py": ""})
	if _, err := Analyze(root, Config{Roots: []string{"."}, SharedRoots: []string{"libs"}}); err == nil {
		t.Errorf("Analyze() error = nil, want an error for a shared root that is not a root")
	}
}

func TestSharedRootsApplyToStringRefsAndKeepRelativeImports(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"libs/common/__init__.py":           "",
		"libs/common/tasks.py":              "",
		"apps/orders/notify/__init__.py":    "",
		"apps/orders/notify/email.py":       "",
		"apps/billing/invoices/__init__.py": "",
		"apps/billing/invoices/models.py":   "",
		"apps/billing/invoices/views.py":    "from .models import Invoice\n",
		"apps/billing/settings/conf.py":     "TASKS = 'common.tasks'\nMAILER = 'notify.email'\n",
	})
	res, err := Analyze(root, Config{
		Roots:         []string{"apps/orders", "apps/billing", "libs"},
		SharedRoots:   []string{"libs"},
		StringRefDirs: []string{"apps/billing/settings"},
	})
	if err != nil {
		t.Fatal(err)
	}
	views := "apps/billing/invoices/views.py"
	if got, want := res.Files[views].Deps, []string{"apps/billing/invoices/models.py"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%s: Deps = %v, want %v", views, got, want)
	}
	conf := res.Files["apps/billing/settings/conf.py"]
	if got, want := conf.LazyDeps, []string{"libs/common/tasks.py"}; !reflect.DeepEqual(got, want) {
		t.Errorf("conf.py: LazyDeps = %v, want %v", got, want)
	}
	if got, want := conf.StringModules, []string{"notify.email"}; !reflect.DeepEqual(got, want) {
		t.Errorf("conf.py: StringModules = %v, want %v", got, want)
	}
}

func TestFileOutsideEveryRootStillResolvesAbsoluteImports(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"svc/lib/__init__.py": "",
		"svc/lib/util.py":     "",
		"tools/absolute.py":   "from lib import util\n",
	})
	res, err := Analyze(root, Config{Roots: []string{"svc"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := res.Files["tools/absolute.py"].Deps, []string{"svc/lib/util.py"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tools/absolute.py: Deps = %v, want %v", got, want)
	}
}

func TestRelativeImportsFromANonIdentifierDirectoryStayUnresolved(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"svc/lib/__init__.py":  "",
		"svc/lib/util.py":      "",
		"svc/api-v2/models.py": "",
		"svc/api-v2/views.py":  "from .models import Thing\nfrom lib import util\n",
	})
	res, err := Analyze(root, Config{Roots: []string{"svc"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := res.Files["svc/api-v2/views.py"].Deps, []string{"svc/lib/util.py"}; !reflect.DeepEqual(got, want) {
		t.Errorf("svc/api-v2/views.py: Deps = %v, want %v", got, want)
	}
}

func TestDisabledDirectoryLeavesTheGraph(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"legacy/BUILD.bazel":   "# gazelle:rules_py_extension disabled\n",
		"legacy/__init__.py":   "",
		"legacy/a.py":          "",
		"legacy/sub/b.py":      "",
		"app/main.py":          "import legacy.a\n",
		"tools/build/setup.py": "",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"legacy/__init__.py", "legacy/a.py", "legacy/sub/b.py"} {
		if _, ok := res.Files[p]; ok {
			t.Errorf("%s is in the graph, want it left out", p)
		}
	}
	if !res.Disabled["legacy"] || !res.Disabled["legacy/sub"] || res.Disabled["app"] || res.Disabled[""] {
		t.Errorf("Disabled = %v, want legacy and legacy/sub only", res.Disabled)
	}
	if _, ok := res.Files["app/main.py"].ThirdParty["legacy.a"]; !ok {
		t.Errorf("app/main.py: ThirdParty = %v, want legacy.a unresolved", res.Files["app/main.py"].ThirdParty)
	}
	if _, ok := res.Files["tools/build/setup.py"]; !ok {
		t.Errorf("tools/build/setup.py is missing: a directory named build is not a BUILD file")
	}
}

func TestDirectoryBelowADisabledOneCanEnableItAgain(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"legacy/BUILD":           "# gazelle:rules_py_extension enabled\n# gazelle:rules_py_extension disabled\n",
		"legacy/a.py":            "",
		"legacy/new/BUILD.bazel": "# gazelle:rules_py_extension enabled\n",
		"legacy/new/c.py":        "",
		"legacy/new/deep/d.py":   "",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Files["legacy/a.py"]; ok {
		t.Errorf("legacy/a.py is in the graph, want the last directive of legacy/BUILD to win")
	}
	for _, p := range []string{"legacy/new/c.py", "legacy/new/deep/d.py"} {
		if _, ok := res.Files[p]; !ok {
			t.Errorf("%s is missing from the graph", p)
		}
	}
}

func TestInvalidExtensionValueNamesTheFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"legacy/BUILD.bazel": "# gazelle:rules_py_extension off\n"})
	_, err := Analyze(root, Config{Roots: []string{"."}})
	if err == nil || !strings.Contains(err.Error(), "legacy/BUILD.bazel") || !strings.Contains(err.Error(), `"off"`) {
		t.Errorf("Analyze error = %v, want one naming legacy/BUILD.bazel and \"off\"", err)
	}
}

func TestPackageLibraryDirectiveIsInherited(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"svc/BUILD.bazel":     "# gazelle:rules_py_package_library true\n",
		"svc/a.py":            "",
		"svc/sub/b.py":        "",
		"svc/off/BUILD":       "# gazelle:rules_py_package_library false\n",
		"svc/off/c.py":        "",
		"svc/off/deep/d.py":   "",
		"tools/e.py":          "",
		"bad/BUILD.bazel":     "",
		"svc/sub/BUILD.bazel": "",
	})
	res, err := Analyze(root, Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"svc": true, "svc/sub": true}
	if !reflect.DeepEqual(res.PackageLibraries, want) {
		t.Errorf("PackageLibraries = %v, want %v", res.PackageLibraries, want)
	}
}

func TestInvalidPackageLibraryValueNamesTheFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"svc/BUILD": "# gazelle:rules_py_package_library maybe\n"})
	_, err := Analyze(root, Config{Roots: []string{"."}})
	if err == nil || !strings.Contains(err.Error(), "svc/BUILD") || !strings.Contains(err.Error(), `"maybe"`) {
		t.Errorf("Analyze error = %v, want one naming svc/BUILD and \"maybe\"", err)
	}
}
