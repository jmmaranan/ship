package ship_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type typeBudgetKey struct {
	pkg  string
	name string
}

// TestArchitectureStructAndMethodBudgets enforces concrete struct field and
// receiver method ceilings across all production packages using stdlib go/ast.
func TestArchitectureStructAndMethodBudgets(t *testing.T) {
	t.Parallel()

	structs, aliases, structFields, rawMethods := scanBudgets(t)
	typeMethods := resolveBudgets(structs, aliases, structFields, rawMethods)

	checkStructFieldBudgets(t, structFields)
	checkMethodCountBudgets(t, typeMethods)
	logTopTypeBudgets(t, structFields, typeMethods)
}

func resolveBudgets(
	structs map[typeBudgetKey]*ast.StructType,
	aliases map[typeBudgetKey]string,
	structFields, rawMethods map[typeBudgetKey]int,
) map[typeBudgetKey]int {
	for key, st := range structs {
		structFields[key] = max(structFields[key], countStructFields(st, key.pkg, structs, map[string]bool{key.name: true}))
	}
	typeMethods := make(map[typeBudgetKey]int, len(rawMethods))
	for key, n := range rawMethods {
		for hops := 0; aliases[key] != "" && hops < 10; hops++ {
			key.name = aliases[key]
		}
		typeMethods[key] += n
	}
	return typeMethods
}

func scanBudgets(t *testing.T) (
	structs map[typeBudgetKey]*ast.StructType,
	aliases map[typeBudgetKey]string,
	structFields, rawMethods map[typeBudgetKey]int,
) {
	t.Helper()
	structs = make(map[typeBudgetKey]*ast.StructType)
	aliases = make(map[typeBudgetKey]string)
	structFields = make(map[typeBudgetKey]int)
	rawMethods = make(map[typeBudgetKey]int)

	fset := token.NewFileSet()
	var parsed []struct {
		pkg  string
		file *ast.File
	}
	err := filepath.WalkDir(".", func(path string, ent fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ent.IsDir() {
			return skipDir(path, ent.Name())
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		pkgName := filepath.ToSlash(filepath.Dir(path))
		if pkgName == "." {
			pkgName = "ship"
		}
		parsed = append(parsed, struct {
			pkg  string
			file *ast.File
		}{pkg: pkgName, file: file})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range parsed {
		collectFileTypes(parsed[i].file, parsed[i].pkg, structs, aliases)
	}
	for i := range parsed {
		collectFileMethodsAndAnonStructs(parsed[i].file, parsed[i].pkg, structs, aliases, structFields, rawMethods)
	}
	return structs, aliases, structFields, rawMethods
}

func skipDir(path, name string) error {
	if path != "." && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor" || name == "bin") {
		return filepath.SkipDir
	}
	return nil
}

func collectFileTypes(
	file *ast.File,
	pkgName string,
	structs map[typeBudgetKey]*ast.StructType,
	aliases map[typeBudgetKey]string,
) {
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range d.Specs {
			ts, isType := spec.(*ast.TypeSpec)
			if !isType {
				continue
			}
			key := typeBudgetKey{pkg: pkgName, name: ts.Name.Name}
			switch u := ast.Unparen(ts.Type).(type) {
			case *ast.StructType:
				structs[key] = u
			case *ast.Ident:
				if ts.Assign.IsValid() {
					aliases[key] = u.Name
				}
			}
		}
	}
}

func collectFileMethodsAndAnonStructs(
	file *ast.File,
	pkgName string,
	structs map[typeBudgetKey]*ast.StructType,
	aliases map[typeBudgetKey]string,
	structFields, typeMethods map[typeBudgetKey]int,
) {
	named := make(map[*ast.StructType]bool, len(structs))
	for k, st := range structs {
		if k.pkg == pkgName {
			named[st] = true
		}
	}
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok {
			if name := methodOwner(d, pkgName, aliases); name != "" {
				typeMethods[typeBudgetKey{pkg: pkgName, name: name}]++
			}
		}
	}
	// Anonymous and function-local structs get the same ceiling as named ones.
	ast.Inspect(file, func(n ast.Node) bool {
		if st, ok := n.(*ast.StructType); ok && !named[st] {
			key := typeBudgetKey{pkg: pkgName, name: "(anonymous struct)"}
			structFields[key] = max(structFields[key], countStructFields(st, pkgName, structs, map[string]bool{}))
		}
		return true
	})
}

// methodOwner names the type a function counts against: its receiver, or App
// for a plain function that takes App / *App (including type aliases).
func methodOwner(d *ast.FuncDecl, pkgName string, aliases map[typeBudgetKey]string) string {
	if d.Recv != nil && len(d.Recv.List) > 0 {
		return baseTypeName(d.Recv.List[0].Type)
	}
	if takesApp(d.Type, pkgName, aliases) {
		return "App"
	}
	return ""
}

func takesApp(ft *ast.FuncType, pkgName string, aliases map[typeBudgetKey]string) bool {
	if ft == nil || ft.Params == nil {
		return false
	}
	for _, p := range ft.Params.List {
		name := baseTypeName(p.Type)
		key := typeBudgetKey{pkg: pkgName, name: name}
		for hops := 0; aliases[key] != "" && hops < 10; hops++ {
			key.name = aliases[key]
		}
		if key.name == "App" {
			return true
		}
	}
	return false
}

