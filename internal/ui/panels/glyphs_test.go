package panels

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
)

// A character the built-in fonts lack is drawn from whatever system font has
// it, and as an empty box where none does: no test of the layout can see that.
func TestSymbolsAreInBuiltInFonts(t *testing.T) {
	var fonts []*sfnt.Font
	for _, ttf := range [][]byte{gomono.TTF, gomonobold.TTF, goregular.TTF, gobold.TTF} {
		f, err := sfnt.Parse(ttf)
		require.NoError(t, err)
		fonts = append(fonts, f)
	}
	var buf sfnt.Buffer
	drawable := func(r rune) bool {
		for _, f := range fonts {
			if i, err := f.GlyphIndex(&buf, r); err != nil || i == 0 {
				return false
			}
		}
		return true
	}

	fset := token.NewFileSet()
	for _, dir := range []string{".", "../components"} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
			require.NoError(t, err)
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				for _, r := range s {
					if r > 0x7f && !drawable(r) {
						assert.Fail(t, fmt.Sprintf("%s: %q (U+%04X) is not in the built-in fonts: use a components.IconID", fset.Position(lit.Pos()), r, r))
					}
				}
				return true
			})
		}
	}
}
