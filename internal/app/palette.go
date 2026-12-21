package app

import "strings"

// FilterCommands returns the commands matching query, in their original
// order. The query is split on whitespace and a command matches when every
// token is a case-insensitive substring of its title or ID, so "zoom out" and
// "view.zoomout" both find Zoom Out. An empty query returns every command.
func FilterCommands(cmds []Command, query string) []Command {
	tokens := strings.Fields(strings.ToLower(query))
	out := make([]Command, 0, len(cmds))
	for _, c := range cmds {
		hay := strings.ToLower(c.Title) + "\n" + strings.ToLower(string(c.ID))
		matched := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, c)
		}
	}
	return out
}
