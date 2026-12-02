package migrate

import (
	"fmt"
	"sort"
	"strings"
)

// MaxMemoryRefDepth bounds how many levels of [[links]] a migration follows.
// Deeper chains are better selected explicitly by name.
const MaxMemoryRefDepth = 10

// MemorySelection is the set of memory files a migration carries over, plus
// the [[links]] from those files that will not resolve in the target.
type MemorySelection struct {
	// Session holds the files the session created (matched by
	// originSessionId). They are copied or moved according to MemoryMode.
	Session []MemoryFile
	// Extra holds files named with --memory or reached through [[links]].
	// The session did not create them and other sessions may rely on them,
	// so they are always copied, never moved.
	Extra []MemoryFile
	// Unmigrated holds files that a migrated file links to, that exist in
	// the source project, and that are neither selected nor already
	// resolvable in the target project.
	Unmigrated []MemoryFile
	// Symlinked holds linked files that are symbolic links. They are never
	// followed, so they are reported instead.
	Symlinked []MemoryFile
	// Ambiguous holds links whose text matches more than one source file.
	Ambiguous []string
	// Dangling holds links that match no memory file in the source or
	// target project.
	Dangling []string
}

// All returns every selected file, Session first.
func (s *MemorySelection) All() []MemoryFile {
	all := make([]MemoryFile, 0, len(s.Session)+len(s.Extra))
	all = append(all, s.Session...)
	return append(all, s.Extra...)
}

// hasFiles reports whether anything is selected for migration.
func (s *MemorySelection) hasFiles() bool {
	return s != nil && len(s.Session)+len(s.Extra) > 0
}

// lookupResult is the outcome of resolving a link or name.
type lookupResult int

const (
	lookupNone lookupResult = iota
	lookupFound
	lookupAmbiguous
)

// memoryLookup resolves a link or name to a memory file.
type memoryLookup struct {
	byName     map[string][]MemoryFile
	byFilename map[string]MemoryFile
}

func newMemoryLookup(files []MemoryFile) memoryLookup {
	l := memoryLookup{
		byName:     make(map[string][]MemoryFile, len(files)),
		byFilename: make(map[string]MemoryFile, len(files)),
	}
	for _, mf := range files {
		if mf.Name != "" {
			l.byName[mf.Name] = append(l.byName[mf.Name], mf)
		}
		l.byFilename[mf.Filename] = mf
	}
	return l
}

// resolve matches text exactly as given, then trimmed, then without a
// "|alias" or "#heading" suffix. Each form is tried as an exact filename,
// then as a frontmatter name, then as a filename without ".md". An exact
// filename is tried first so a filename always selects that file. A name
// shared by several files is ambiguous rather than silently picking one.
func (l memoryLookup) resolve(text string) (MemoryFile, lookupResult) {
	seen := make(map[string]bool, 3)
	for _, form := range []string{text, strings.TrimSpace(text), normalizeRef(text)} {
		if form == "" || seen[form] {
			continue
		}
		seen[form] = true
		if mf, ok := l.byFilename[form]; ok {
			return mf, lookupFound
		}
		switch named := l.byName[form]; len(named) {
		case 0:
		case 1:
			return named[0], lookupFound
		default:
			return MemoryFile{}, lookupAmbiguous
		}
		if mf, ok := l.byFilename[form+".md"]; ok {
			return mf, lookupFound
		}
	}
	return MemoryFile{}, lookupNone
}

// candidates lists the files a name matches, for error messages.
func (l memoryLookup) candidates(name string) []string {
	var out []string
	for _, mf := range l.byName[strings.TrimSpace(name)] {
		out = append(out, mf.Filename)
	}
	sort.Strings(out)
	return out
}

