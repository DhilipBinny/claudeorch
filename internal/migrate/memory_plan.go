package migrate

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// planMemory selects the memory files to migrate and describes them as
// actions. It returns a nil selection when memory is not being migrated.
func planMemory(opts MigrateOptions, sourceProject, targetProject, sid string) ([]Action, *MemorySelection, error) {
	if opts.MemoryMode == MemoryNone {
		return planMemoryHint(sourceProject, sid), nil, nil
	}

	sel, err := SelectMemory(sourceProject, targetProject, sid, opts.MemoryNames, opts.MemoryRefDepth)
	if err != nil {
		return nil, nil, err
	}
	if !sel.hasFiles() {
		return nil, sel, nil
	}

	verb, kind := "Copy", ActionCopyMemory
	if opts.MemoryMode == MemoryMove {
		verb, kind = "Move", ActionMoveMemory
	}
	var actions []Action
	for _, mf := range sel.Session {
		actions = append(actions, Action{Kind: kind, Desc: fmt.Sprintf("%s memory file: %s", verb, mf.Filename)})
	}
	for _, mf := range sel.Extra {
		actions = append(actions, Action{
			Kind: ActionCopyMemory,
			Desc: fmt.Sprintf("Copy memory file: %s (not created by this session, so never moved)", mf.Filename),
		})
	}

	indexDesc := "Update target MEMORY.md index"
	if opts.MemoryMode == MemoryMove && len(sel.Session) > 0 {
		indexDesc = "Update MEMORY.md indexes (source and target)"
	}
	actions = append(actions, Action{Kind: ActionUpdateMemoryIndex, Desc: indexDesc})

	return append(actions, memoryLinkWarnings(sel, opts.MemoryRefDepth)...), sel, nil
}

// planMemoryHint notes memory files the session created when memory is not
// being migrated.
func planMemoryHint(sourceProject, sid string) []Action {
	memFiles, _ := DiscoverMemoryFiles(sourceProject, sid)
	if len(memFiles) == 0 {
		return nil
	}
	return []Action{{
		Kind: ActionNote,
		Desc: fmt.Sprintf("%d memory file(s) reference this session: %s — use --with-memory to include them",
			len(memFiles), strings.Join(memoryFilenames(memFiles), ", ")),
	}}
}

// memoryLinkWarnings describes links that will not resolve after migration,
// with the flags that would include the missing files.
func memoryLinkWarnings(sel *MemorySelection, refDepth int) []Action {
	var actions []Action
	warn := func(desc string) {
		actions = append(actions, Action{Kind: ActionMemoryLinkWarning, Desc: desc})
	}
	if len(sel.Unmigrated) > 0 {
		for _, mf := range sel.Unmigrated {
			desc := fmt.Sprintf("Linked, not migrated: %s", mf.Filename)
			if mf.Description != "" {
				desc += fmt.Sprintf(" — %q", mf.Description)
			}
			warn(desc)
		}
		warn("  " + includeHint(sel.Unmigrated, refDepth))
	}
	for _, mf := range sel.Symlinked {
		warn(fmt.Sprintf("Linked, not migrated: %s is a symlink, which is never followed", mf.Filename))
	}
	for _, ref := range sel.Ambiguous {
		warn(fmt.Sprintf("Ambiguous link (matches several memory files, not followed): [[%s]]", ref))
	}
	for _, ref := range sel.Dangling {
		warn(fmt.Sprintf("Dangling link (matches no memory file): [[%s]]", ref))
	}
	return actions
}

// includeHint names the flags that would also migrate files. Files are
// named by filename, which always selects exactly that file.
func includeHint(files []MemoryFile, refDepth int) string {
	var flags []string
	for _, mf := range files {
		flags = append(flags, "--memory "+shellQuote(csvQuote(mf.Filename)))
	}
	memoryFlags := strings.Join(flags, " ")
	switch {
	case refDepth >= MaxMemoryRefDepth:
		return "To include them, re-run with " + memoryFlags
	case refDepth > 0:
		return fmt.Sprintf("To include them, re-run with --include-refs-depth %d, or with %s", refDepth+1, memoryFlags)
	default:
		return "To include them, re-run with --include-refs, or with " + memoryFlags
	}
}

