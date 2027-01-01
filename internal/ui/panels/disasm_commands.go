package panels

import (
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"gioui.org/layout"
)

// dispatchDisasm runs command id on the disassembly, which is in front of the
// source. It handles every command that acts on the source caret or text, so that
// none reaches a source the user cannot see: one with no meaning here logs why.
func (s *Shell) dispatchDisasm(gtx layout.Context, id app.CommandID, snap app.StateSnapshot) (handled, changed bool) {
	switch id {
	case app.CmdFind:
		if staticDisasmShown(snap) && snap.Analysis.Listing != nil {
			return true, s.dispatch(gtx, app.CmdBinarySearch, snap)
		}
		s.needs(id, "a source tab")
	case app.CmdEditBreakpoint, app.CmdToggleBreakpointEnabled, app.CmdRunThroughLine, app.CmdTraceLine, app.CmdReplace,
		app.CmdRenameSymbol, app.CmdUndoRename, app.CmdFormatDocument, app.CmdToggleComment, app.CmdGotoDefinition, app.CmdFindReferences, app.CmdExplain,
		app.CmdFold, app.CmdUnfold, app.CmdFoldFunctions, app.CmdFoldOthers, app.CmdUnfoldAll, app.CmdToggleFocusMode:
		s.needs(id, "a source tab")
	case app.CmdToggleBreakpoint, app.CmdRunToCursor, app.CmdSetNextInstruction:
		if staticDisasmShown(snap) {
			s.runOnStatic(id, snap)
		} else {
			s.runOnLive(id, snap)
		}
	default:
		return false, false
	}
	return true, true
}

// runOnStatic runs id on the instruction selected in the opened binary.
func (s *Shell) runOnStatic(id app.CommandID, snap app.StateSnapshot) {
	a := snap.Analysis
	paused := snap.BinaryDebug && snap.DebugState == app.DebugStopped && snap.BinaryPCInside
	// The other views do not show which instruction is selected.
	view := s.shownView(a)
	selected := a.Listing != nil && a.Selected >= 0 && a.Selected < len(a.Listing.Insns) && (view == viewListing || view == viewGraph)
	switch {
	case id == app.CmdToggleBreakpoint && a.Listing != nil && !a.Opened:
		s.ctrl.AppendLog("[disasm] open the binary to set breakpoints in its listing")
	case id != app.CmdToggleBreakpoint && !paused:
		s.needs(id, "a paused program")
	case !selected:
		s.ctrl.AppendLog("[disasm] select an instruction first")
	case id == app.CmdToggleBreakpoint:
		s.ctrl.ToggleBinaryBreakpoint(a.Listing.Insns[a.Selected].Addr)
	case id == app.CmdRunToCursor:
		s.ctrl.RunToAddress(a.Listing.Insns[a.Selected].Addr + snap.BinaryLoadBias)
	default:
		s.ctrl.SetNextInstruction(a.Listing.Insns[a.Selected].Addr + snap.BinaryLoadBias)
	}
}

// runOnLive runs id on the instruction selected in the live window.
func (s *Shell) runOnLive(id app.CommandID, snap app.StateSnapshot) {
	i, selected := s.liveSelected(snap)
	switch {
	case id != app.CmdToggleBreakpoint && snap.DebugState != app.DebugStopped:
		s.needs(id, "a paused program")
	case !selected:
		s.ctrl.AppendLog("[disasm] select an instruction first")
	case id == app.CmdToggleBreakpoint:
		s.ctrl.ToggleDisasmBreakpoint(snap.Debug.Disasm[i])
	case id == app.CmdRunToCursor:
		s.ctrl.RunToAddress(snap.Debug.Disasm[i].Address)
	default:
		s.ctrl.SetNextInstruction(snap.Debug.Disasm[i].Address)
	}
}

func (s *Shell) needs(id app.CommandID, what string) {
	s.ctrl.AppendLog("[disasm] " + commandTitle(id) + " needs " + what)
}

// commandTitle is the palette's title of command id, or id itself if it has none.
func commandTitle(id app.CommandID) string {
	cmds := app.Commands()
	if i := slices.IndexFunc(cmds, func(c app.Command) bool { return c.ID == id }); i >= 0 {
		return cmds[i].Title
	}
	return string(id)
}

// copyDisasm copies the listing around the selection, or the live window.
func (s *Shell) copyDisasm(gtx layout.Context, snap app.StateSnapshot) {
	if !staticDisasmShown(snap) {
		s.copyText(gtx, "disassembly", app.FormatDisassemblyText(snap.Debug.Disasm, snap.Debug.RIP, snap.Debug.BreakpointAddrs))
		return
	}
	if d := snap.Analysis.Listing; d != nil {
		around := snap.Analysis.Selected
		if around < 0 {
			around = s.staticList.Position.First
		}
		text, label := app.FormatListingText(d, around)
		s.copyText(gtx, label, text)
	}
}

// copyInspector copies what the inspector's lower half shows.
func (s *Shell) copyInspector(gtx layout.Context, snap app.StateSnapshot) {
	switch s.activeInspectorTab {
	case inspectorTabMemory:
		s.copyText(gtx, "memory", app.FormatMemoryText(snap.MemoryRegion, snap.MemoryGroup, snap.MemoryASCII))
	case inspectorTabSIMD:
		s.copyText(gtx, "SIMD registers", app.FormatSIMDText(snap.Debug.SIMD, snap.Debug.FPControl, snap.SIMDFormat))
	case inspectorTabWatch:
		s.copyText(gtx, "watched values and watchpoints", app.FormatValuesText(snap.Values)+app.FormatWatchpointsText(snap.Watchpoints))
	case inspectorTabVMMap:
		s.copyText(gtx, "virtual memory map", app.FormatVMMapText(snap.Debug.VMMap))
	case inspectorTabScreen:
		if m := snap.Debug.Machine; m != nil {
			s.copyText(gtx, "text screen", strings.Join(app.ScreenLines(m.Screen), "\n")+"\n")
		}
	case inspectorTabHistory:
		s.copyText(gtx, "stop history", app.FormatHistoryText(snap.History))
	case inspectorTabTrace:
		s.copyText(gtx, "trace", app.FormatTraceText(snap.Trace, snap.RegisterFormat))
	default:
		s.copyText(gtx, "stack", app.FormatStackText(snap.Debug))
	}
}