// SelectMemory chooses the memory files to migrate for session sid.
//
// names are extra memories requested by filename or frontmatter name. A
// name that matches no file, matches several, or names a symlink makes it
// return an error, before anything is changed. refDepth is how many levels
// of [[links]] to follow from the selected files (0 follows none). Each
// file is visited at most once, so link cycles terminate. A link that
// already resolves in the target project is not followed.
func SelectMemory(sourceProject, targetProject, sid string, names []string, refDepth int) (*MemorySelection, error) {
	if refDepth < 0 || refDepth > MaxMemoryRefDepth {
		return nil, fmt.Errorf("migrate: memory reference depth must be between 0 and %d, got %d", MaxMemoryRefDepth, refDepth)
	}
	sourceFiles, err := LoadMemoryFiles(sourceProject)
	if err != nil {
		return nil, err
	}
	targetFiles, err := LoadMemoryFiles(targetProject)
	if err != nil {
		return nil, err
	}
	source, target := newMemoryLookup(sourceFiles), newMemoryLookup(targetFiles)

	sel := &MemorySelection{}
	selected := make(map[string]bool)
	for _, mf := range sourceFiles {
		if sid != "" && mf.OriginSessionID == sid {
			sel.Session = append(sel.Session, mf)
			selected[mf.Filename] = true
		}
	}
	if err := selectNamed(sel, selected, source, names); err != nil {
		return nil, err
	}
	followLinks(sel, selected, source, target, refDepth)
	classifyUnresolvedRefs(sel, selected, source, target)
	return sel, nil
}

// selectNamed adds the memories requested by name to sel.Extra.
func selectNamed(sel *MemorySelection, selected map[string]bool, source memoryLookup, names []string) error {
	var problems []string
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		mf, res := source.resolve(name)
		switch {
		case res == lookupFound && selected[mf.Filename]:
			// Already selected, for example a memory the session created.
		case res == lookupAmbiguous:
			problems = append(problems, fmt.Sprintf("%q matches several files (%s); use the filename",
				name, strings.Join(source.candidates(name), ", ")))
		case res == lookupNone:
			problems = append(problems, fmt.Sprintf("%q matches no memory file", name))
		case mf.symlink:
			problems = append(problems, fmt.Sprintf("%q is a symlink, which is never migrated by name", name))
		default:
			sel.Extra = append(sel.Extra, mf)
			selected[mf.Filename] = true
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("migrate: cannot select memories: %s", strings.Join(problems, "; "))
	}
	return nil
}

// followLinks adds files reached through up to depth levels of links, in
// breadth-first order.
func followLinks(sel *MemorySelection, selected map[string]bool, source, target memoryLookup, depth int) {
	frontier := sel.All()
	for level := 0; level < depth && len(frontier) > 0; level++ {
		var next []MemoryFile
		for _, mf := range frontier {
			for _, ref := range mf.CrossRefs {
				linked, res := source.resolve(ref)
				if res != lookupFound || linked.symlink || selected[linked.Filename] {
					continue
				}
				if _, inTarget := target.resolve(ref); inTarget == lookupFound {
					continue
				}
				selected[linked.Filename] = true
				sel.Extra = append(sel.Extra, linked)
				next = append(next, linked)
			}
		}
		frontier = next
	}
}

// classifyUnresolvedRefs records links from selected files that will not
// resolve in the target after migration.
func classifyUnresolvedRefs(sel *MemorySelection, selected map[string]bool, source, target memoryLookup) {
	seenFile := make(map[string]bool)
	seenRef := make(map[string]bool) // by refKey, so [[a]] and [[a|x]] count once
	for _, mf := range sel.All() {
		for _, ref := range mf.CrossRefs {
			linked, res := source.resolve(ref)
			if res == lookupFound && selected[linked.Filename] {
				continue
			}
			if _, inTarget := target.resolve(ref); inTarget == lookupFound {
				continue
			}
			switch {
			case res == lookupFound && !seenFile[linked.Filename]:
				seenFile[linked.Filename] = true
				if linked.symlink {
					sel.Symlinked = append(sel.Symlinked, linked)
				} else {
					sel.Unmigrated = append(sel.Unmigrated, linked)
				}
			case res == lookupAmbiguous && !seenRef[refKey(ref)]:
				seenRef[refKey(ref)] = true
				sel.Ambiguous = append(sel.Ambiguous, ref)
			case res == lookupNone && !seenRef[refKey(ref)] && !isIndexRef(ref):
				seenRef[refKey(ref)] = true
				sel.Dangling = append(sel.Dangling, ref)
			}
		}
	}
}

// refKey identifies a link's target for de-duplication: its text without
// a "|alias". A "#" is kept, since it may be part of a name.
func refKey(ref string) string {
	if i := strings.IndexByte(ref, '|'); i >= 0 {
		ref = ref[:i]
	}
	return strings.TrimSpace(ref)
}

// isIndexRef reports whether a link points at the MEMORY.md index, which
// always exists in the target after a memory migration.
func isIndexRef(ref string) bool {
	n := normalizeRef(ref)
	return n == memoryIndexName || n == strings.TrimSuffix(memoryIndexName, ".md")
}
