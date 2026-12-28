package panels

import (
	"errors"
	"io"
)

// textChunk is how much of the editor's buffer sourceText compares at a time.
// Finding where a chunk starts walks the buffer's pieces, so small chunks are
// slow after many edits.
const textChunk = 256 << 10

// textSource is what sourceText reads of the editor's buffer.
type textSource interface {
	io.ReaderAt
	Size() int
}

// sourceText returns the editor's text, copying it only when it changed.
//
// gvcode reports no version of the text: its Changed flag is its own to read,
// and Editor.Layout drops the events of input it applies itself. So the bytes of
// the buffer are compared with those of the last copy, which cannot go stale,
// whichever editor is shown and however it was edited. Use it instead of
// Editor.Text.
func (s *Shell) sourceText() string {
	// TextView first: it gives a new editor its buffer.
	if src := s.editor.TextView().Source(); !sameText(src, s.textCopy, s.textBuf) {
		s.textCopy = s.editor.Text()
	}
	return s.textCopy
}

// sameText reports whether src holds exactly text. It reads src through buf.
func sameText(src textSource, text string, buf []byte) bool {
	if src.Size() != len(text) {
		return false
	}
	for off := 0; off < len(text); {
		n, err := src.ReadAt(buf, int64(off))
		if n <= 0 || n > len(text)-off || string(buf[:n]) != text[off:off+n] || err != nil && !errors.Is(err, io.EOF) {
			return false
		}
		off += n
	}
	return true
}
