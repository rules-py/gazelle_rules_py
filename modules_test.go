package gazelle_rules_py

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bazelbuild/bazel-gazelle/language"
)

const pythonManifestYAML = `manifest:
  modules_mapping:
    google.protobuf: protobuf
    yaml: PyYAML
    zope: zope.interface
    "on": on-off
    ruamel.yaml: _Ruamel..YAML-
  pip_repository:
    name: pip
integrity: 0123abcd
`

func TestLoadModulesReadsAGazellePythonManifest(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"gazelle_python.yaml": pythonManifestYAML})
	got, err := loadModules(filepath.Join(root, "gazelle_python.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"google.protobuf": "@pip//protobuf",
		"yaml":            "@pip//pyyaml",
		"zope":            "@pip//zope_interface",
		"on":              "@pip//on_off",
		"ruamel.yaml":     "@pip//ruamel_yaml",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loadModules = %v, want %v", got, want)
	}
}

func TestLoadModulesPicksTheFormatByExtension(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"modules.json": `{"yaml": "@other//custom:yaml"}`,
		"manifest.yml": pythonManifestYAML,
	})
	jsonModules, err := loadModules(filepath.Join(root, "modules.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := jsonModules["yaml"], "@other//custom:yaml"; got != want {
		t.Errorf("modules.json yaml = %q, want %q", got, want)
	}
	ymlModules, err := loadModules(filepath.Join(root, "manifest.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ymlModules["yaml"], "@pip//pyyaml"; got != want {
		t.Errorf("manifest.yml yaml = %q, want %q", got, want)
	}
}

func TestLoadModulesRejectsAManifestWithoutPipRepository(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"gazelle_python.yaml": "manifest:\n  modules_mapping:\n    yaml: pyyaml\n"})
	_, err := loadModules(filepath.Join(root, "gazelle_python.yaml"))
	if err == nil || !strings.Contains(err.Error(), "pip_repository.name") {
		t.Errorf("loadModules error = %v, want one naming pip_repository.name", err)
	}
}

func TestGeneratesThirdPartyDepsFromAGazellePythonManifest(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"gazelle_python.yaml": "manifest:\n  modules_mapping:\n    google.protobuf: protobuf\n    yaml: PyYAML\n  pip_repository:\n    name: pip\n",
		"app/__init__.py":     "",
		"app/load.py":         "import yaml\nfrom google.protobuf import message\n",
	})
	c, lang := configureRoot(t, root, "# gazelle:rules_py_modules gazelle_python.yaml\n")
	res := lang.GenerateRules(language.GenerateArgs{
		Config:       c,
		Dir:          filepath.Join(root, "app"),
		Rel:          "app",
		RegularFiles: []string{"__init__.py", "load.py"},
	})
	lib := findRule(res.Gen, "py_library", "load")
	if lib == nil {
		t.Fatalf("missing py_library load")
	}
	want := []string{"@pip//protobuf", "@pip//pyyaml"}
	if got := lib.AttrStrings("deps"); !reflect.DeepEqual(got, want) {
		t.Errorf("load deps = %v, want %v", got, want)
	}
}
