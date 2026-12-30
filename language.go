// Package gazelle_rules_py is a Gazelle language that generates one rules_py py_library or
// py_pytest_test per Python file, placing top-level imports in deps, deferred and cycle-closing
// imports in lazy_deps, and optionally TYPE_CHECKING imports in type_deps.
//
// Directives, set in the root BUILD file:
//
//	# gazelle:rules_py_roots .,libs                    import roots, in sys.path order
//	# gazelle:rules_py_shared_roots libs               isolate roots, sharing only these
//	# gazelle:rules_py_skip third_party,tmp            directories that are not analyzed
//	# gazelle:rules_py_bundles bazel/lazy_bundles      package of the cycle bundles
//	# gazelle:rules_py_modules bazel/modules.json      third-party module to label map
//	# gazelle:rules_py_string_refs settings            dirs whose dotted strings name modules
//	# gazelle:rules_py_emit_type_deps false            emit type_deps on py_library targets
//
// and, in any BUILD file, for that directory and the ones below it:
//
//	# gazelle:rules_py_extension disabled              leave the area out of the graph and its rules alone
//	# gazelle:rules_py_generate_tests false            emit test files as py_library
//	# gazelle:rules_py_package_library true            add a py_library named after each directory
package gazelle_rules_py

import (
	"flag"
	"fmt"
	"log"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/bazelbuild/bazel-gazelle/config"
	"github.com/bazelbuild/bazel-gazelle/label"
	"github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/repo"
	"github.com/bazelbuild/bazel-gazelle/resolve"
	"github.com/bazelbuild/bazel-gazelle/rule"

	"github.com/rules-py/gazelle_rules_py/graph"
	"github.com/rules-py/gazelle_rules_py/pyscan"
)

const languageName = "rules_py"

const (
	rootsDirective         = "rules_py_roots"
	sharedRootsDirective   = "rules_py_shared_roots"
	skipDirective          = "rules_py_skip"
	bundlesDirective       = "rules_py_bundles"
	modulesDirective       = "rules_py_modules"
	stringsDirective       = "rules_py_string_refs"
	emitTypeDepsDirective  = "rules_py_emit_type_deps"
	generateTestsDirective = "rules_py_generate_tests"
)

type settings struct {
	roots          []string
	sharedRoots    []string
	skip           []string
	bundlesPackage string
	stringRefDirs  []string
	modulesFile    string
	emitTypeDeps   bool
	generateTests  bool
}

type rulesPy struct {
	once        sync.Once
	result      *graph.Result
	binaryMains map[string]bool
	barrels     map[string]string
	imported    map[string]bool
	modules     map[string]string
	unmapped    map[string]bool
	unmappedM   sync.Mutex
}

// NewLanguage returns the rules_py Gazelle language.
func NewLanguage() language.Language {
	return &rulesPy{unmapped: map[string]bool{}}
}

func (*rulesPy) Name() string { return languageName }

func (*rulesPy) RegisterFlags(*flag.FlagSet, string, *config.Config) {}

func (*rulesPy) CheckFlags(*flag.FlagSet, *config.Config) error { return nil }

func (*rulesPy) KnownDirectives() []string {
	return []string{
		rootsDirective,
		sharedRootsDirective,
		skipDirective,
		bundlesDirective,
		modulesDirective,
		stringsDirective,
		emitTypeDepsDirective,
		graph.ExtensionDirective,
		generateTestsDirective,
		graph.PackageLibraryDirective,
	}
}

var rootOnlyDirectives = map[string]bool{
	rootsDirective:        true,
	sharedRootsDirective:  true,
	skipDirective:         true,
	bundlesDirective:      true,
	modulesDirective:      true,
	stringsDirective:      true,
	emitTypeDepsDirective: true,
}

// checkRootOnlyDirectives rejects the directives that configure the whole analysis in a BUILD
// file other than the root one, where they used to be ignored without a word.
func checkRootOnlyDirectives(rel string, f *rule.File) error {
	if f == nil || rel == "" {
		return nil
	}
	for _, d := range f.Directives {
		if rootOnlyDirectives[d.Key] {
			return fmt.Errorf("%s: %s is only allowed in the root BUILD file", path.Join(rel, filepath.Base(f.Path)), d.Key)
		}
	}
	return nil
}

