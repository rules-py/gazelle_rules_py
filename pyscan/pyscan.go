// Package pyscan finds the imports of a Python file and classifies each one by where it runs:
// at import time, deferred inside a function, or only under `if TYPE_CHECKING:`.
//
// It works on logical lines and indentation instead of a full parse, so it does not need a
// Python interpreter or CGo, and it tolerates syntax a given Python version would reject.
package pyscan

import (
	"bytes"
	"regexp"
	"strings"
)

// Kind is where an import statement runs.
type Kind int

const (
	// TopLevel imports run when the module is imported.
	TopLevel Kind = iota
	// Deferred imports run when the function that contains them is called.
	Deferred
	// TypeOnly imports are under `if TYPE_CHECKING:` and never run.
	TypeOnly
	// StringRef is a dotted name in a string literal that code may import at run time, such as
	// a `patch(...)` target, a Jinja extension or a Django setting. Resolvers keep it only when
	// a prefix names a first-party module.
	StringRef
)

func (k Kind) String() string {
	switch k {
	case Deferred:
		return "lazy"
	case TypeOnly:
		return "typing"
	case StringRef:
		return "string"
	default:
		return "top"
	}
}

// Import is one imported name. `import a.b, c` yields two Imports with an empty Name;
// `from .a import b, c` yields two Imports with Module "a", Level 1 and Names "b" and "c".
type Import struct {
	Kind   Kind
	Module string
	Name   string
	Level  int
	// Patched marks a StringRef that is the target of a `patch(...)` call. Resolvers keep other
	// StringRefs only in the directories configured to name modules in strings.
	Patched bool
}

type logicalLine struct {
	indent int
	code   string
}

var (
	defHeader      = regexp.MustCompile(`^(async\s+)?def\s`)
	typeCheckingIf = regexp.MustCompile(`^if\s+(\w+\.)*TYPE_CHECKING\s*:`)
	pytestPlugins  = regexp.MustCompile(`^pytest_plugins\s*=`)
	dottedString   = regexp.MustCompile(`"([A-Za-z_][\w.]*)"`)
	patchTarget    = regexp.MustCompile(`(?:^|[^\w.])(?:\w+\.)*patch\s*\(\s*"([A-Za-z_][\w.]*)"`)
	compoundHeader = regexp.MustCompile(`^(if|elif|else|for|while|try|except|finally|with|class|def|async|match|case)\b`)
)

// Scan returns the imports of the Python source in src, in source order.
func Scan(src []byte) []Import {
	type block struct {
		indent int
		kind   Kind
	}
	var stack []block
	var imports []Import
	for _, line := range logicalLines(string(src)) {
		for len(stack) > 0 && stack[len(stack)-1].indent >= line.indent {
			stack = stack[:len(stack)-1]
		}
		kind := TopLevel
		for _, b := range stack {
			if b.kind > kind {
				kind = b.kind
			}
		}
		for _, stmt := range strings.Split(line.code, ";") {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			if len(stack) == 0 && pytestPlugins.MatchString(stmt) {
				for _, m := range dottedString.FindAllStringSubmatch(stmt, -1) {
					imports = append(imports, Import{Kind: TopLevel, Module: m[1]})
				}
				continue
			}
			for _, m := range patchTarget.FindAllStringSubmatch(stmt, -1) {
				if isDotted(m[1]) {
					imports = append(imports, Import{Kind: StringRef, Module: m[1], Patched: true})
				}
			}
			if !patchTarget.MatchString(stmt) {
				for _, m := range dottedString.FindAllStringSubmatch(stmt, -1) {
					if !strings.HasSuffix(m[1], ".") && !strings.Contains(m[1], "..") {
						imports = append(imports, Import{Kind: StringRef, Module: m[1]})
					}
				}
			}
			header, body, isCompound := splitCompound(stmt)
			if !isCompound {
				imports = append(imports, parseImport(stmt, kind)...)
				continue
			}
			inner := kind
			switch {
			case typeCheckingIf.MatchString(header):
				inner = TypeOnly
			case defHeader.MatchString(header) && kind == TopLevel:
				inner = Deferred
			}
			if body != "" {
				imports = append(imports, parseImport(body, inner)...)
			} else {
				stack = append(stack, block{indent: line.indent, kind: inner})
			}
			break
		}
	}
	return imports
}

func splitCompound(stmt string) (header, body string, ok bool) {
	if !compoundHeader.MatchString(stmt) {
		return "", "", false
	}
	depth := 0
	for i, r := range stmt {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 && !strings.HasPrefix(stmt[i:], ":=") {
				return stmt[:i+1], strings.TrimSpace(stmt[i+1:]), true
			}
		}
	}
	return "", "", false
}

