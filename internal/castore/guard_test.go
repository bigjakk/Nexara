package castore

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// clientsWithoutRoots names the functions that may build a tls.Config, http.Transport or
// http.Client which does not name the imported CAs, and why.
var clientsWithoutRoots = map[string]string{
	"handlers.tlsLeaf":       "reads whatever certificate is served and judges it against Roots itself",
	"nuttest.EnableTLS":      "a test's server",
	"castoretest.Server":     "a test's server",
	"castore.current":        "sets RootCAs on the copy it makes",
	"netguard.NewHTTPClient": "wraps its transport in NewTransport",
	"main.runHealthcheck":    "plain HTTP to this container's own port",
}

// TestGuard_EveryTLSClientTrustsTheImportedCAs: a client that forgets them works against every
// public service and fails for the operator whose server has a private CA's certificate, so
// nothing else would tell. A tls.Config must set RootCAs, an http.Transport and a websocket.Dialer a
// TLSClientConfig, an http.Client a Transport; Go's ready-made clients are refused.
func TestGuard_EveryTLSClientTrustsTheImportedCAs(t *testing.T) {
	t.Parallel()
	needs := map[string]string{"tls.Config": "RootCAs", "http.Transport": "TLSClientConfig", "http.Client": "Transport",
		"websocket.Dialer": "TLSClientConfig"}
	readyMade := map[string]bool{"http.DefaultClient": true, "http.DefaultTransport": true, "http.Get": true,
		"http.Head": true, "http.Post": true, "http.PostForm": true}
	used, seen := map[string]bool{}, 0
	check := func(path string) {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		name := func(e ast.Expr) string {
			if sel, ok := e.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok {
					return pkg.Name + "." + sel.Sel.Name
				}
			}
			return ""
		}
		for _, decl := range file.Decls {
			where := file.Name.Name
			if fn, ok := decl.(*ast.FuncDecl); ok {
				where += "." + fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				problem := ""
				switch n := n.(type) {
				case *ast.SelectorExpr:
					if readyMade[name(n)] {
						problem = "uses " + name(n)
					}
				case *ast.CallExpr:
					if name(n.Fun) == "castore.NewTransport" {
						return false // its argument needs none of its own
					}
				case *ast.CompositeLit:
					field, ok := needs[name(n.Type)]
					if !ok {
						return true
					}
					seen++
					problem = "builds a " + name(n.Type) + " without " + field
					for _, elt := range n.Elts {
						if kv, ok := elt.(*ast.KeyValueExpr); ok {
							if key, ok := kv.Key.(*ast.Ident); ok && key.Name == field {
								problem = ""
							}
						}
					}
				}
				if problem != "" {
					if _, exempt := clientsWithoutRoots[where]; exempt {
						used[where] = true
					} else {
						t.Errorf("%s: %s %s; set it from castore (see its package comment)", fset.Position(n.Pos()), where, problem)
					}
				}
				return true
			})
		}
	}
	for _, root := range []string{"../../internal", "../../cmd", "../../pkg"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				check(path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 15 {
		t.Errorf("saw %d constructions: the guard no longer sees the clients it is for", seen)
	}
	for where := range clientsWithoutRoots {
		if !used[where] {
			t.Errorf("%s needs no exemption; remove it", where)
		}
	}
}
