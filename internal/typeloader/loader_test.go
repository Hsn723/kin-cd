package typeloader

import (
	"context"
	"go/ast"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hsn723/kin-cd/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testVersion = "v1.0.0"

const testTypes = `package v1

type FooSpec struct {
	Name    string   ` + "`json:\"name\" kinon:\"名前\"`" + `
	Count   *int64   ` + "`json:\"count\"`" + `
	Items   []Item   ` + "`json:\"items\"`" + `
	private string
}

type Item struct {
	ID string ` + "`json:\"id\"`" + `
}
`

func TestLoad(t *testing.T) {
	t.Parallel()
	cases := []struct {
		errFunc  assert.ErrorAssertionFunc
		title    string
		source   string
		file     string
		typeName string
	}{
		{
			title:   "Success",
			source:  testTypes,
			errFunc: assert.NoError,
		},
		{
			title:    "UnknownTypeName",
			source:   testTypes,
			typeName: "BarSpec",
			errFunc:  assert.Error,
		},
		{
			title:   "RecursiveType",
			source:  "package v1\ntype FooSpec struct { Next *FooSpec }",
			errFunc: assert.Error,
		},
		{
			title:   "EmbeddedField",
			source:  "package v1\ntype Base struct{}\ntype FooSpec struct { Base }",
			errFunc: assert.Error,
		},
		{
			title:   "UnsupportedMap",
			source:  "package v1\ntype FooSpec struct { Labels map[string]string }",
			errFunc: assert.Error,
		},
		{
			title:   "FixedSizeArray",
			source:  "package v1\ntype FooSpec struct { IDs [2]string }",
			errFunc: assert.Error,
		},
		{
			title:   "SyntaxError",
			source:  "package v1\ntype FooSpec struct {",
			errFunc: assert.Error,
		},
		{
			title:   "TestFilesIgnored",
			source:  testTypes,
			file:    "api/v1/types_test.go",
			errFunc: assert.Error,
		},
		{
			title:   "OtherPackagesIgnored",
			source:  testTypes,
			file:    "api/v2/types.go",
			errFunc: assert.Error,
		},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			// a unique module per case keeps the cache from leaking between cases
			mod := "example.com/" + strings.ToLower(tc.title)
			file, typeName := tc.file, tc.typeName
			if file == "" {
				file = "api/v1/types.go"
			}
			if typeName == "" {
				typeName = "FooSpec"
			}
			require.NoError(t, testutil.ServeModule(mod, testVersion, map[string]string{file: tc.source}))

			_, err := Load(context.Background(), mod+"@"+testVersion+"//api/v1", typeName)
			tc.errFunc(t, err)
		})
	}
}

func TestLoadType(t *testing.T) {
	t.Parallel()
	mod := "example.com/fields"
	require.NoError(t, testutil.ServeModule(mod, testVersion, map[string]string{"api/v1/types.go": testTypes}))
	ref := mod + "@" + testVersion + "//api/v1"

	actual, err := Load(context.Background(), ref, "FooSpec")
	require.NoError(t, err)

	require.Equal(t, 3, actual.NumField())
	assert.Equal(t, "名前", actual.Field(0).Tag.Get("kinon"))
	assert.Equal(t, reflect.TypeFor[*int64](), actual.Field(1).Type)
	assert.Equal(t, reflect.Struct, actual.Field(2).Type.Elem().Kind())

	cached, err := Load(context.Background(), ref, "FooSpec")
	require.NoError(t, err)
	assert.Equal(t, actual, cached)
}

func TestLoadBadReference(t *testing.T) {
	t.Parallel()
	cases := []struct {
		title    string
		ref      string
		expected string
	}{
		{title: "MissingVersion", ref: "example.com/noversion//api/v1", expected: "missing @version"},
		{title: "InvalidPath", ref: "not a module@v1.0.0", expected: "malformed"},
		{title: "NotFound", ref: "example.com/missing@v1.0.0//api/v1", expected: "failed to fetch module"},
	}
	// installs the fake proxy so that no case reaches the network
	require.NoError(t, testutil.ServeModule("example.com/unused", testVersion, nil))

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			_, err := Load(context.Background(), tc.ref, "FooSpec")
			assert.ErrorContains(t, err, tc.expected)
		})
	}
}

func TestIsSource(t *testing.T) {
	t.Parallel()
	assert.True(t, isSource("api/v1/types.go"))
	assert.False(t, isSource("api/v1/types_test.go"))
	assert.False(t, isSource("README.md"))
}

func TestAddDeclarations(t *testing.T) {
	t.Parallel()
	decls := map[string]ast.Expr{}

	err := addDeclarations(decls, "types.go", []byte(testTypes))
	require.NoError(t, err)
	assert.Contains(t, decls, "FooSpec")
	assert.Contains(t, decls, "Item")

	err = addDeclarations(decls, "broken.go", []byte("package v1\ntype Broken struct {"))
	assert.Error(t, err)
}

func TestPreload(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"preloadedspec.go": {Data: []byte("package v1\ntype PreloadedSpec struct { Items []PreloadedItem }")},
		"item.go":          {Data: []byte("package v1\ntype PreloadedItem struct { ID string }")},
		"spec_test.go":     {Data: []byte("package v1\ntype PreloadedTestOnly struct{}")},
	}
	require.NoError(t, preloadDeclarations(fsys))

	// an invalid ref proves that the proxy is not needed
	actual, err := Load(context.Background(), "invalid", "PreloadedSpec")
	require.NoError(t, err)
	assert.Equal(t, 1, actual.NumField())

	_, err = Load(context.Background(), "invalid", "PreloadedTestOnly")
	assert.Error(t, err)
}

func TestPreloadError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		fsys  fs.FS
		title string
	}{
		{
			title: "SyntaxError",
			fsys:  fstest.MapFS{"broken.go": {Data: []byte("not go")}},
		},
		{
			title: "DuplicateType",
			fsys: fstest.MapFS{
				"a.go": {Data: []byte("package v1\ntype DuplicateSpec struct{}")},
				"b.go": {Data: []byte("package v1\ntype DuplicateSpec struct{}")},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			assert.Error(t, preloadDeclarations(tc.fsys))
		})
	}
}
