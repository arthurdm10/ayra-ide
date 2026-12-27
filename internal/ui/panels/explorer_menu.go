package panels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"path"
	"path/filepath"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// treeInset is the space above the first row of the tree.
const treeInset = unit.Dp(3)

// explorerRowButton is a tree row's button. Rows differ in height, so each
// notes its own size for rowAt and rowTop.
type explorerRowButton struct {
	widget.Clickable
	size image.Point
}

// entryPrompt is the file or folder that a prompt opened from the menu acts on.
type entryPrompt struct {
	root      string // workspace the prompt was opened in
	rel       string // the entry, or the folder to create in ("" for the root)
	isDir     bool
	permanent bool   // Delete: the trash failed, so ask about deleting for good
	trashErr  string // why it failed
}

var (
	menuNewFile   = components.MenuItem{ID: "new-file", Label: "New File…"}
	menuNewFolder = components.MenuItem{ID: "new-folder", Label: "New Folder…"}
	menuRename    = components.MenuItem{ID: "rename", Label: "Rename…"}
	menuMove      = components.MenuItem{ID: "move", Label: "Move…"}
	menuDelete    = components.MenuItem{ID: "delete", Label: "Delete", Danger: true}
	menuCopyPath  = components.MenuItem{ID: "copy-path", Label: "Copy Path"}
	menuCopyRel   = components.MenuItem{ID: "copy-rel", Label: "Copy Relative Path"}

	fileMenu = []components.MenuItem{
		{ID: "open", Label: "Open"}, menuRename, menuMove, {ID: "duplicate", Label: "Duplicate"}, menuDelete, menuCopyPath, menuCopyRel,
	}
	folderMenu = []components.MenuItem{menuNewFile, menuNewFolder, menuRename, menuMove, menuDelete, menuCopyPath, menuCopyRel}
	emptyMenu  = []components.MenuItem{menuNewFile, menuNewFolder, {ID: "refresh", Label: "Refresh"}}
)

// menuItems returns the actions for the entry the menu is about.
func (e *ExplorerPanel) menuItems() []components.MenuItem {
	switch {
	case e.menuRel == "":
		return emptyMenu
	case e.menuIsDir:
		return folderMenu
	default:
		return fileMenu
	}
}

// OpenMenu opens the context menu from the keyboard: for the focused row, else
// for the active file, else for the workspace folder.
func (e *ExplorerPanel) OpenMenu(gtx layout.Context, snap app.StateSnapshot) {
	if snap.FileTree == nil {
		return
	}
	e.showFiles()
	e.menuWanted = true
	e.menuRel = snap.ActiveRelPath
	for rel, btn := range e.rowBtns {
		if gtx.Focused(&btn.Clickable) {
			e.menuRel = rel
		}
	}
}

// showWantedMenu opens the menu that OpenMenu asked for below its row, which it
// scrolls into view. It runs once the frame's rows are known.
func (e *ExplorerPanel) showWantedMenu() {
	if !e.menuWanted {
		return
	}
	e.menuWanted = false
	i := slices.IndexFunc(e.visibleRows, func(r explorerRow) bool { return r.node.RelPath == e.menuRel })
	if i < 0 {
		e.menuRel, e.menuIsDir = "", true
		e.menu.Show(image.Point{}, e.menuItems())
		return
	}
	row := e.visibleRows[i]
	e.menuIsDir = row.node.IsDir
	if pos := e.list.Position; i < pos.First || i >= pos.First+pos.Count {
		e.list.ScrollTo(i)
	}
	e.menuBelow = true
	e.menu.Show(image.Point{}, e.menuItems())
}

// rowAt returns the tree row at height y of the tree body.
func (e *ExplorerPanel) rowAt(y int) (explorerRow, bool) {
	for i := e.list.Position.First; i < len(e.visibleRows); i++ {
		top := e.rowTop(i)
		if y < top {
			break
		}
		if y < top+e.rowBtns[e.visibleRows[i].node.RelPath].size.Y {
			return e.visibleRows[i], true
		}
	}
	return explorerRow{}, false
}

// rowTop returns the height at which visible row i starts in the tree body. It
// is only right for rows on screen.
func (e *ExplorerPanel) rowTop(i int) int {
	y := e.bodyPad - e.list.Position.Offset
	for _, row := range e.visibleRows[min(e.list.Position.First, i):i] {
		y += e.rowBtns[row.node.RelPath].size.Y
	}
	return y
}

