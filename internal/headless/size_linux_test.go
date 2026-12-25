package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"asm-ide/internal/toolchain"
)

func TestRunSizeJSON(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSize(context.Background(), SizeOptions{Path: writeSource(t, "p.s", addProg)}, realDeps(), &out, &errOut)
	var r toolchain.SizeReport
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s%s", code, err, out.String(), errOut.String())
	}
	require.Equal(t, 1, r.Schema, "%+v", r)
	require.True(t, slices.ContainsFunc(r.Sections, func(s toolchain.SectionSize) bool { return s.Name == ".text" }), "%+v", r)
}

func TestRunSizeText(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSize(context.Background(), SizeOptions{Path: writeSource(t, "p.s", addProg), Format: "text"}, realDeps(), &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "total ") {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestRunSizeBuildError(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSize(context.Background(), SizeOptions{Path: writeSource(t, "b.s", "bogus\n")}, realDeps(), &out, &errOut)
	if code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "bogus") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}