func parseImport(stmt string, kind Kind) []Import {
	fields := strings.Fields(stmt)
	if len(fields) < 2 {
		return nil
	}
	switch fields[0] {
	case "import":
		var out []Import
		for _, part := range strings.Split(strings.TrimPrefix(stmt, "import"), ",") {
			if name := firstWord(part); name != "" {
				out = append(out, Import{Kind: kind, Module: name})
			}
		}
		return out
	case "from":
		rest := strings.TrimSpace(strings.TrimPrefix(stmt, "from"))
		i := strings.Index(rest, " import")
		if i < 0 {
			return nil
		}
		module := strings.TrimSpace(rest[:i])
		level := len(module) - len(strings.TrimLeft(module, "."))
		module = strings.TrimLeft(module, ".")
		names := strings.Trim(strings.TrimSpace(rest[i+len(" import"):]), "()")
		var out []Import
		for _, part := range strings.Split(names, ",") {
			if name := firstWord(part); name != "" {
				out = append(out, Import{Kind: kind, Module: module, Name: name, Level: level})
			}
		}
		return out
	}
	return nil
}

func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func logicalLines(src string) []logicalLine {
	var lines []logicalLine
	var code strings.Builder
	depth, indent := 0, 0
	atLineStart := true
	flush := func() {
		if text := strings.TrimSpace(code.String()); text != "" {
			lines = append(lines, logicalLine{indent: indent, code: text})
		}
		code.Reset()
	}
	for i := 0; i < len(src); {
		c := src[i]
		if atLineStart && depth == 0 {
			col, j := 0, i
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				if src[j] == '\t' {
					col += 8 - col%8
				} else {
					col++
				}
				j++
			}
			indent, i, atLineStart = col, j, false
			continue
		}
		atLineStart = false
		switch {
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '\\' && i+1 < len(src) && src[i+1] == '\n':
			code.WriteByte(' ')
			i += 2
		case c == '\\' && i+2 < len(src) && src[i+1] == '\r' && src[i+2] == '\n':
			code.WriteByte(' ')
			i += 3
		case c == '\r':
			i++
		case c == '\n':
			i++
			if depth == 0 {
				flush()
				atLineStart = true
			} else {
				code.WriteByte(' ')
			}
		case c == '\'' || c == '"':
			end := skipString(src, i)
			code.WriteString(keptString(src[i:end]))
			i = end
		case (c == 'r' || c == 'b' || c == 'f' || c == 'u' || c == 'R' || c == 'B' || c == 'F' || c == 'U') && isStringPrefix(src, i):
			for src[i] != '\'' && src[i] != '"' {
				i++
			}
			i = skipString(src, i)
			code.WriteString(`""`)
		default:
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				if depth > 0 {
					depth--
				}
			}
			code.WriteByte(c)
			i++
		}
	}
	flush()
	return lines
}

func keptString(lit string) string {
	if len(lit) >= 2 && (lit[0] == '\'' || lit[0] == '"') && lit[len(lit)-1] == lit[0] && !strings.HasPrefix(lit, lit[:1]+lit[:1]+lit[:1]) {
		if inner := lit[1 : len(lit)-1]; dottedName.MatchString(inner) {
			return `"` + inner + `"`
		}
	}
	return `""`
}

var dottedName = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)

func isDotted(name string) bool {
	return strings.Contains(name, ".") && !strings.HasSuffix(name, ".") && !strings.Contains(name, "..")
}

func isStringPrefix(src string, i int) bool {
	if i > 0 {
		p := src[i-1]
		if p == '_' || p == '.' || (p >= '0' && p <= '9') || (p >= 'a' && p <= 'z') || (p >= 'A' && p <= 'Z') {
			return false
		}
	}
	j := i
	for j < len(src) && j < i+2 && strings.IndexByte("rbfuRBFU", src[j]) >= 0 {
		j++
	}
	return j < len(src) && (src[j] == '\'' || src[j] == '"')
}

func skipString(src string, i int) int {
	q := src[i]
	if i+2 < len(src) && src[i+1] == q && src[i+2] == q {
		end := strings.Index(src[i+3:], strings.Repeat(string(q), 3))
		for end >= 0 && isEscaped(src, i+3+end) {
			next := strings.Index(src[i+3+end+1:], strings.Repeat(string(q), 3))
			if next < 0 {
				end = -1
				break
			}
			end += next + 1
		}
		if end < 0 {
			return len(src)
		}
		return i + 3 + end + 3
	}
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case q:
			return j + 1
		case '\n':
			return j
		}
	}
	return len(src)
}

func isEscaped(src string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && src[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

var dataLiteral = regexp.MustCompile(`["']([\w.\-/]+\.(?:json|ya?ml|txt|dat|csv|tsv|cfg|ini|xml|html|j2|jinja2?|md|sql|pem|crt|tmpl|toml))["']`)

var rootLiteral = regexp.MustCompile(`["']((?:[\w\-]+/)+[\w\-][\w.\-]*\.[A-Za-z0-9]{2,5})["']`)

// DataRefs returns the file paths in string literals of a file. A path relative to the file
// comes from a file that locates files through `__file__`, such as
// `os.path.join(os.path.dirname(__file__), 'control.json')`. A path relative to the repo root
// is returned with a leading "//". Callers keep the ones that name an existing file.
func DataRefs(src []byte) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if bytes.Contains(src, []byte("__file__")) {
		for _, m := range dataLiteral.FindAllSubmatch(src, -1) {
			add(string(m[1]))
		}
	}
	for _, m := range rootLiteral.FindAllSubmatch(src, -1) {
		add("//" + string(m[1]))
	}
	return out
}
