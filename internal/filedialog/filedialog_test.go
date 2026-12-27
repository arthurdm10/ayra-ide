package filedialog

import (
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolArgs(t *testing.T) {
	for _, c := range []struct {
		tool string
		req  Request
		want []string
	}{
		{"zenity", Request{Mode: OpenFolder, Title: "T"}, []string{"--file-selection", "--title=T", "--directory"}},
		{"zenity", Request{Mode: OpenFile, Title: "T", Dir: "/w"}, []string{"--file-selection", "--title=T", "--filename=/w/"}},
		{"zenity", Request{Mode: SaveFile, Title: "T", Dir: "/w", Name: "a.s"}, []string{"--file-selection", "--title=T", "--save", "--confirm-overwrite", "--filename=/w/a.s"}},
		{"kdialog", Request{Mode: OpenFolder, Title: "T"}, []string{"--title", "T", "--getexistingdirectory", "."}},
		{"kdialog", Request{Mode: OpenFile, Title: "T", Dir: "/w"}, []string{"--title", "T", "--getopenfilename", "/w"}},
		{"kdialog", Request{Mode: SaveFile, Title: "T", Dir: "/w", Name: "a.s"}, []string{"--title", "T", "--getsavefilename", "/w/a.s"}},
	} {
		assert.Equal(t, c.want, toolArgs(c.tool, c.req), "%s %+v", c.tool, c.req)
	}
}

func TestPortalCall(t *testing.T) {
	method, opts := portalCall(Request{Mode: SaveFile, Dir: "/w", Name: "a.s"})
	assert.Equal(t, "SaveFile", method)
	assert.Equal(t, []byte("/w\x00"), opts["current_folder"].Value())
	assert.Equal(t, "a.s", opts["current_name"].Value())

	method, opts = portalCall(Request{Mode: OpenFolder})
	assert.Equal(t, "OpenFile", method)
	assert.Equal(t, true, opts["directory"].Value())
	assert.NotContains(t, opts, "current_folder")
}

func TestPortalAnswer(t *testing.T) {
	answer := func(status uint32, uris ...string) []any {
		return []any{status, map[string]dbus.Variant{"uris": dbus.MakeVariant(uris)}}
	}
	path, err := portalAnswer(answer(0, "file:///w/my%20file%23.s"))
	require.NoError(t, err)
	assert.Equal(t, "/w/my file#.s", path)

	_, err = portalAnswer(answer(1))
	require.ErrorIs(t, err, ErrCanceled)

	for name, body := range map[string][]any{
		"failed": answer(2), "remote": answer(0, "sftp://host/a.s"), "malformed": {"x"},
	} {
		_, err = portalAnswer(body)
		require.Error(t, err, name)
		assert.NotErrorIs(t, err, ErrCanceled, name)
	}
}