// Configure gives each directory its own copy of the settings, so the emission directives
// (rules_py_generate_tests) apply to the directory where they appear and the ones below it.
func (*rulesPy) Configure(c *config.Config, rel string, f *rule.File) {
	var s *settings
	if parent, ok := c.Exts[languageName].(*settings); ok {
		inherited := *parent
		s = &inherited
	} else {
		s = &settings{
			roots:          []string{"."},
			bundlesPackage: "bazel/lazy_bundles",
			generateTests:  true,
		}
	}
	c.Exts[languageName] = s
	if err := checkRootOnlyDirectives(rel, f); err != nil {
		log.Fatalf("%s: %v", languageName, err)
	}
	if f == nil {
		return
	}
	for _, d := range f.Directives {
		if err := applyDirective(s, d.Key, d.Value); err != nil {
			log.Fatalf("%s: %v", languageName, err)
		}
	}
}

func applyDirective(s *settings, key, value string) error {
	switch key {
	case rootsDirective:
		roots := splitList(value)
		if len(roots) == 0 {
			return fmt.Errorf("%s must list at least one root", rootsDirective)
		}
		s.roots = roots
	case sharedRootsDirective:
		shared := splitList(value)
		if len(shared) == 0 {
			return fmt.Errorf("%s must list at least one root", sharedRootsDirective)
		}
		s.sharedRoots = shared
	case skipDirective:
		s.skip = splitList(value)
	case stringsDirective:
		s.stringRefDirs = splitList(value)
	case bundlesDirective:
		pkg := strings.Trim(strings.TrimSpace(value), "/")
		if pkg == "" {
			return fmt.Errorf("%s must be a non-empty subpackage", bundlesDirective)
		}
		s.bundlesPackage = pkg
	case modulesDirective:
		s.modulesFile = strings.TrimSpace(value)
	case emitTypeDepsDirective:
		v, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("invalid %s value %q: %w", emitTypeDepsDirective, value, err)
		}
		s.emitTypeDeps = v
	case generateTestsDirective:
		v, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("invalid %s value %q: %w", generateTestsDirective, value, err)
		}
		s.generateTests = v
	}
	return nil
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.Trim(strings.TrimSpace(p), "/"); p != "" {
			out = append(out, p)
		}
	}
	return out
}

const testKind = "py_pytest_test"

var mergeableAttrs = map[string]bool{
	"srcs":      true,
	"data":      true,
	"deps":      true,
	"lazy_deps": true,
	"type_deps": true,
	"imports":   true,
}

func (*rulesPy) Kinds() map[string]rule.KindInfo {
	info := rule.KindInfo{
		NonEmptyAttrs:  map[string]bool{"srcs": true, "deps": true},
		MergeableAttrs: mergeableAttrs,
	}
	return map[string]rule.KindInfo{
		"py_library": info,
		testKind:     info,
		"filegroup":  {NonEmptyAttrs: map[string]bool{"srcs": true}, MergeableAttrs: map[string]bool{"srcs": true}},
	}
}

func (*rulesPy) Loads() []rule.LoadInfo {
	return []rule.LoadInfo{{Name: "@rules_py//py:defs.bzl", Symbols: []string{"py_library", testKind}}}
}

func (*rulesPy) Fix(*config.Config, *rule.File) {}

func (*rulesPy) Imports(*config.Config, *rule.Rule, *rule.File) []resolve.ImportSpec { return nil }

func (*rulesPy) Embeds(*rule.Rule, label.Label) []label.Label { return nil }

func (*rulesPy) Resolve(*config.Config, *resolve.RuleIndex, *repo.RemoteCache, *rule.Rule, interface{}, label.Label) {
}

func (l *rulesPy) analyze(c *config.Config, s *settings) {
	l.once.Do(func() {
		res, err := graph.Analyze(c.RepoRoot, graph.Config{
			Roots:         s.roots,
			SharedRoots:   s.sharedRoots,
			Skip:          append(append([]string{}, s.skip...), s.bundlesPackage),
			StringRefDirs: s.stringRefDirs,
		})
		if err != nil {
			log.Fatalf("%s: %v", languageName, err)
		}
		l.result = res
		l.barrels = packageLibraries(res)
		files := buildFiles(c.RepoRoot, res)
		l.binaryMains = findBinaryMains(files)
		if err := checkPackageLibraryNames(res, files, l.binaryMains); err != nil {
			log.Fatalf("%s: %v", languageName, err)
		}
		l.imported = importedFiles(res)
		l.modules = map[string]string{}
		if s.modulesFile != "" {
			modules, err := loadModules(filepath.Join(c.RepoRoot, s.modulesFile))
			if err != nil {
				log.Fatalf("%s: %s: %v", languageName, s.modulesFile, err)
			}
			l.modules = modules
		}
	})
}