// countStructFields counts names, and adds the fields of nested anonymous
// structs and of structs embedded from the same package.
func countStructFields(
	st *ast.StructType,
	pkg string,
	structs map[typeBudgetKey]*ast.StructType,
	seen map[string]bool,
) int {
	if st == nil || st.Fields == nil {
		return 0
	}
	total := 0
	for _, f := range st.Fields.List {
		total += max(1, len(f.Names))
		if inner, ok := ast.Unparen(f.Type).(*ast.StructType); ok {
			total += countStructFields(inner, pkg, structs, seen)
			continue
		}
		name := baseTypeName(f.Type)
		if emb := structs[typeBudgetKey{pkg: pkg, name: name}]; len(f.Names) == 0 && emb != nil && !seen[name] {
			seen[name] = true
			total += countStructFields(emb, pkg, structs, seen)
		}
	}
	return total
}

func baseTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return baseTypeName(e.X)
	case *ast.StarExpr:
		return baseTypeName(e.X)
	case *ast.IndexExpr:
		return baseTypeName(e.X)
	case *ast.IndexListExpr:
		return baseTypeName(e.X)
	case *ast.Ident:
		return e.Name
	default:
		return ""
	}
}

func checkStructFieldBudgets(t *testing.T, structFields map[typeBudgetKey]int) {
	t.Helper()
	const defaultMaxFields = 29
	overrides := map[typeBudgetKey]int{
		{pkg: "tui", name: "App"}:         22,
		{pkg: "ship", name: "Terminal"}:   36, // OpenRPC wire DTO
		{pkg: "mock", name: "CoreClient"}: 45, // test double
	}
	for key, count := range structFields {
		limit := defaultMaxFields
		if ov, ok := overrides[key]; ok {
			limit = ov
		}
		if count > limit {
			t.Errorf("struct %s.%s has %d fields (limit %d)", key.pkg, key.name, count, limit)
		}
	}
	if _, ok := structFields[typeBudgetKey{pkg: "tui", name: "App"}]; !ok {
		t.Error("expected tui.App struct to be inspected")
	}
}

func checkMethodCountBudgets(t *testing.T, typeMethods map[typeBudgetKey]int) {
	t.Helper()
	const defaultMaxMethods = 65
	overrides := map[typeBudgetKey]int{
		{pkg: "tui", name: "App"}:      60,
		{pkg: "ship", name: "Session"}: 115,
		{pkg: "vt", name: "PaneVT"}:    155,
	}
	for key, count := range typeMethods {
		limit := defaultMaxMethods
		if ov, ok := overrides[key]; ok {
			limit = ov
		}
		if count > limit {
			t.Errorf("type %s.%s has %d methods (limit %d)", key.pkg, key.name, count, limit)
		}
	}
}

func logTopTypeBudgets(t *testing.T, structFields, typeMethods map[typeBudgetKey]int) {
	t.Helper()
	keys := make([]typeBudgetKey, 0, len(structFields))
	seen := make(map[typeBudgetKey]bool, len(structFields))
	for k := range structFields {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range typeMethods {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].pkg != keys[j].pkg {
			return keys[i].pkg < keys[j].pkg
		}
		return keys[i].name < keys[j].name
	})
	for _, k := range keys {
		if k.pkg == "tui" || k.pkg == "vt" {
			f, m := structFields[k], typeMethods[k]
			if f >= 10 || m >= 10 || k.name == "App" || k.name == "freezeState" || k.name == "sbGuardState" {
				t.Logf("%s.%s: %d fields, %d methods", k.pkg, k.name, f, m)
			}
		}
	}
}

func TestArchitectureGuardCatchesLoopholes(t *testing.T) {
	t.Parallel()
	const src = `package sub
type Part struct { a, b, c int }
type App struct {
	Part
	nested struct { d, e int }
}
type alias = App
func (x (*alias)) m1() {}
func free1(a *App) {}
func free2(a alias) {}
var bag = []struct{ x, y, z, w int }{}
`
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	structs := make(map[typeBudgetKey]*ast.StructType)
	aliases := make(map[typeBudgetKey]string)
	fields := make(map[typeBudgetKey]int)
	rawMethods := make(map[typeBudgetKey]int)
	collectFileTypes(f, "tui/sub", structs, aliases)
	collectFileMethodsAndAnonStructs(f, "tui/sub", structs, aliases, fields, rawMethods)
	methods := resolveBudgets(structs, aliases, fields, rawMethods)

	if got := fields[typeBudgetKey{pkg: "tui/sub", name: "App"}]; got != 7 {
		t.Fatalf("App fields (embedded + nested) = %d, want 7", got)
	}
	if got := fields[typeBudgetKey{pkg: "tui/sub", name: "(anonymous struct)"}]; got != 4 {
		t.Fatalf("anonymous struct fields = %d, want 4", got)
	}
	if got := methods[typeBudgetKey{pkg: "tui/sub", name: "App"}]; got != 3 {
		t.Fatalf("App methods (paren alias + free *App + free alias) = %d, want 3", got)
	}
}
