package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestToggleComment(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	const src = "_start:\r\n    nop\r\n    ret"
	ctrl.UpdateTabContent("main.s", src)
	ctrl.ToggleBreakpoint("main.s", 1)
	before := ctrl.Snapshot()

	require.True(t, ctrl.ToggleComment("main.s", 2, 3))
	snap := ctrl.Snapshot()
	assert.Equal(t, "_start:\r\n    # nop\r\n    # ret", snap.ActiveContent, "the line ends of the file must stay")
	assert.Equal(t, before.Breakpoints, snap.Breakpoints)
	assert.Equal(t, before.TextVersion+1, snap.TextVersion)
	assert.Equal(t, before.DocVersion, snap.DocVersion, "the editor would load the text and lose its undo history")

	require.True(t, ctrl.ToggleComment("main.s", 2, 3))
	assert.Equal(t, src, ctrl.Snapshot().ActiveContent)
	assert.Equal(t, before.Breakpoints, ctrl.Snapshot().Breakpoints)

	assert.False(t, ctrl.ToggleComment("main.s", 9, 9), "no such line")
	assert.False(t, ctrl.ToggleComment("missing.s", 1, 1), "no such tab")
}

// The editor shows a lone \r as a line end, so its lines are not those of the file.
func TestToggleCommentCountsLinesAsEditor(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	for _, src := range []string{"a:\rnop\rret\r", "a:\rnop\r\nret\n"} {
		ctrl.UpdateTabContent("main.s", src)
		require.True(t, ctrl.ToggleComment("main.s", 2, 2), "%q", src)
		assert.Equal(t, "a:\n# nop\nret\n", ctrl.Snapshot().ActiveContent, "%q", src)

		ctrl.UpdateTabContent("main.s", src)
		require.False(t, ctrl.ToggleComment("main.s", 9, 9), "%q", src)
		assert.Equal(t, src, ctrl.Snapshot().ActiveContent)
	}
}

func TestToggleCommentUsesAssembler(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		&fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: t.TempDir()},
	}, nil)
	id := ctrl.Snapshot().ActiveTabID
	ctrl.UpdateTabContent(id, "nop\n")
	require.True(t, ctrl.ToggleComment(id, 1, 1))
	assert.Equal(t, "; nop\n", ctrl.Snapshot().ActiveContent)
}