// updateTree runs the menu item the user chose, opens the menu on a right-click
// and follows the drag of a row.
func (e *ExplorerPanel) updateTree(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) {
	if !gtx.Enabled() {
		e.menu.Close() // it would show over the dialog
		e.CancelDrag()
	}
	if id, ok := e.menu.Update(gtx); ok {
		e.runMenuItem(gtx, ctrl, snap, id)
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &e.treeTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || snap.FileTree == nil {
			continue
		}
		held := e.drag.pressed
		e.updateDrag(gtx, ctrl, snap.WorkspaceRoot, pe)
		if pe.Kind != pointer.Press || !pe.Buttons.Contain(pointer.ButtonSecondary) || held {
			continue
		}
		e.menuRel, e.menuIsDir = "", true
		if row, ok := e.rowAt(int(pe.Position.Y)); ok {
			e.menuRel, e.menuIsDir = row.node.RelPath, row.node.IsDir
		}
		e.menuBelow = false
		e.menu.Show(pe.Position.Round(), e.menuItems())
	}
}

func (e *ExplorerPanel) runMenuItem(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot, id string) {
	e.inlineErr = ""
	rel, root := e.menuRel, snap.WorkspaceRoot
	prompt := func(mode explorerMode, text string) {
		e.ensureInit()
		e.showPrompt(mode)
		e.focusInput = true
		e.entry = entryPrompt{root: root, rel: rel, isDir: e.menuIsDir}
		e.setInputText(text)
	}
	switch id {
	case "open":
		e.openRow(ctrl, rel)
	case "new-file":
		prompt(explorerModeCreateFile, "")
	case "new-folder":
		prompt(explorerModeCreateFolder, "")
	case "rename":
		prompt(explorerModeRenameEntry, path.Base(rel))
	case "move":
		prompt(explorerModeMoveEntry, path.Dir(rel))
	case "delete":
		prompt(explorerModeDelete, "")
	case "duplicate":
		e.changeEntry(ctrl, nil, func() error { return ctrl.DuplicateFile(root, rel) })
	case "copy-path":
		copyText(gtx, ctrl, "path", filepath.Join(root, filepath.FromSlash(rel)))
	case "copy-rel":
		copyText(gtx, ctrl, "relative path", rel)
	case "refresh":
		e.Refresh(ctrl, snap)
	}
}

// submitEntry runs the prompt opened from the menu with the text typed. The
// prompt stays open until the change is made.
func (e *ExplorerPanel) submitEntry(ctrl *app.Controller, text string) {
	mode, entry := e.mode, e.entry
	closePrompt := func() {
		if e.mode == mode && e.entry == entry {
			e.ClosePrompt()
		}
	}
	switch mode {
	case explorerModeCreateFile, explorerModeCreateFolder:
		isDir := mode == explorerModeCreateFolder
		e.changeEntry(ctrl, func() {
			delete(e.collapsed, entry.rel)
			closePrompt()
			e.openedSource = !isDir
		}, func() error { return ctrl.CreateEntry(entry.root, entry.rel, text, isDir) })
	case explorerModeRenameEntry:
		e.changeEntry(ctrl, closePrompt, func() error { return ctrl.RenameEntry(entry.root, entry.rel, text) })
	case explorerModeMoveEntry:
		dir := path.Clean(filepath.ToSlash(cmp.Or(text, ".")))
		if dir == "." {
			dir = ""
		}
		e.changeEntry(ctrl, closePrompt, func() error { return ctrl.MoveEntry(entry.root, entry.rel, dir) })
	case explorerModeDelete:
		if e.refuseBusy() {
			return
		}
		e.background(ctrl, func(context.Context) (func(), error) {
			err := ctrl.DeleteEntry(entry.root, entry.rel, entry.permanent)
			trashErr, ok := errors.AsType[*app.TrashError](err)
			if !ok {
				return closePrompt, err
			}
			return func() {
				if e.mode != mode || e.entry != entry {
					e.inlineErr = trashErr.Error() // the user has moved on
					return
				}
				e.entry.permanent = true
				e.entry.trashErr = trashErr.Err.Error()
				e.focusInput = true
			}, nil
		})
	}
}

// changeEntry makes a change on disk off the frame loop, then runs done, if any,
// on it.
func (e *ExplorerPanel) changeEntry(ctrl *app.Controller, done func(), change func() error) {
	if e.refuseBusy() {
		return
	}
	e.background(ctrl, func(context.Context) (func(), error) { return done, change() })
}

// refuseBusy says so when background would ignore a change to the files.
func (e *ExplorerPanel) refuseBusy() bool {
	busy := e.pickerBusy.Load()
	if busy {
		e.inlineErr = "Another file dialog or change is still open. Try again after it."
	}
	return busy
}