func (l *rulesPy) GenerateRules(args language.GenerateArgs) language.GenerateResult {
	s := args.Config.Exts[languageName].(*settings)
	l.analyze(args.Config, s)
	var res language.GenerateResult
	if l.result.Disabled[args.Rel] {
		return res
	}
	if args.Rel == s.bundlesPackage {
		current := map[string]bool{}
		for _, b := range l.result.Bundles {
			r := rule.NewRule("py_library", b.Name)
			r.SetAttr("deps", l.labels(b.Members, args.Rel, s))
			r.SetAttr("visibility", []string{"//visibility:public"})
			res.Gen = append(res.Gen, r)
			res.Imports = append(res.Imports, nil)
			current[b.Name] = true
		}
		if args.File != nil {
			for _, r := range args.File.Rules {
				if r.Kind() == "py_library" && !current[r.Name()] {
					res.Empty = append(res.Empty, rule.NewRule("py_library", r.Name()))
				}
			}
		}
		return res
	}
	generated := map[string]bool{}
	for _, name := range args.RegularFiles {
		if !strings.HasSuffix(name, ".py") {
			continue
		}
		f := l.result.Files[path.Join(args.Rel, name)]
		if f == nil {
			continue
		}
		kind := "py_library"
		if s.generateTests && isTestFile(name) && !l.imported[f.Path] {
			kind = testKind
		}
		r := rule.NewRule(kind, l.libraryName(path.Join(args.Rel, name)))
		r.SetAttr("srcs", []string{name})
		ov := overriddenImports(args.Config, args.Rel, f.Resolved)
		var deps []string
		deps = append(deps, l.labels(ov.without(f.Deps), args.Rel, s)...)
		deps = append(deps, ov.labels[pyscan.TopLevel]...)
		deps = append(deps, l.thirdParty(args.Config, args.Rel, f.ThirdParty, pyscan.TopLevel, pyscan.Deferred)...)
		deps = append(deps, l.stringModules(args.Config, args.Rel, f.StringModules)...)
		if kind == testKind {
			deps = append(deps, l.labels(ov.without(f.LazyDeps), args.Rel, s)...)
			deps = append(deps, ov.labels[pyscan.Deferred]...)
			deps = append(deps, l.thirdParty(args.Config, args.Rel, map[string]pyscan.Kind{"pytest": pyscan.TopLevel}, pyscan.TopLevel)...)
			deps = append(deps, l.labels(l.conftests(args.Rel), args.Rel, s)...)
			deps = append(deps, l.labels(l.packageInits(args.Rel), args.Rel, s)...)
		} else {
			setNonEmpty(r, "lazy_deps", dedupSorted(append(l.labels(ov.without(f.LazyDeps), args.Rel, s), ov.labels[pyscan.Deferred]...)))
			if s.emitTypeDeps {
				typeDeps := append(l.labels(ov.without(f.TypeDeps), args.Rel, s), ov.labels[pyscan.TypeOnly]...)
				typeDeps = append(typeDeps, l.thirdParty(args.Config, args.Rel, f.ThirdParty, pyscan.TypeOnly)...)
				setNonEmpty(r, "type_deps", dedupSorted(typeDeps))
			}
		}
		setNonEmpty(r, "deps", dedupSorted(deps))
		data := append([]string{}, f.Data...)
		for _, pkg := range f.DataPackages {
			data = append(data, "//"+pkg+":"+graph.DataGroup)
		}
		setNonEmpty(r, "data", data)
		setNonEmpty(r, "imports", importsFor(args.Rel, s.roots))
		if kind == "py_library" {
			r.SetAttr("visibility", []string{"//visibility:public"})
		}
		res.Gen = append(res.Gen, r)
		res.Imports = append(res.Imports, nil)
		generated[kind+":"+r.Name()] = true
	}
	if name := l.barrels[args.Rel]; name != "" {
		var members []string
		for _, file := range args.RegularFiles {
			if _, ok := l.result.Files[path.Join(args.Rel, file)]; ok && isPackageLibraryMember(file) {
				members = append(members, ":"+l.libraryName(path.Join(args.Rel, file)))
			}
		}
		if len(members) > 0 {
			r := rule.NewRule("py_library", name)
			r.SetAttr("deps", dedupSorted(members))
			r.SetAttr("visibility", []string{"//visibility:public"})
			res.Gen = append(res.Gen, r)
			res.Imports = append(res.Imports, nil)
			generated["py_library:"+name] = true
		}
	}
	if files := l.result.Exports[args.Rel]; len(files) > 0 {
		r := rule.NewRule("filegroup", graph.DataGroup)
		r.SetAttr("srcs", files)
		r.SetAttr("visibility", []string{"//visibility:public"})
		res.Gen = append(res.Gen, r)
		res.Imports = append(res.Imports, nil)
		generated["filegroup:"+graph.DataGroup] = true
	}
	if args.File != nil {
		testFileTargets := map[string]bool{}
		for _, name := range args.RegularFiles {
			if strings.HasSuffix(name, ".py") && isTestFile(name) {
				testFileTargets[targetName(name)] = true
			}
		}
		for _, r := range args.File.Rules {
			generatedKind := r.Kind() == "py_library" || r.Kind() == testKind || (r.Kind() == "filegroup" && r.Name() == graph.DataGroup)
			handWrittenTest := r.Kind() == testKind && !s.generateTests && !testFileTargets[r.Name()]
			if generatedKind && !handWrittenTest && !generated[r.Kind()+":"+r.Name()] {
				res.Empty = append(res.Empty, rule.NewRule(r.Kind(), r.Name()))
			}
		}
	}
	return res
}

