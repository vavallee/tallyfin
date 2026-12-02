package store_test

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

	"github.com/vavallee/tallyfin/internal/testdb"
)

// urlColumns is every column holding a URL. A new one fails the test below
// until it is listed, and from then on its writers are checked.
var urlColumns = []string{"server.deep_link_url", "upstream.base_url"}

// unvalidatedWrites returns the functions in src that write a URL column but
// take no netpolicy.URL, the type only netpolicy.ParseURL can build.
func unvalidatedWrites(t *testing.T, filename string, src any) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filename, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, decl := range file.Decls {
		fn, isFunc := decl.(*ast.FuncDecl)
		if isFunc && writesURLColumn(fn) && !takesValidatedURL(fn) {
			found = append(found, fn.Name.Name)
		}
	}
	return found
}

func writesURLColumn(fn *ast.FuncDecl) bool {
	writes := false
	ast.Inspect(fn, func(n ast.Node) bool {
		lit, isLit := n.(*ast.BasicLit)
		if !isLit || lit.Kind != token.STRING {
			return true
		}
		sql, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		for _, column := range urlColumns {
			table, name, _ := strings.Cut(column, ".")
			statement := regexp.MustCompile(`(?is)\b(insert\s+into|update)\s+` + table + `\b.*\b` + name + `\b`)
			writes = writes || statement.MatchString(sql)
		}
		return true
	})
	return writes
}

func takesValidatedURL(fn *ast.FuncDecl) bool {
	for _, param := range fn.Type.Params.List {
		if sel, ok := param.Type.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "netpolicy" && sel.Sel.Name == "URL" {
				return true
			}
		}
	}
	return false
}

func TestValidator_SameFunctionOnEveryWritePath(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name) //nolint:gosec // G304: this package's own sources
		if err != nil {
			t.Fatal(err)
		}
		if found := unvalidatedWrites(t, name, src); len(found) > 0 {
			t.Errorf("%s: %v write a URL column without taking a netpolicy.URL", name, found)
		}
	}
}

func TestValidator_URLColumnsAreAllListed(t *testing.T) {
	rows, err := testdb.New(t).Query(t.Context(), `select table_name || '.' || column_name
		from information_schema.columns
		where table_schema = current_schema() and column_name like '%url%' order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, column)
	}

	if !slices.Equal(columns, urlColumns) {
		t.Errorf("URL columns in the schema = %v, listed %v", columns, urlColumns)
	}
}

// The check itself, on code that breaks the rule and code that keeps it.
func TestValidator_CheckDetectsAViolation(t *testing.T) {
	src := "package x\n" +
		"func bad(raw string) { exec(`insert into upstream (kind, base_url) values ($1, $2)`, raw) }\n" +
		"func alsoBad(raw string) { exec(\"update server\\n set deep_link_url = $1\", raw) }\n" +
		"func good(u netpolicy.URL) { exec(`update upstream set base_url = $1`, u.String()) }\n" +
		"func reads() { exec(`select base_url from upstream`) }\n"

	if got := unvalidatedWrites(t, "x.go", src); !slices.Equal(got, []string{"bad", "alsoBad"}) {
		t.Errorf("found %v", got)
	}
}
