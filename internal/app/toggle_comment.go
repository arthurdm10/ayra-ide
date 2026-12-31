package app

import "github.com/arthurdm10/ayra-ide/internal/lang"

// ToggleComment comments the lines first to last of open tab id, counted from 1,
// out or in again, as lang.ToggleComment does, and reports whether the text
// changed. A change is one undo step in the editor and moves no line, so
// breakpoints stay; nothing is written to disk.
func (c *Controller) ToggleComment(id string, first, last int) bool {
	c.mu.Lock()
	doc, ok := c.ws.DocumentByID(id)
	if c.closed || !ok {
		c.mu.Unlock()
		return false
	}
	toggled := lang.ToggleComment(doc.Content, first, last, string(c.currentAssemblerLocked()))
	changed := toggled != doc.Content
	if changed {
		c.replaceContentLocked(id, toggled)
	}
	c.mu.Unlock()

	if changed {
		c.notify()
	}
	return changed
}
