package chat

import (
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// coreDirs are the packages that make up the generic core (relative to this
// package directory).
var coreDirs = []string{".", "../push"}

func coreFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, d := range coreDirs {
		err := filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() {
				if p != d && (strings.HasSuffix(p, "testdata") || strings.HasSuffix(filepath.ToSlash(p), "/ui")) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) == 0 {
		t.Fatal("no core files found")
	}
	return files
}

func TestChatCoreHasNoParentalImports(t *testing.T) {
	forbidden := []string{"auth", "devices", "tunnel", "app", "family", "web"}
	fset := token.NewFileSet()
	for _, f := range coreFiles(t) {
		af, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range af.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if !strings.Contains(path, "/internal/") {
				continue
			}
			last := path[strings.LastIndex(path, "/")+1:]
			for _, bad := range forbidden {
				if last == bad {
					t.Errorf("%s imports %s", f, path)
				}
			}
		}
	}
}

// words splits an identifier or string into lower-case words: on every
// non-alphanumeric character and at lower→upper camel-case boundaries.
func words(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if unicode.IsUpper(r) && i > 0 && unicode.IsLower(rs[i-1]) {
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

func TestChatCoreNamesNoParentalConcepts(t *testing.T) {
	banned := map[string]bool{"sid": true, "child": true, "children": true, "grace": true, "turn": true, "queue": true, "pc": true}
	for _, f := range coreFiles(t) {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		file := fset.AddFile(f, -1, len(src))
		var sc scanner.Scanner
		sc.Init(file, src, nil, 0) // mode 0: comments are skipped
		for {
			pos, tok, lit := sc.Scan()
			if tok == token.EOF {
				break
			}
			if tok != token.IDENT && tok != token.STRING {
				continue
			}
			text := lit
			if tok == token.STRING {
				if u, err := strconv.Unquote(lit); err == nil {
					text = u
				}
			}
			if strings.Contains(strings.ToLower(text), "pc_id") {
				t.Errorf("%s:%d names pc_id: %s", f, fset.Position(pos).Line, lit)
			}
			for _, w := range words(text) {
				if banned[w] {
					t.Errorf("%s:%d names the parental concept %q in %s", f, fset.Position(pos).Line, w, lit)
				}
			}
		}
	}
}