// unsavedUnder counts the tabs of rel, a file or folder, with unsaved edits.
func unsavedUnder(tabs []app.TabSummary, rel string) int {
	n := 0
	for _, tab := range tabs {
		if tab.Dirty && !tab.Scratch && workspace.IsAtOrUnder(tab.RelPath, rel) {
			n++
		}
	}
	return n
}

// layoutPrompt draws the open dialog over the window. A question that deletes
// starts with the focus on Cancel.
func (e *ExplorerPanel) layoutPrompt(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	const sec = config.SectionMenu
	p := th.Palette
	var title, message, submit, hint string
	accent := p.Accent
	switch e.mode {
	case explorerModeNewFile:
		title, submit = "New File", "Choose Location…"
		message = "Click the template to change it, then choose where to save the file."
	case explorerModeRenameSymbol:
		title, submit, hint = "Rename symbol "+e.symbolName, "Rename", "new_name"
	case explorerModeCreateFile:
		title, submit, hint = "New file in "+e.createIn(), "Create", "name.s"
	case explorerModeCreateFolder:
		title, submit, hint = "New folder in "+e.createIn(), "Create", "name"
	case explorerModeRenameEntry:
		title, submit, hint = "Rename "+e.entry.rel, "Rename", "new name"
	case explorerModeMoveEntry:
		title, submit, hint = "Move "+e.entry.rel, "Move", "folder"
		message = "To which folder? Type . for the workspace folder."
	case explorerModeDelete:
		e.unsaved = unsavedUnder(snap.Tabs, e.entry.rel)
		title, message, submit = e.deletePrompt()
		accent = p.Danger
	}

	var body []layout.Widget
	focus := event.Tag(&e.btnCancel)
	switch {
	case e.mode == explorerModeNewFile:
		focus = &e.btnSubmit
		body = append(body, func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, sec, &e.btnTemplate, "Template: "+e.selectedTemplate().label, p.Directive, false)
		})
	case hint != "":
		focus = &e.input
		body = append(body, func(gtx layout.Context) layout.Dimensions {
			return components.TextField(fullWidth(gtx), th, sec, &e.input, hint)
		})
	}
	if e.inlineErr != "" {
		body = append(body, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(sec, font.Normal, e.inlineErr)
			l.Color = p.Danger
			return l.Layout(gtx)
		})
	}

	dims := e.promptFrame.layout(gtx, th, title, message, body,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, sec, &e.btnCancel, "Cancel", p.Accent, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, sec, &e.btnSubmit, submit, accent, true)
		}),
	)
	e.takeFocus(gtx, focus)
	return dims
}

// deletePrompt returns the texts of the Delete dialog.
func (e *ExplorerPanel) deletePrompt() (heading, note, submit string) {
	heading = "Delete " + e.entry.rel + "?"
	submit = "Move to Trash"
	switch {
	case e.entry.permanent:
		submit = "Delete Permanently"
		note = "It could not be moved to the trash: " + e.entry.trashErr + "\nDeleting it permanently cannot be undone."
	case e.entry.isDir:
		note = "The folder and everything in it goes to the trash."
	default:
		note = "The file goes to the trash."
	}
	switch n := e.unsaved; {
	case n == 1:
		note += "\n1 file has unsaved edits, which will be lost."
	case n > 1:
		note += fmt.Sprintf("\n%d files have unsaved edits, which will be lost.", n)
	}
	return heading, note, submit
}

// createIn names the folder a Create prompt is about.
func (e *ExplorerPanel) createIn() string {
	if e.entry.rel == "" {
		return "the workspace folder"
	}
	return e.entry.rel
}

// trackTree puts the pointer target over the tree body, drawn by body, and the
// menu on top.
func (e *ExplorerPanel) trackTree(gtx layout.Context, th *uitheme.ResolvedTheme, body layout.Widget) layout.Dimensions {
	e.bodyPad = gtx.Dp(treeInset)
	e.showWantedMenu()
	e.scrollDrag(gtx)
	body(gtx)
	size := gtx.Constraints.Max
	e.bodySize = size

	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &e.treeTag)
	e.layoutDrag(gtx, th)
	pass.Pop()
	area.Pop()

	if e.menuBelow {
		e.menuBelow = false
		if i := slices.IndexFunc(e.visibleRows, func(r explorerRow) bool { return r.node.RelPath == e.menuRel }); i >= 0 {
			e.menu.MoveTo(image.Pt(gtx.Dp(20), e.rowTop(i)+e.rowBtns[e.menuRel].size.Y))
		}
	}
	e.menu.Layout(gtx, th, config.SectionWorkspace)
	return layout.Dimensions{Size: size}
}
