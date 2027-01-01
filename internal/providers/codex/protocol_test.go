package codex

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTheRequestsAreTheOnesTheCodeMakes(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	method := regexp.MustCompile(`^[a-zA-Z]+(/[a-zA-Z]+)+$`)
	// These two are put together from what the person asked for.
	made := map[string]bool{"plugin/install": true, "plugin/uninstall": true}
	add := func(e ast.Expr) {
		if word, ok := e.(*ast.BasicLit); ok && word.Kind == token.STRING {
			if name, _ := strconv.Unquote(word.Value); method.MatchString(name) {
				made[name] = true
			}
		}
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				to := ""
				switch f := n.Fun.(type) {
				case *ast.SelectorExpr:
					to = f.Sel.Name
				case *ast.Ident:
					to = f.Name
				}
				if slices.Contains([]string{"call", "lookup", "ask", "asked"}, to) {
					for _, arg := range n.Args {
						add(arg)
					}
				}
			case *ast.AssignStmt:
				for i, left := range n.Lhs {
					if to, ok := left.(*ast.Ident); ok && to.Name == "method" && i < len(n.Rhs) {
						add(n.Rhs[i])
					}
				}
			}
			return true
		})
	}
	for name := range made {
		if !slices.Contains(requests, name) {
			t.Errorf("Relay asks for %s, which is not in requests", name)
		}
	}
	for _, name := range requests {
		if !made[name] {
			t.Errorf("Relay does not ask for %s any more", name)
		}
	}
}

func TestAProtocolWithoutARequestIsNoticed(t *testing.T) {
	entry := func(name string) string { return `{"properties":{"method":{"enum":["` + name + `"]}}}` }
	var all []string
	for _, name := range requests[1:] {
		all = append(all, entry(name))
	}
	if got := missing([]byte(`{"oneOf":[` + strings.Join(all, ",") + `]}`)); !slices.Equal(got, requests[:1]) {
		t.Errorf("missing = %q", got)
	}
	for _, odd := range []string{"", "[]", `{"oneOf":[]}`} {
		if got := missing([]byte(odd)); got != nil {
			t.Errorf("a protocol that cannot be read lacks %q", got)
		}
	}
}

func TestTheInstalledCodexTakesWhatRelayAsks(t *testing.T) {
	path := os.Getenv("RELAY_PROOF_CODEX")
	if path == "" {
		t.Skip("set RELAY_PROOF_CODEX to the installed codex to compare its protocol")
	}
	c := &Chat{Launch: Launch{Executable: path}}
	if problem := c.check(); problem != "" {
		t.Error(problem)
	}
}