// csvQuote quotes a value for a comma-separated flag (--memory), so a
// filename containing a comma or quote stays one value.
func csvQuote(s string) string {
	if !strings.ContainsAny(s, ",\"\r\n") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9._/@%+=:-]+$`)

// shellQuote quotes s for a POSIX shell when it is not already safe.
func shellQuote(s string) string {
	if shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func memoryFilenames(files []MemoryFile) []string {
	names := make([]string, 0, len(files))
	for _, mf := range files {
		names = append(names, mf.Filename)
	}
	return names
}

// executeMemory copies or moves the selected memory files and updates the
// MEMORY.md indexes. Files the session created follow opts.MemoryMode; all
// others are copied. The caller must hold the lock.
func executeMemory(opts MigrateOptions, p *migrationPlan, backupDir string) ([]string, error) {
	sel := p.memory
	if !sel.hasFiles() {
		return nil, nil
	}
	if err := backupMemoryIndexes(p, backupDir); err != nil {
		return nil, err
	}

	out, err := migrateSessionMemory(opts, p)
	if err != nil {
		return nil, err
	}

	if len(sel.Extra) > 0 {
		skipped, err := CopyMemoryFiles(p.sourceProject, p.targetProject, sel.Extra)
		if err != nil {
			return nil, fmt.Errorf("migrate: copy linked or requested memory files: %w", err)
		}
		out = append(out, fmt.Sprintf("[copied] %d linked or requested memory file(s)", len(sel.Extra)-len(skipped)))
		out = append(out, skippedLines(skipped)...)
		if err := UpdateMemoryIndex(p.sourceProject, p.targetProject, sel.Extra, nil); err != nil {
			return nil, fmt.Errorf("migrate: update memory indexes: %w", err)
		}
	}
	out = append(out, "[updated] MEMORY.md indexes")
	return append(out, memoryLinkResultWarnings(sel, p.sourceProject)...), nil
}

func backupMemoryIndexes(p *migrationPlan, backupDir string) error {
	sourceMemIndex := filepath.Join(p.sourceProject, "memory", memoryIndexName)
	if err := BackupFile(backupDir, sourceMemIndex, "source-MEMORY.md.bak"); err != nil {
		return fmt.Errorf("migrate: backup source MEMORY.md: %w", err)
	}
	targetMemIndex := filepath.Join(p.targetProject, "memory", memoryIndexName)
	if err := BackupFile(backupDir, targetMemIndex, "target-MEMORY.md.bak"); err != nil {
		return fmt.Errorf("migrate: backup target MEMORY.md: %w", err)
	}
	return nil
}

// migrateSessionMemory copies or moves the files the session created and
// indexes them. On a move, only files actually moved leave the source
// index; a file skipped because the target already has it stays listed.
func migrateSessionMemory(opts MigrateOptions, p *migrationPlan) ([]string, error) {
	session := p.memory.Session
	if len(session) == 0 {
		return nil, nil
	}
	move := opts.MemoryMode == MemoryMove
	verb := "copied"
	var skipped []string
	var err error
	if move {
		verb = "moved"
		skipped, err = MoveMemoryFiles(p.sourceProject, p.targetProject, session)
	} else {
		skipped, err = CopyMemoryFiles(p.sourceProject, p.targetProject, session)
	}
	if err != nil {
		return nil, fmt.Errorf("migrate: %s memory files: %w", opts.MemoryMode, err)
	}

	var moved []MemoryFile
	if move {
		moved = withoutFilenames(session, skipped)
	}
	if err := UpdateMemoryIndex(p.sourceProject, p.targetProject, session, moved); err != nil {
		return nil, fmt.Errorf("migrate: update memory indexes: %w", err)
	}

	out := []string{fmt.Sprintf("[%s] %d memory file(s)", verb, len(session)-len(skipped))}
	return append(out, skippedLines(skipped)...), nil
}

func withoutFilenames(files []MemoryFile, exclude []string) []MemoryFile {
	drop := make(map[string]bool, len(exclude))
	for _, name := range exclude {
		drop[name] = true
	}
	var kept []MemoryFile
	for _, mf := range files {
		if !drop[mf.Filename] {
			kept = append(kept, mf)
		}
	}
	return kept
}

// memoryLinkResultWarnings reports, once, the links that do not resolve
// after a real migration.
func memoryLinkResultWarnings(sel *MemorySelection, sourceProject string) []string {
	var out []string
	if len(sel.Unmigrated)+len(sel.Symlinked) > 0 {
		left := append(memoryFilenames(sel.Unmigrated), memoryFilenames(sel.Symlinked)...)
		out = append(out, fmt.Sprintf("[warning] Linked memories not migrated (still in %s): %s",
			filepath.Join(sourceProject, "memory"), strings.Join(left, ", ")))
	}
	if len(sel.Ambiguous) > 0 {
		out = append(out, fmt.Sprintf("[warning] Ambiguous memory links (match several files): %s",
			strings.Join(sel.Ambiguous, ", ")))
	}
	if len(sel.Dangling) > 0 {
		out = append(out, fmt.Sprintf("[warning] Dangling memory links (match no memory file): %s",
			strings.Join(sel.Dangling, ", ")))
	}
	return out
}

func skippedLines(skipped []string) []string {
	lines := make([]string, 0, len(skipped))
	for _, s := range skipped {
		lines = append(lines, fmt.Sprintf("[skipped] %s (already exists in target)", s))
	}
	return lines
}