func dedupSorted(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func setNonEmpty(r *rule.Rule, attr string, values []string) {
	if len(values) > 0 {
		r.SetAttr(attr, values)
	}
}

func isTestFile(name string) bool {
	return strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py")
}

func targetName(file string) string {
	return strings.TrimSuffix(file, ".py")
}

func (l *rulesPy) libraryName(p string) string {
	return libraryNameFor(l.barrels, l.binaryMains, p)
}

// libraryNameFor is the name of the rule generated for the Python file p: its base name, with
// "_lib" added when p is the main of a hand-written py_binary or is named after a directory
// that gets a package library (barrels, from packageLibraries).
func libraryNameFor(barrels map[string]string, binaryMains map[string]bool, p string) string {
	name := targetName(path.Base(p))
	if binaryMains[p] || name == barrels[graph.Dir(p)] {
		name += "_lib"
	}
	return name
}

// packageLibraryName is the name of the py_library a directory gets over its files when
// rules_py_package_library is true there, or "" when it gets none. The root has no name to
// give it, so it never gets one.
func packageLibraryName(res *graph.Result, dir string) string {
	if dir == "" || !res.PackageLibraries[dir] {
		return ""
	}
	return path.Base(dir)
}

// packageLibraries maps each directory that gets a package library to its name: the directories
// where rules_py_package_library is true with at least one member file (neither a test nor
// conftest.py). Only these get the package library, and only in these is <dir>.py renamed.
func packageLibraries(res *graph.Result) map[string]string {
	barrels := map[string]string{}
	for p := range res.Files {
		dir := graph.Dir(p)
		if name := packageLibraryName(res, dir); name != "" && isPackageLibraryMember(path.Base(p)) {
			barrels[dir] = name
		}
	}
	return barrels
}

// checkPackageLibraryNames fails, naming both sides, when the package library of a directory
// would share its name with another target of that directory: the library of <dir>.py, renamed
// <dir>_lib, next to <dir>_lib.py; the library of a file renamed to <dir> because it is the main
// of a hand-written py_binary; the py_data filegroup; or a hand-written rule of another kind,
// which Gazelle would keep in place of the package library without a word. A py_pytest_test
// named after a test file of the directory is the plugin's own from an earlier run, which this
// run renames or removes, so it is no conflict.
func checkPackageLibraryNames(res *graph.Result, files map[string]*rule.File, binaryMains map[string]bool) error {
	barrels := packageLibraries(res)
	testTargets := map[string]bool{}
	for p := range res.Files {
		if isTestFile(path.Base(p)) {
			testTargets[path.Join(graph.Dir(p), targetName(path.Base(p)))] = true
		}
	}
	var conflicts []string
	for p := range res.Files {
		dir := graph.Dir(p)
		name, ok := barrels[dir]
		if !ok {
			continue
		}
		if path.Base(p) == name+"_lib.py" {
			if _, ok := res.Files[path.Join(dir, name+".py")]; ok {
				conflicts = append(conflicts, fmt.Sprintf("%s and %s both want the py_library %s_lib", path.Join(dir, name+".py"), p, name))
			}
		}
		if libraryNameFor(barrels, binaryMains, p) == name {
			conflicts = append(conflicts, fmt.Sprintf("%s, the main of a py_binary, and the package library of %s both want the py_library %s", p, dir, name))
		}
	}
	for dir, name := range barrels {
		if name == graph.DataGroup && len(res.Exports[dir]) > 0 {
			conflicts = append(conflicts, fmt.Sprintf("the package library of %s and its filegroup both want the name %s", dir, name))
		}
		f := files[dir]
		if f == nil {
			continue
		}
		for _, r := range f.Rules {
			generatedTest := r.Kind() == testKind && testTargets[path.Join(dir, r.Name())]
			if r.Name() == name && r.Kind() != "py_library" && !generatedTest {
				conflicts = append(conflicts, fmt.Sprintf("%s has a %s named %s, the name of the package library of %s", path.Join(dir, filepath.Base(f.Path)), r.Kind(), name, dir))
			}
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	sort.Strings(conflicts)
	return fmt.Errorf("%s: %s", graph.PackageLibraryDirective, strings.Join(conflicts, "; "))
}

func isPackageLibraryMember(name string) bool {
	return strings.HasSuffix(name, ".py") && !isTestFile(name) && name != "conftest.py"
}

func importedFiles(res *graph.Result) map[string]bool {
	out := map[string]bool{}
	for _, f := range res.Files {
		for _, list := range [][]string{f.Deps, f.LazyDeps, f.TypeDeps} {
			for _, e := range list {
				out[e] = true
			}
		}
	}
	for _, b := range res.Bundles {
		for _, m := range b.Members {
			out[m] = true
		}
	}
	return out
}

// buildFiles loads the BUILD.bazel, or else the BUILD, of every directory with Python files;
// a directory without one maps to nil.
func buildFiles(root string, res *graph.Result) map[string]*rule.File {
	files := map[string]*rule.File{}
	for p := range res.Files {
		dir := graph.Dir(p)
		if _, seen := files[dir]; seen {
			continue
		}
		files[dir] = nil
		for _, name := range []string{"BUILD.bazel", "BUILD"} {
			if f, err := rule.LoadFile(filepath.Join(root, dir, name), dir); err == nil {
				files[dir] = f
				break
			}
		}
	}
	return files
}

func findBinaryMains(files map[string]*rule.File) map[string]bool {
	mains := map[string]bool{}
	for dir, f := range files {
		if f == nil {
			continue
		}
		for _, r := range f.Rules {
			if r.Kind() != "py_binary" {
				continue
			}
			main := r.AttrString("main")
			if srcs := r.AttrStrings("srcs"); main == "" && len(srcs) == 1 {
				main = srcs[0]
			}
			main = strings.TrimPrefix(main, ":")
			if main != "" && !strings.HasPrefix(main, "//") {
				mains[path.Join(dir, main)] = true
			}
		}
	}
	return mains
}

func (l *rulesPy) labels(entries []string, pkg string, s *settings) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		dir, name := s.bundlesPackage, e
		if strings.HasSuffix(e, ".py") {
			dir, name = graph.Dir(e), l.libraryName(e)
		}
		if dir == pkg {
			out = append(out, ":"+name)
		} else {
			out = append(out, "//"+dir+":"+name)
		}
	}
	sort.Strings(out)
	return out
}

func (l *rulesPy) thirdParty(c *config.Config, pkg string, modules map[string]pyscan.Kind, kinds ...pyscan.Kind) []string {
	want := map[pyscan.Kind]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	seen := map[string]bool{}
	var out []string
	for m, k := range modules {
		if !want[k] {
			continue
		}
		lbl, ok := l.thirdPartyLabel(c, pkg, m)
		if !ok {
			l.unmappedM.Lock()
			l.unmapped[m] = true
			l.unmappedM.Unlock()
			continue
		}
		if !seen[lbl] {
			seen[lbl] = true
			out = append(out, lbl)
		}
	}
	sort.Strings(out)
	return out
}

func (l *rulesPy) stringModules(c *config.Config, pkg string, names []string) []string {
	var out []string
	for _, n := range names {
		if lbl, ok := l.thirdPartyLabel(c, pkg, n); ok {
			out = append(out, lbl)
		}
	}
	return out
}

func (l *rulesPy) conftests(pkg string) []string {
	var out []string
	for dir := pkg; ; dir = graph.Dir(dir) {
		if _, ok := l.result.Files[path.Join(dir, "conftest.py")]; ok {
			out = append(out, path.Join(dir, "conftest.py"))
		}
		if dir == "" {
			return out
		}
	}
}

func (l *rulesPy) packageInits(pkg string) []string {
	var out []string
	for dir := pkg; ; dir = graph.Dir(dir) {
		init := path.Join(dir, "__init__.py")
		if _, ok := l.result.Files[init]; !ok {
			return out
		}
		out = append(out, init)
		if dir == "" {
			return out
		}
	}
}

func (l *rulesPy) thirdPartyLabel(c *config.Config, pkg, module string) (string, bool) {
	if lbl, ok := resolveOverride(c, pkg, module); ok {
		return lbl, true
	}
	return l.moduleLabel(module)
}

// resolveOverride returns the label of the `# gazelle:resolve py` directive that applies to
// module, or to its closest parent module, as seen from pkg.
func resolveOverride(c *config.Config, pkg, module string) (string, bool) {
	for m := module; m != ""; m = parentModule(m) {
		if lbl, ok := resolve.FindRuleWithOverride(c, resolve.ImportSpec{Lang: "py", Imp: m}, "py"); ok {
			return lbl.Rel(c.RepoName, pkg).String(), true
		}
	}
	return "", false
}

func parentModule(m string) string {
	if i := strings.LastIndex(m, "."); i >= 0 {
		return m[:i]
	}
	return ""
}

// importOverrides are the first-party imports of a file that a `# gazelle:resolve py`
// directive points elsewhere.
type importOverrides struct {
	labels  map[pyscan.Kind][]string
	dropped map[string]bool
}

// overriddenImports applies the resolve directives to the resolved imports of a file. A
// target is dropped only when every import that reached it was overridden.
func overriddenImports(c *config.Config, pkg string, resolved []graph.ResolvedImport) importOverrides {
	ov := importOverrides{labels: map[pyscan.Kind][]string{}, dropped: map[string]bool{}}
	kept := map[string]bool{}
	for _, imp := range resolved {
		lbl, ok := "", false
		if imp.Module != "" {
			lbl, ok = resolveOverride(c, pkg, imp.Module)
		}
		if !ok {
			kept[imp.Target] = true
			continue
		}
		ov.labels[imp.Kind] = append(ov.labels[imp.Kind], lbl)
		ov.dropped[imp.Target] = true
	}
	for target := range kept {
		delete(ov.dropped, target)
	}
	return ov
}

func (ov importOverrides) without(entries []string) []string {
	if len(ov.dropped) == 0 {
		return entries
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !ov.dropped[e] {
			out = append(out, e)
		}
	}
	return out
}

func (l *rulesPy) moduleLabel(module string) (string, bool) {
	for m := module; m != ""; {
		if lbl, ok := l.modules[m]; ok {
			return lbl, true
		}
		i := strings.LastIndex(m, ".")
		if i < 0 {
			break
		}
		m = m[:i]
	}
	return "", false
}

func importsFor(pkg string, roots []string) []string {
	var out []string
	for _, root := range roots {
		rootDir := root
		if root == "." {
			rootDir = ""
		}
		if rootDir != "" && pkg != rootDir && !strings.HasPrefix(pkg, rootDir+"/") {
			continue
		}
		rel, err := filepath.Rel(filepath.FromSlash("/"+pkg), filepath.FromSlash("/"+rootDir))
		if err != nil {
			continue
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

// UnmappedModules returns the third-party modules no label was found for, sorted.
func (l *rulesPy) UnmappedModules() []string {
	l.unmappedM.Lock()
	defer l.unmappedM.Unlock()
	out := make([]string, 0, len(l.unmapped))
	for m := range l.unmapped {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}
