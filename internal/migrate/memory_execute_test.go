package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const memExecSID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

// setupMemoryMigration seeds a migratable session whose memory note.md
// links to rule.md (created by an earlier session) and to a missing slug.
func setupMemoryMigration(t *testing.T) (sourceDir, targetDir, sourceProject, targetProject string) {
	t.Helper()
	configHome, sourceDir, targetDir := setupTestEnv(t)
	t.Setenv("CLAUDEORCH_HOME", t.TempDir())
	sourceSlug, _ := PathToSlug(sourceDir)
	targetSlug, _ := PathToSlug(targetDir)
	sourceProject = filepath.Join(configHome, "projects", sourceSlug)
	targetProject = filepath.Join(configHome, "projects", targetSlug)

	seedIndex(t, sourceProject, IndexEntry{SessionID: memExecSID, ProjectPath: sourceDir})
	seedJSONL(t, sourceProject, memExecSID, `{"type":"user","cwd":"`+sourceDir+`"}`)
	writeMemoryFile(t, sourceProject, "note.md", "note", "session note", memExecSID, "See [[rule]] and [[missing]].\n")
	writeMemoryFile(t, sourceProject, "rule.md", "rule", "Always ask first", "older-session", "Rule body.\n")
	writeMemoryIndex(t, sourceProject, "# Memory\n- [note](note.md) — session note\n- [rule](rule.md) — Always ask first\n")
	return sourceDir, targetDir, sourceProject, targetProject
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func countLinesContaining(lines []string, sub string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func actionDescs(actions []Action) string {
	descs := make([]string, 0, len(actions))
	for _, a := range actions {
		descs = append(descs, a.Desc)
	}
	return strings.Join(descs, "\n")
}

func TestExecute_IncludeRefsCopiesLinkedMemory(t *testing.T) {
	sourceDir, targetDir, sourceProject, targetProject := setupMemoryMigration(t)

	result, err := Execute(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryCopy, MemoryRefDepth: 1})

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	tgt, src := filepath.Join(targetProject, "memory"), filepath.Join(sourceProject, "memory")
	if !exists(filepath.Join(tgt, "note.md")) || !exists(filepath.Join(tgt, "rule.md")) {
		t.Error("target must have note.md and rule.md")
	}
	if !exists(filepath.Join(src, "note.md")) || !exists(filepath.Join(src, "rule.md")) {
		t.Error("source must keep note.md and rule.md under copy")
	}
	idx := readFileString(t, filepath.Join(tgt, "MEMORY.md"))
	if !strings.Contains(idx, "(note.md)") || !strings.Contains(idx, "(rule.md)") {
		t.Errorf("target MEMORY.md = %q, want entries for note.md and rule.md", idx)
	}
	if got := countLinesContaining(result.Actions, "missing"); got != 1 {
		t.Errorf("dangling warning lines = %d, want 1: %v", got, result.Actions)
	}
}

func TestExecute_LinkedMemoryIndexedDespiteSimilarExistingEntry(t *testing.T) {
	sourceDir, targetDir, _, targetProject := setupMemoryMigration(t)
	writeMemoryIndex(t, targetProject, "# Memory\n- [my rule](my_rule.md) — other\n")

	_, err := Execute(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryCopy, MemoryRefDepth: 1})

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	idx := readFileString(t, filepath.Join(targetProject, "memory", "MEMORY.md"))
	if !strings.Contains(idx, "](rule.md)") || !strings.Contains(idx, "](my_rule.md)") {
		t.Errorf("target MEMORY.md = %q, want both rule.md and my_rule.md entries", idx)
	}
}

func TestExecute_MoveNeverRemovesLinkedOrNamedMemory(t *testing.T) {
	sourceDir, targetDir, sourceProject, targetProject := setupMemoryMigration(t)
	writeMemoryFile(t, sourceProject, "extra.md", "extra", "named", "older-session", "\n")

	_, err := Execute(MigrateOptions{
		SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryMove,
		MemoryRefDepth: 1, MemoryNames: []string{"extra"},
	})

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	src, tgt := filepath.Join(sourceProject, "memory"), filepath.Join(targetProject, "memory")
	if exists(filepath.Join(src, "note.md")) {
		t.Error("session memory note.md should be moved out of source")
	}
	if !exists(filepath.Join(src, "rule.md")) || !exists(filepath.Join(src, "extra.md")) {
		t.Error("source must keep rule.md and extra.md under move")
	}
	if !exists(filepath.Join(tgt, "rule.md")) || !exists(filepath.Join(tgt, "extra.md")) {
		t.Error("target must have rule.md and extra.md")
	}
	srcIdx := readFileString(t, filepath.Join(src, "MEMORY.md"))
	if strings.Contains(srcIdx, "(note.md)") || !strings.Contains(srcIdx, "(rule.md)") {
		t.Errorf("source MEMORY.md = %q, want note.md removed and rule.md kept", srcIdx)
	}
}

func TestExecute_MoveKeepsSourceIndexForSkippedFile(t *testing.T) {
	sourceDir, targetDir, sourceProject, targetProject := setupMemoryMigration(t)
	writeMemoryFile(t, targetProject, "note.md", "note", "already there", "x", "\n")

	result, err := Execute(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryMove})

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !exists(filepath.Join(sourceProject, "memory", "note.md")) {
		t.Fatal("skipped note.md must stay in source")
	}
	srcIdx := readFileString(t, filepath.Join(sourceProject, "memory", "MEMORY.md"))
	if !strings.Contains(srcIdx, "(note.md)") {
		t.Errorf("source MEMORY.md = %q, want the skipped note.md still listed", srcIdx)
	}
	if got := countLinesContaining(result.Actions, "[skipped] note.md"); got != 1 {
		t.Errorf("actions = %v, want one [skipped] note.md", result.Actions)
	}
}

