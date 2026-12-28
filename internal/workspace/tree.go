package workspace

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	maxScanDepth   = 12
	maxScanEntries = 2000
)

var ignoredDirNames = map[string]struct{}{
	".git":         {},
	".hg":          {},
	".svn":         {},
	"node_modules": {},
	".cache":       {},
	"target":       {},
	"dist":         {},
	"__pycache__":  {},
}

// FileNode represents a file or directory within a scanned workspace tree.
type FileNode struct {
	Name     string
	RelPath  string // forward-slash relative path from workspace root ("" for root node)
	IsDir    bool
	IsAsm    bool
	Children []*FileNode
}

// Clone returns a nil-safe deep copy of n and all descendant nodes.
func (n *FileNode) Clone() *FileNode {
	if n == nil {
		return nil
	}
	cp := *n
	if len(n.Children) > 0 {
		cp.Children = make([]*FileNode, len(n.Children))
		for i, child := range n.Children {
			cp.Children[i] = child.Clone()
		}
	} else {
		cp.Children = nil
	}
	return &cp
}

// IsAssemblyFile reports whether name has a recognized assembly source or
// include extension (.s, .S, .asm, .inc).
func IsAssemblyFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".s", ".asm", ".inc":
		return true
	default:
		return false
	}
}

// ScanTree recursively scans root up to bounded depth and entry limits,
// skipping common VCS/build noise directories and refusing to descend into
// symlinked directories or expose symlinks pointing outside root.
//
// Children at each directory level are sorted directories-first, then
// case-insensitively by Name with exact-case tie-breaking.
func ScanTree(root string) (*FileNode, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("empty workspace root")
	}

	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}

	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("stat workspace root %q: %w", absRoot, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace root %q is not a directory", absRoot)
	}

	evalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root symlinks %q: %w", absRoot, err)
	}

	rootNode := &FileNode{
		Name:    filepath.Base(absRoot),
		RelPath: "",
		IsDir:   true,
	}

	s := &treeScanner{
		evalRoot:   evalRoot,
		maxDepth:   maxScanDepth,
		maxEntries: maxScanEntries,
	}
	if err := s.scanDir(rootNode, evalRoot, "", 0, true); err != nil {
		return nil, err
	}
	return rootNode, nil
}

type treeScanner struct {
	evalRoot   string
	entries    int
	maxDepth   int
	maxEntries int
}

func (s *treeScanner) scanDir(node *FileNode, dirPath, relPath string, depth int, isRoot bool) error {
	if depth >= s.maxDepth || s.entries >= s.maxEntries {
		return nil
	}

	dirEntries, err := os.ReadDir(dirPath)
	if err != nil {
		if isRoot {
			return fmt.Errorf("read workspace root %q: %w", dirPath, err)
		}
		return nil
	}

	type pendingChild struct {
		node    *FileNode
		absPath string
		descend bool
	}

	var pending []pendingChild
	for _, entry := range dirEntries {
		name := entry.Name()
		childRel := name
		if relPath != "" {
			childRel = relPath + "/" + name
		}
		childAbs := filepath.Join(dirPath, name)

		if entry.Type()&fs.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(childAbs)
			if err != nil || !isWithinRoot(s.evalRoot, resolved) {
				continue
			}
			targetInfo, err := os.Stat(resolved)
			if err != nil {
				continue
			}
			if targetInfo.IsDir() {
				if IsIgnoredDir(name) {
					continue
				}
				// Never descend into symlinked directories to prevent cycles and root escapes.
				pending = append(pending, pendingChild{
					node: &FileNode{
						Name:    name,
						RelPath: childRel,
						IsDir:   true,
					},
					absPath: childAbs,
					descend: false,
				})
				continue
			}
			if !targetInfo.Mode().IsRegular() {
				continue
			}
			pending = append(pending, pendingChild{
				node: &FileNode{
					Name:    name,
					RelPath: childRel,
					IsDir:   false,
					IsAsm:   IsAssemblyFile(name),
				},
				absPath: childAbs,
				descend: false,
			})
			continue
		}

		if entry.IsDir() {
			if IsIgnoredDir(name) {
				continue
			}
			pending = append(pending, pendingChild{
				node: &FileNode{
					Name:    name,
					RelPath: childRel,
					IsDir:   true,
				},
				absPath: childAbs,
				descend: true,
			})
			continue
		}

		if !entry.Type().IsRegular() {
			continue
		}
		pending = append(pending, pendingChild{
			node: &FileNode{
				Name:    name,
				RelPath: childRel,
				IsDir:   false,
				IsAsm:   IsAssemblyFile(name),
			},
			absPath: childAbs,
			descend: false,
		})
	}

	slices.SortFunc(pending, func(a, b pendingChild) int {
		return compareFileNodes(a.node, b.node)
	})

	for _, item := range pending {
		if s.entries >= s.maxEntries {
			break
		}
		s.entries++
		node.Children = append(node.Children, item.node)
		if item.descend && depth+1 < s.maxDepth && s.entries < s.maxEntries {
			_ = s.scanDir(item.node, item.absPath, item.node.RelPath, depth+1, false)
		}
	}

	return nil
}

// IsIgnoredDir reports whether workspace scans leave out folders called name.
func IsIgnoredDir(name string) bool {
	_, ignored := ignoredDirNames[name]
	return ignored
}

func compareFileNodes(a, b *FileNode) int {
	if a.IsDir != b.IsDir {
		if a.IsDir {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	return cmp.Compare(a.Name, b.Name)
}
