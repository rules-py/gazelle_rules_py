package gazelle_rules_py

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rules-py/gazelle_rules_py/graph"
)

func TestPackageLibraryCollectsTheDirectoryLibraries(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"svc/BUILD.bazel": "# gazelle:rules_py_package_library true\n# gazelle:rules_py_generate_tests false\n",
		"svc/__init__.py": "",
		"svc/a.py":        "",
		"svc/b.py":        "",
		"svc/test_a.py":   "",
		"svc/a_test.py":   "",
		"svc/conftest.py": "",
		"svc/sub/c.py":    "",
	})
	c, lang := configureRoot(t, root, "")
	svcC, f := configureNested(t, c, lang, root, "svc", "# gazelle:rules_py_package_library true\n# gazelle:rules_py_generate_tests false\n")
	res := generate(svcC, lang, root, "svc", f, "BUILD.bazel", "__init__.py", "a.py", "a_test.py", "b.py", "conftest.py", "test_a.py")
	barrel := findRule(res.Gen, "py_library", "svc")
	if barrel == nil {
		t.Fatalf("missing py_library svc in %v", kinds(res.Gen))
	}
	if got, want := barrel.AttrStrings("deps"), []string{":__init__", ":a", ":b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("svc deps = %v, want %v", got, want)
	}
	if got, want := barrel.AttrStrings("visibility"), []string{"//visibility:public"}; !reflect.DeepEqual(got, want) {
		t.Errorf("svc visibility = %v, want %v", got, want)
	}
	subC, _ := configureNested(t, svcC, lang, root, "svc/sub", "")
	sub := generate(subC, lang, root, "svc/sub", nil, "c.py")
	if got, want := kinds(sub.Gen), []string{"py_library:c", "py_library:sub"}; !reflect.DeepEqual(got, want) {
		t.Errorf("svc/sub Gen = %v, want %v", got, want)
	}
}

func TestPackageLibraryRenamesTheFileNamedAfterTheDirectory(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"orders/BUILD.bazel": "# gazelle:rules_py_package_library true\n",
		"orders/__init__.py": "",
		"orders/orders.py":   "",
		"orders/other.py":    "from orders import orders\n",
		"app/main.py":        "from orders import orders\n",
	})
	c, lang := configureRoot(t, root, "")
	ordersC, f := configureNested(t, c, lang, root, "orders", "# gazelle:rules_py_package_library true\n")
	res := generate(ordersC, lang, root, "orders", f, "BUILD.bazel", "__init__.py", "orders.py", "other.py")
	if got, want := kinds(res.Gen), []string{"py_library:__init__", "py_library:orders_lib", "py_library:other", "py_library:orders"}; !reflect.DeepEqual(got, want) {
		t.Errorf("orders Gen = %v, want %v", got, want)
	}
	if got, want := findRule(res.Gen, "py_library", "orders").AttrStrings("deps"), []string{":__init__", ":orders_lib", ":other"}; !reflect.DeepEqual(got, want) {
		t.Errorf("orders deps = %v, want %v", got, want)
	}
	if got, want := findRule(res.Gen, "py_library", "other").AttrStrings("deps"), []string{":orders_lib"}; !reflect.DeepEqual(got, want) {
		t.Errorf("other deps = %v, want %v", got, want)
	}
	appC, _ := configureNested(t, c, lang, root, "app", "")
	app := generate(appC, lang, root, "app", nil, "main.py")
	if got, want := findRule(app.Gen, "py_library", "main").AttrStrings("deps"), []string{"//orders:orders_lib"}; !reflect.DeepEqual(got, want) {
		t.Errorf("app/main deps = %v, want %v", got, want)
	}
}

func TestPackageLibraryRejectsTheDirectoryAndLibFileTogether(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"orders/BUILD.bazel":   "# gazelle:rules_py_package_library true\n",
		"orders/orders.py":     "",
		"orders/orders_lib.py": "",
	})
	res, err := graph.Analyze(root, graph.Config{Roots: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	err = checkPackageLibraryNames(res)
	want := "rules_py_package_library: orders/orders.py and orders/orders_lib.py both want the py_library orders_lib"
	if err == nil || err.Error() != want {
		t.Errorf("checkPackageLibraryNames = %v, want %q", err, want)
	}
}

func TestPackageLibraryIsNotGeneratedAtTheRootOrWhenOff(t *testing.T) {
	root := t.TempDir()
	build := "# gazelle:rules_py_package_library false\n\npy_library(\n    name = \"svc\",\n    deps = [\":a\"],\n)\n"
	writeFiles(t, root, map[string]string{
		"main.py":         "",
		"svc/a.py":        "",
		"svc/BUILD.bazel": build,
	})
	c, lang := configureRoot(t, root, "# gazelle:rules_py_package_library true\n")
	rootRes := generate(c, lang, root, "", nil, "main.py")
	if got, want := kinds(rootRes.Gen), []string{"py_library:main"}; !reflect.DeepEqual(got, want) {
		t.Errorf("root Gen = %v, want %v", got, want)
	}
	svcC, f := configureNested(t, c, lang, root, "svc", build)
	res := generate(svcC, lang, root, "svc", f, "BUILD.bazel", "a.py")
	if !strings.Contains(strings.Join(kinds(res.Empty), ","), "py_library:svc") {
		t.Errorf("Empty = %v, want the old py_library svc removed", kinds(res.Empty))
	}
}
