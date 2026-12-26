package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestRunSizeJSON(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSize(context.Background(), SizeOptions{Path: writeSource(t, "p.s", addProg)}, realDeps(), &out, &errOut)
	var r toolchain.SizeReport
	err := json.Unmarshal(out.Bytes(), &r)
	require.NoError(t, err, "exit %d\n%s%s", code, out.String(), errOut.String())
	require.Equal(t, 0, code, "%s%s", out.String(), errOut.String())
	require.Equal(t, 1, r.Schema, "%+v", r)
	require.True(t, slices.ContainsFunc(r.Sections, func(s toolchain.SectionSize) bool { return s.Name == ".text" }), "%+v", r)
}

func TestRunSizeText(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSize(context.Background(), SizeOptions{Path: writeSource(t, "p.s", addProg), Format: "text"}, realDeps(), &out, &errOut)
	require.Equal(t, 0, code, "%s%s", out.String(), errOut.String())
	require.Contains(t, out.String(), "total ", "stderr %q", errOut.String())
}

func TestRunSizeBuildError(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSize(context.Background(), SizeOptions{Path: writeSource(t, "b.s", "bogus\n")}, realDeps(), &out, &errOut)
	require.Equal(t, 1, code, "stderr %q", errOut.String())
	require.Empty(t, out.String())
	require.Contains(t, errOut.String(), "bogus")
}
