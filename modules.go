package gazelle_rules_py

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// pythonManifest is the part of a rules_python gazelle_python.yaml that maps
// third-party modules to labels.
type pythonManifest struct {
	Manifest struct {
		ModulesMapping map[string]string `yaml:"modules_mapping"`
		PipRepository  struct {
			Name string `yaml:"name"`
		} `yaml:"pip_repository"`
	} `yaml:"manifest"`
}

// loadModules reads the third-party module map named by rules_py_modules: a
// JSON object of module names to labels, or, for a .yaml or .yml file, a
// rules_python gazelle_python.yaml whose distributions become
// @<pip_repository.name>//<distribution> labels.
func loadModules(file string) (map[string]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(file)) {
	case ".yaml", ".yml":
		return parsePythonManifest(data)
	default:
		modules := map[string]string{}
		if err := json.Unmarshal(data, &modules); err != nil {
			return nil, err
		}
		return modules, nil
	}
}

func parsePythonManifest(data []byte) (map[string]string, error) {
	var m pythonManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	repo := m.Manifest.PipRepository.Name
	if repo == "" {
		return nil, fmt.Errorf("manifest.pip_repository.name is not set")
	}
	modules := make(map[string]string, len(m.Manifest.ModulesMapping))
	for module, distribution := range m.Manifest.ModulesMapping {
		modules[module] = "@" + repo + "//" + normalizedDistribution(distribution)
	}
	return modules, nil
}

var distributionSeparators = regexp.MustCompile(`[-_.]+`)

// normalizedDistribution spells a distribution name like the default
// snake_case label normalization of the rules_python Gazelle plugin: lowercase,
// each run of "-", "_" and "." as one "_", without leading or trailing "_".
func normalizedDistribution(name string) string {
	return strings.Trim(distributionSeparators.ReplaceAllString(strings.ToLower(name), "_"), "_")
}
