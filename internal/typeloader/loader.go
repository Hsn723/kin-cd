package typeloader

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/hsn723/kinon"
	"golang.org/x/mod/module"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	dirSep         = "//"
	modVerSep      = "@"
	goProxyUrl     = "https://proxy.golang.org/%s/@v/%s.zip"
	declarationDir = "/opt/kin-cd/types"
)

var (
	cache sync.Map

	known = map[string]reflect.Type{
		"string":       reflect.TypeFor[string](),
		"int":          reflect.TypeFor[int](),
		"bool":         reflect.TypeFor[bool](),
		"int32":        reflect.TypeFor[int32](),
		"int64":        reflect.TypeFor[int64](),
		"float32":      reflect.TypeFor[float32](),
		"float64":      reflect.TypeFor[float64](),
		"byte":         reflect.TypeFor[byte](),
		"metav1.Time":  reflect.TypeFor[metav1.Time](),
		"kinon.Entity": reflect.TypeFor[kinon.Entity](),
		"kinon.File":   reflect.TypeFor[kinon.File](),
	}
)

func init() {
	_ = preloadDeclarations(os.DirFS(declarationDir))
}

// Load takes "module@version//dir" and a type name and returns the reflect.Type.
func Load(ctx context.Context, ref, name string) (reflect.Type, error) {
	if t, ok := cache.Load(name); ok {
		return t.(reflect.Type), nil
	}
	key := ref + "#" + name
	if t, ok := cache.Load(key); ok {
		return t.(reflect.Type), nil
	}
	decls, err := fetchDeclarations(ctx, ref)
	if err != nil {
		return nil, err
	}
	t, err := buildType(ast.NewIdent(name), decls, map[string]bool{})
	if err != nil {
		return nil, err
	}
	cache.Store(key, t)
	return t, nil
}

func preloadDeclarations(dir fs.FS) error {
	files, err := fs.Glob(dir, "*.go")
	if err != nil {
		return err
	}
	decls := map[string]ast.Expr{}
	for _, name := range files {
		if !isSource(name) {
			continue
		}
		src, err := fs.ReadFile(dir, name)
		if err != nil {
			return err
		}
		fileDecls := map[string]ast.Expr{}
		if err := addDeclarations(fileDecls, name, src); err != nil {
			return err
		}
		for typeName, expr := range fileDecls {
			if _, ok := decls[typeName]; ok {
				return fmt.Errorf("duplicate type %q found in %q", typeName, name)
			}
			decls[typeName] = expr
		}
	}
	for typeName := range decls {
		if t, err := buildType(ast.NewIdent(typeName), decls, map[string]bool{}); err == nil {
			cache.Store(typeName, t)
		}
	}
	return nil
}

func isSource(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}

func addDeclarations(decls map[string]ast.Expr, name string, src []byte) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return err
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if ts, ok := n.(*ast.TypeSpec); ok {
			decls[ts.Name.Name] = ts.Type
		}
		return true
	})
	return nil
}

func fetchDeclarations(ctx context.Context, ref string) (map[string]ast.Expr, error) {
	modVer, dir, _ := strings.Cut(ref, dirSep)
	mod, ver, ok := strings.Cut(modVer, modVerSep)
	if !ok {
		return nil, fmt.Errorf("%q: missing @version", ref)
	}
	zr, err := downloadModule(ctx, ref, mod, ver)
	if err != nil {
		return nil, err
	}

	decls := map[string]ast.Expr{}
	searchPath := path.Join(modVer, dir)
	for _, f := range zr.File {
		if path.Dir(f.Name) != searchPath || !isSource(f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		src, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if err := addDeclarations(decls, f.Name, src); err != nil {
			return nil, err
		}
	}
	return decls, nil
}

func downloadModule(ctx context.Context, ref, mod, ver string) (*zip.Reader, error) {
	emod, err := module.EscapePath(mod)
	if err != nil {
		return nil, err
	}
	ever, err := module.EscapeVersion(ver)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf(goProxyUrl, emod, ever)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%q: failed to fetch module: %s", ref, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	return zr, nil
}

func buildType(e ast.Expr, decls map[string]ast.Expr, visited map[string]bool) (reflect.Type, error) {
	if t, ok := known[types.ExprString(e)]; ok {
		return t, nil
	}
	switch x := e.(type) {
	case *ast.Ident:
		if d, ok := decls[x.Name]; ok && !visited[x.Name] {
			visited[x.Name] = true
			defer delete(visited, x.Name)
			return buildType(d, decls, visited)
		}
	case *ast.StarExpr:
		t, err := buildType(x.X, decls, visited)
		if err != nil {
			return nil, err
		}
		return reflect.PointerTo(t), nil
	case *ast.ArrayType:
		t, err := buildType(x.Elt, decls, visited)
		if err != nil || x.Len != nil {
			return nil, fmt.Errorf("unsupported array %s: %v", types.ExprString(e), err)
		}
		return reflect.SliceOf(t), nil
	case *ast.StructType:
		var out []reflect.StructField
		for _, f := range x.Fields.List {
			if len(f.Names) == 0 {
				return nil, fmt.Errorf("embedded fields are not supported")
			}
			for _, n := range f.Names {
				if !n.IsExported() {
					continue
				}
				t, err := buildType(f.Type, decls, visited)
				if err != nil {
					return nil, err
				}
				tag := ""
				if f.Tag != nil {
					tag, _ = strconv.Unquote(f.Tag.Value)
				}
				out = append(out, reflect.StructField{Name: n.Name, Type: t, Tag: reflect.StructTag(tag)})
			}
		}
		return reflect.StructOf(out), nil
	}
	return nil, fmt.Errorf("unsupported or recursive type %s", types.ExprString(e))
}
