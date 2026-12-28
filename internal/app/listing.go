package app

import (
	"os"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// maxListingBytes caps the listing file read after a build; a macro-heavy
// source can make the assembler write far more than the editor can show.
const maxListingBytes = 16 << 20

// builtListing is the machine code of the last successful build. text is the
// source the assembler read: Snapshot offers lines only while the document
// still holds exactly that text, so edits hide stale bytes at once.
type builtListing struct {
	docID string
	text  string
	lines map[int][]byte // 1-based line -> bytes; shared read-only with snapshots
}

// ToggleListing shows or hides the machine-code bytes column and saves the
// choice as editor.show_machine_code. The bytes are parsed on every build, so
// toggling needs no rebuild.
func (c *Controller) ToggleListing() {
	c.UpdateConfigDeferred(func(cfg *config.Config) { cfg.Editor.ShowMachineCode = !cfg.Editor.ShowMachineCode })
}

// loadListing parses the assembler listing br left for the document plan
// built. It reads files, so call it without holding c.mu, and before br is
// cleaned up. It returns nil when the build has no usable listing.
func loadListing(plan buildPlan, br *toolchain.BuildResult) *builtListing {
	if br == nil || br.ListingPath == "" || plan.DocID == "" {
		return nil
	}
	text := plan.Req.Source
	if text == "" {
		b, err := readCapped(plan.Req.SourcePath, maxListingBytes)
		if err != nil {
			return nil
		}
		text = string(b)
	}
	lst, err := readCapped(br.ListingPath, maxListingBytes)
	if err != nil {
		return nil
	}
	lines := toolchain.ParseListing(br.Assembler, string(lst), text)
	if len(lines) == 0 {
		return nil
	}
	return &builtListing{docID: plan.DocID, text: text, lines: lines}
}

// readCapped reads the file at path, or fails when it is larger than limit.
func readCapped(path string, limit int) ([]byte, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if st.Size() > int64(limit) {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(path)
}
