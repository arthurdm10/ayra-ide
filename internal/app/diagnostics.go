package app

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// Diagnostic is a parsed build error or warning mapped onto an open or
// workspace document so the console, editor squiggles, gutter, and F8 cursor
// share one canonical view.
type Diagnostic struct {
	DocID    string // document to open; "" when the file is outside the workspace
	File     string // path as the assembler reported it; names the file when DocID is ""
	Line     int    // 1-based
	Col      int    // 1-based; 0 when unknown
	Severity toolchain.Severity
	Message  string
	Row      string // the Console line that shows it
}

// Reveal is a one-shot request asking the editor UI to move the caret to a
// diagnostic location in DocID, or with Line 0 to show DocID and keep its caret.
// The UI applies each Seq value once.
type Reveal struct {
	DocID     string
	Line, Col int
	Seq       uint64
}

// displayNameForDocLocked returns the human-readable filename shown in console
// diagnostic rows: the tab title for a scratch buffer, the document ID for a
// workspace file, or fallback when unmapped.
func (c *Controller) displayNameForDocLocked(docID, fallback string) string {
	if docID == "" {
		return fallback
	}
	if isScratchID(docID) {
		if doc, ok := c.ws.DocumentByID(docID); ok && doc.Title != "" {
			return doc.Title
		}
	}
	return docID
}