func TestExecute_MoveKeepsSimilarlyNamedSourceEntry(t *testing.T) {
	sourceDir, targetDir, sourceProject, _ := setupMemoryMigration(t)
	writeMemoryIndex(t, sourceProject, "# Memory\n- [note](note.md) — session note\n- [my note](my_note.md) — keep\n")

	_, err := Execute(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryMove})

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	srcIdx := readFileString(t, filepath.Join(sourceProject, "memory", "MEMORY.md"))
	if strings.Contains(srcIdx, "](note.md)") || !strings.Contains(srcIdx, "](my_note.md)") {
		t.Errorf("source MEMORY.md = %q, want note.md removed and my_note.md kept", srcIdx)
	}
}

func TestExecute_UnknownMemoryNameChangesNothing(t *testing.T) {
	sourceDir, targetDir, sourceProject, _ := setupMemoryMigration(t)

	_, err := Execute(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryCopy, MemoryNames: []string{"nope"}})

	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v, want unknown-memory error", err)
	}
	if !exists(filepath.Join(sourceProject, memExecSID+".jsonl")) {
		t.Error("session log must stay in source")
	}
	if backups, _ := ListBackups(); len(backups) != 0 {
		t.Errorf("backups = %d, want none created", len(backups))
	}
}

func TestExecute_LinkWarningReportedOnce(t *testing.T) {
	sourceDir, targetDir, _, _ := setupMemoryMigration(t)

	result, err := Execute(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryCopy})

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := countLinesContaining(result.Actions, "rule.md"); got != 1 {
		t.Errorf("lines mentioning rule.md = %d, want 1: %v", got, result.Actions)
	}
	if got := countLinesContaining(result.Actions, "[info]"); got != 0 {
		t.Errorf("[info] lines = %d, want 0: %v", got, result.Actions)
	}
}

func TestPlan_DryRunDescribesUnmigratedLinks(t *testing.T) {
	sourceDir, targetDir, _, _ := setupMemoryMigration(t)

	actions, _, err := Plan(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryCopy, DryRun: true})

	if err != nil {
		t.Fatal(err)
	}
	all := actionDescs(actions)
	if !strings.Contains(all, `Linked, not migrated: rule.md — "Always ask first"`) {
		t.Errorf("plan lacks the unmigrated-link line:\n%s", all)
	}
	if !strings.Contains(all, "re-run with --include-refs, or with --memory rule.md") {
		t.Errorf("plan lacks the fix hint:\n%s", all)
	}
	if !strings.Contains(all, "Dangling link (matches no memory file): [[missing]]") {
		t.Errorf("plan lacks the dangling-link line:\n%s", all)
	}
}

func TestPlan_HintSuggestsDeeperDepth(t *testing.T) {
	sourceDir, targetDir, sourceProject, _ := setupMemoryMigration(t)
	writeMemoryFile(t, sourceProject, "rule.md", "rule", "Always ask first", "older-session", "See [[deep]].\n")
	writeMemoryFile(t, sourceProject, "deep.md", "deep", "", "older-session", "\n")

	actions, _, err := Plan(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: MemoryCopy, MemoryRefDepth: 1})

	if err != nil {
		t.Fatal(err)
	}
	if all := actionDescs(actions); !strings.Contains(all, "--include-refs-depth 2, or with --memory deep.md") {
		t.Errorf("plan lacks the deeper-depth hint:\n%s", all)
	}
}

func TestPlan_RejectsExtraMemoryWithoutMode(t *testing.T) {
	sourceDir, targetDir, _, _ := setupMemoryMigration(t)

	_, _, errNames := Plan(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryNames: []string{"rule"}})
	_, _, errRefs := Plan(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryRefDepth: 1})
	_, _, errMode := Plan(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir, MemoryMode: "bogus"})

	if errNames == nil || errRefs == nil || errMode == nil {
		t.Errorf("errNames = %v, errRefs = %v, errMode = %v, want all errors", errNames, errRefs, errMode)
	}
}

func TestPlan_NoMemoryModeStillHintsSessionMemories(t *testing.T) {
	sourceDir, targetDir, _, _ := setupMemoryMigration(t)

	actions, _, err := Plan(MigrateOptions{SourceDir: sourceDir, TargetDir: targetDir})

	if err != nil {
		t.Fatal(err)
	}
	last := actions[len(actions)-1]
	if last.Kind != ActionNote || !strings.Contains(last.Desc, "note.md — use --with-memory") {
		t.Errorf("last action = %+v, want the --with-memory hint for note.md", last)
	}
}

func TestRemoveFromMemoryIndex_KeepsLinesBeyondScannerLimit(t *testing.T) {
	dir := t.TempDir()
	long := "- [big](big.md) — " + strings.Repeat("x", 70*1024)
	writeMemoryIndex(t, dir, "# Memory\n- [a](a.md) — a\n"+long+"\n- [b](b.md) — b\n")

	err := removeFromMemoryIndex(filepath.Join(dir, "memory", "MEMORY.md"), []MemoryFile{{Filename: "a.md"}})

	if err != nil {
		t.Fatal(err)
	}
	got := readFileString(t, filepath.Join(dir, "memory", "MEMORY.md"))
	if want := "# Memory\n" + long + "\n- [b](b.md) — b\n"; got != want {
		t.Errorf("index lost content: got %d bytes, want %d", len(got), len(want))
	}
}
