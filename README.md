# gazelle_rules_py

A [Bazel Gazelle](https://github.com/bazel-contrib/bazel-gazelle) language extension for [aspect-build/rules_py](https://github.com/aspect-build/rules_py).

`gazelle_rules_py` scans a repository's Python source files without invoking a Python interpreter or CGo and generates one `py_library` or `py_pytest_test` target per `.py` file. It targets brownfield Python repositories where top-level cycles, deferred imports, `TYPE_CHECKING` imports, string-based module references, `mock.patch` targets, `pytest_plugins`, and `__file__`-relative data files are common.

## How it works

1. **Import classification (`pyscan`)**: scans logical Python lines and classifies each import as:
   - `TopLevel`: runs at import time (becomes `deps`).
   - `Deferred`: runs inside a function or method body (becomes `lazy_deps`).
   - `TypeOnly`: inside `if TYPE_CHECKING:` or `if typing.TYPE_CHECKING:` (excluded from runtime `deps` and `lazy_deps`).
   - `StringRef`: dotted module names in `patch(...)` calls anywhere in the repo, or in string literals under directories listed in `# gazelle:rules_py_string_refs`.
   - `pytest_plugins`: top-level module lists treated as eager imports.
2. **Cycle handling (`graph`)**:
   - Back edges in the top-level import graph are demoted to lazy edges so `deps` stays acyclic without merging files into coarse targets.
   - Strongly connected components of the combined eager and lazy graph become bundle `py_library` targets in the configured bundles package (default `bazel/lazy_bundles`). Because `rules_py` materializes `lazy_deps` one hop deep, `lazy_deps` references those bundles rather than repeating large closures on every library.
3. **Data files**: detects file paths opened relative to `__file__` (or repo-relative paths). Same-package files go into `data`; files owned by another Bazel package are exported via a `filegroup(name = "py_data")` in that package and referenced from `data`.
4. **Tests (`py_pytest_test`)**: files named `test_*.py` or `*_test.py` that are not imported by another file become `py_pytest_test` targets. Their `deps` include eager deps, lazy deps, ancestor `__init__.py` libraries, ancestor `conftest.py` libraries, and `pytest` (when mapped in `rules_py_modules`).

## Setup

### 1. `MODULE.bazel`

`gazelle_rules_py` is not in BCR yet, and `rules_py` currently pins open PR [aspect-build/rules_py#1725](https://github.com/aspect-build/rules_py/pull/1725) from the lazy-deps stack until the `rules_py` release ([aspect-build/rules_py#1733](https://github.com/aspect-build/rules_py/issues/1733)). Until both are published, pin them with `git_override` (matching `examples/brownfield/MODULE.bazel`):

```starlark
bazel_dep(name = "gazelle", version = "0.55.0")
bazel_dep(name = "gazelle_rules_py", version = "0.1.0")
bazel_dep(name = "rules_py", version = "0.0.0")

git_override(
    module_name = "gazelle_rules_py",
    commit = "8541f009d2863d832e9bcb3b5fc0a00290e1248b",
    remote = "https://github.com/rules-py/gazelle_rules_py.git",
)

git_override(
    module_name = "rules_py",
    commit = "e8231729abd9700f154338b2874839a78b3eca64",
    remote = "https://github.com/aspect-build/rules_py.git",
)
```

Configure `rules_py` (including a Python toolchain and a `pypi` hub) and enable dormant `lazy_deps` in `.bazelrc`:

```text
common --experimental_dormant_deps
common --@rules_py//py:enable_lazy_deps
```

### 2. Root `BUILD.bazel`

```starlark
load("@gazelle//:def.bzl", "gazelle", "gazelle_binary")

# gazelle:rules_py_roots .
# gazelle:rules_py_bundles bazel/lazy_bundles
# gazelle:rules_py_modules bazel/modules.json
# gazelle:rules_py_string_refs settings

gazelle_binary(
    name = "gazelle_bin",
    languages = ["@gazelle_rules_py"],
)

gazelle(
    name = "gazelle",
    gazelle = ":gazelle_bin",
)
```

Create an empty `BUILD.bazel` in the bundles package (`bazel/lazy_bundles/BUILD.bazel`) so Gazelle visits it and generates cycle bundle targets.

### 3. Third-party module map (`bazel/modules.json`)

Map top-level or dotted third-party module names to their Bazel labels:

```json
{
  "pytest": "@pypi//pytest",
  "yaml": "@pypi//pyyaml"
}
```

If you already generate a `gazelle_python.yaml` with rules_python's `modules_mapping`, point `rules_py_modules` at it instead. A `.yaml` or `.yml` file is read as that manifest: each module maps to `@<pip_repository.name>//<distribution>`, with the distribution normalized like the rules_python Gazelle plugin does by default (`snake_case`: lowercase, each run of `-`, `_` and `.` as one `_`).

```yaml
manifest:
  modules_mapping:
    yaml: pyyaml
  pip_repository:
    name: pypi
```

### 4. Run Gazelle

```bash
bazel run //:gazelle
bazel run //:gazelle -- -mode=diff
```

## Directives

Configure directives in the root `BUILD.bazel`. All `rules_py_*` directives except `rules_py_extension`, `rules_py_generate_tests` and `rules_py_package_library` configure the whole analysis and are an error in any other `BUILD` file.

| Directive | Default | Description |
| --- | --- | --- |
| `# gazelle:rules_py_roots <dirs>` | `.` | Comma-separated first-party import roots relative to the repository root, in `sys.path` order. A file resolves absolute imports against the longest root that contains it first, then the others in this order; relative imports climb from its directory below that root, whatever the file is named. |
| `# gazelle:rules_py_shared_roots <dirs>` | (none) | Comma-separated roots, each listed in `rules_py_roots`, that every file may import from. When set, a file resolves imports only against the roots that contain it (`.` and parent roots included) and these, never against a sibling root, so one service cannot pick up another service's module of the same name. |
| `# gazelle:rules_py_skip <dirs>` | (none) | Comma-separated directories or directory names to exclude from scanning. |
| `# gazelle:rules_py_bundles <pkg>` | `bazel/lazy_bundles` | Bazel package where cycle bundle `py_library` targets are generated. |
| `# gazelle:rules_py_modules <file>` | (none) | Repository-relative path to the third-party module map: a JSON file of module names to Bazel labels, or a rules_python `gazelle_python.yaml` (`.yaml`/`.yml`). |
| `# gazelle:rules_py_string_refs <dirs>` | (none) | Comma-separated directories whose dotted string literals are resolved as lazy module references (for settings modules). `patch(...)` targets are resolved everywhere. |
| `# gazelle:rules_py_emit_type_deps <bool>` | `false` | When `true`, emits `type_deps` on `py_library` targets for `TYPE_CHECKING` imports (enabled in `examples/brownfield`). `TYPE_CHECKING` imports are always excluded from `deps` and `lazy_deps`. |
| `# gazelle:rules_py_extension <enabled\|disabled>` | `enabled` | Turns the plugin off for a directory and the ones below it, in any `BUILD.bazel` or `BUILD`; a directory below can enable it again. Python files of a disabled directory are not scanned and its rules are left as they are, so an area can be adopted later. Imports into it resolve through `# gazelle:resolve py` or `rules_py_modules`, or are reported as unmapped. |
| `# gazelle:rules_py_generate_tests <bool>` | `true` | In any `BUILD.bazel` or `BUILD`, for that directory and the ones below it. With `false`, `test_*.py` and `*_test.py` are emitted as `py_library` instead of `py_pytest_test`, for packages whose tests run from a hand-written target. A hand-written `py_test` or `py_pytest_test` there is left as it is, unless a `py_pytest_test` is named after a test file (`test_foo` for `test_foo.py`), which is taken as generated and removed. As a `py_library`, a test file no longer gets `pytest`, the ancestor `conftest.py` and `__init__.py` libraries, or its lazy deps in `deps`: the hand-written target has to bring them. |
| `# gazelle:rules_py_package_library <bool>` | `false` | In any `BUILD.bazel` or `BUILD`, for that directory and the ones below it. With `true`, each directory with Python files other than tests and `conftest.py` (the root excepted) also gets `py_library(name = "<dir>")` whose `deps` are the libraries of its own files, leaving out `test_*.py`, `*_test.py` and `conftest.py`; subdirectories have their own. A file named `<dir>.py` then gets the library `<dir>_lib`, everywhere it is referenced. Gazelle fails, naming both, when another target of the directory would take a name the package library needs: `<dir>_lib.py` next to `<dir>.py`, a file whose library becomes `<dir>` because it is the main of a hand-written `py_binary`, the `py_data` filegroup, or a hand-written rule of another kind named `<dir>` (such as a `py_binary`). |
| `# gazelle:resolve py <module> <label>` | (none) | Standard Gazelle override, honored in the `BUILD.bazel` where it appears and below. When a file imports `<module>` or a submodule of it, the dep is `<label>`, ahead of the first-party graph and the third-party map. The label goes where the import would: `deps`, `lazy_deps` for a deferred import, `type_deps` for a `TYPE_CHECKING` one. The import graph, cycles and bundles stay the same: only the emitted label changes, so a bundle the overridden module belongs to, and the `lazy_deps` reached through it, are kept. Relative imports are never overridden. |

## CLI tools

- `//cmd/gazelle`: standalone Gazelle binary configured with only `gazelle_rules_py`.
- `//cmd/analyze`: inspects a repository's Python import graph and prints cycle, bundle, and `lazy_deps` size statistics.

```bash
bazel run //cmd/analyze -- --roots=. --skip=third_party --string-refs=settings /path/to/repo
```

## Example

`examples/brownfield` is a standalone Bazel module demonstrating:

- `TYPE_CHECKING` import cycle emitted as `type_deps` (`# gazelle:rules_py_emit_type_deps true`)
- Deferred import cycle resolved via a bundle in `bazel/lazy_bundles`
- `mock.patch` targeting a module without a direct import
- Dotted string module references in `settings/`
- Same-package and cross-package `__file__` data (`py_data` filegroup)
- Ancestor `__init__.py` dependencies on tests
- `pytest_plugins` loaded via `conftest.py`
- A package with `# gazelle:rules_py_generate_tests false` whose test runs from a hand-written `py_test`
- Package libraries (`py_library` named after the directory) with `# gazelle:rules_py_package_library true`
- A `# gazelle:resolve py` pointing an import at a hand-written target in an area turned off with `# gazelle:rules_py_extension disabled`
- Third-party labels from a rules_python `gazelle_python.yaml`
- Two service roots kept apart by `rules_py_shared_roots`, with a shared `libs` root

```bash
cd examples/brownfield
bazel run //:gazelle -- -mode=diff
bazel test //...
```

## Development

```bash
go test ./...
bazel test //...
```

## License

Apache-2.0. See [LICENSE](LICENSE).