// reportBuild parses build diagnostics from br.BuildLog, maps their file paths
// back to workspace/scratch documents, replaces Controller's diagnostic list,
// and appends the formatted build output to the Console log in a single locked
// update. When buildErr is non-nil, okLine is ignored and the BUILD ERROR
// banner is logged; otherwise okLine (if non-empty) is logged before any
// parsed warning rows. A build of a workspace that was replaced since reports
// nothing: its document IDs would name files of the new one.
func (c *Controller) reportBuild(plan buildPlan, br *toolchain.BuildResult, buildErr error, okLine string) {
	var rawLog, srcPath string
	if br != nil {
		rawLog = br.BuildLog
		srcPath = br.SourcePath
	}

	// These read files, so they run before the lock; the listing must also be
	// read before the caller cleans the build directory up.
	var listing *builtListing
	if buildErr == nil {
		listing = loadListing(plan, br)
	}
	var binary *buildCopy
	if buildErr == nil {
		binary = c.stageBuildAnalysis(plan, br)
	}
	builtSource := builtSourceText(plan.Req.Source, plan.Req.SourcePath)
	// Lint before locking: the workspace index may read the disk.
	var unreferenced []lang.Symbol
	var mistakes []lang.Mistake
	if plan.DocID != "" {
		// Not WorkspaceIndex: another assembler may have been selected since.
		files, relPaths, _ := c.indexInputs()
		idx := lang.BuildWorkspaceIndex(files, relPaths, string(plan.Assembler))
		unreferenced = idx.UnreferencedLabels(plan.DocID)
		mistakes = idx.BeginnerMistakes(plan.DocID)
		if br != nil && br.Assembler == toolchain.KindClang {
			mistakes = append(mistakes, idx.ClangMemoryConstants(plan.DocID)...)
		}
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if c.wsSeq != plan.wsSeq {
		c.mu.Unlock()
		if binary != nil && binary.path != "" {
			_ = os.Remove(binary.path)
		}
		return
	}

	builtDisplay := c.displayNameForDocLocked(plan.DocID, "")

	var diags []Diagnostic
	var logLines []string
	if buildErr != nil {
		logLines = append(logLines, "── BUILD ERROR ──")
	} else if okLine != "" {
		logLines = append(logLines, okLine)
	}

	trimmed := strings.TrimRight(rawLog, "\r\n")
	if trimmed != "" {
		for rawLine := range strings.SplitSeq(trimmed, "\n") {
			line := strings.TrimSuffix(rawLine, "\r")
			td, ok := toolchain.ParseDiagnostic(line)
			if !ok {
				if buildErr != nil {
					if srcPath != "" && builtDisplay != "" {
						line = strings.ReplaceAll(line, srcPath, builtDisplay)
					}
					logLines = append(logLines, line)
				}
				continue
			}

			docID, mapped := docForFile(td.File, plan.DocID, srcPath, plan.WorkDir, nil)
			if !mapped {
				docID = ""
			}
			name := c.displayNameForDocLocked(docID, td.File)
			var row string
			if td.Col > 0 {
				row = fmt.Sprintf("%s:%d:%d: %s: %s", name, td.Line, td.Col, td.Severity, td.Message)
			} else {
				row = fmt.Sprintf("%s:%d: %s: %s", name, td.Line, td.Severity, td.Message)
			}
			diags = append(diags, Diagnostic{
				DocID:    docID,
				File:     td.File,
				Line:     td.Line,
				Col:      td.Col,
				Severity: td.Severity,
				Message:  td.Message,
				Row:      row,
			})
			logLines = append(logLines, row)
		}
	} else if buildErr != nil {
		logLines = append(logLines, buildErr.Error())
	}

	for _, s := range unreferenced {
		msg := fmt.Sprintf("label '%s' is never referenced", s.Name)
		row := fmt.Sprintf("%s:%d: %s: %s", c.displayNameForDocLocked(s.DocID, s.DocID), s.Line, toolchain.SeverityWarning, msg)
		diags = append(diags, Diagnostic{DocID: s.DocID, Line: s.Line, Col: s.Col, Severity: toolchain.SeverityWarning, Message: msg, Row: row})
		logLines = append(logLines, row)
	}
	for _, m := range mistakes {
		docID := cmp.Or(m.DocID, plan.DocID)
		row := fmt.Sprintf("%s:%d: %s: %s", c.displayNameForDocLocked(docID, docID), m.Line, toolchain.SeverityWarning, m.Message)
		diags = append(diags, Diagnostic{DocID: docID, Line: m.Line, Col: m.Col, Severity: toolchain.SeverityWarning, Message: m.Message, Row: row})
		logLines = append(logLines, row)
	}

	c.setListingLocked(listing, plan)
	if binary != nil {
		c.commitBuildAnalysisLocked(binary, builtDisplay)
	}
	c.diags = diags
	c.diagCursor = -1
	c.diagVersion++
	if c.activeVariant != nil && plan.DocID == c.activeVariant.EntryFile {
		c.tutBuilt = true
		c.tutBuildOK = buildErr == nil
		c.tutBuiltSource = builtSource
		if c.evalLessonLocked(nil) {
			c.rebuildTutorialStateLocked()
		}
	}
	if len(logLines) > 0 {
		c.logs = append(c.logs, logLines...)
		c.progLineOpen = false
		c.trimLogsLocked()
	}
	c.mu.Unlock()

	c.notify()
}

// GotoDiagnostic opens the document of diagnostic i and issues a one-shot
// Reveal so the editor moves the caret to its line and column. Out-of-range
// indices and diagnostics outside the workspace (DocID == "") are ignored.
func (c *Controller) GotoDiagnostic(i int) {
	c.mu.Lock()
	if c.closed || i < 0 || i >= len(c.diags) || c.diags[i].DocID == "" {
		c.mu.Unlock()
		return
	}
	d := c.diags[i]
	c.diagCursor = i
	c.mu.Unlock()

	c.showDocument(d.DocID)

	c.mu.Lock()
	if !c.closed && c.ws.ActiveID() == d.DocID {
		c.reveal = Reveal{
			DocID: d.DocID,
			Line:  d.Line,
			Col:   d.Col,
			Seq:   c.reveal.Seq + 1,
		}
	}
	c.mu.Unlock()

	c.notify()
}

// NextDiagnostic advances the diagnostic cursor forward (step >= 0) or
// backward (step < 0), wrapping around the list and skipping diagnostics with
// no mapped DocID. When no mapped diagnostic exists, Reveal.Seq is untouched.
func (c *Controller) NextDiagnostic(step int) {
	dir := 1
	if step < 0 {
		dir = -1
	}

	c.mu.Lock()
	n := len(c.diags)
	if c.closed || n == 0 {
		c.mu.Unlock()
		return
	}
	start := 0
	if c.diagCursor < 0 {
		if dir < 0 {
			start = n - 1
		}
	} else {
		start = (c.diagCursor + dir + n) % n
	}
	found := -1
	for offset := range n {
		idx := (start + offset*dir + n*n) % n
		if c.diags[idx].DocID != "" {
			found = idx
			break
		}
	}
	c.mu.Unlock()

	if found >= 0 {
		c.GotoDiagnostic(found)
	}
}
