package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DhilipBinny/claudeorch/internal/migrate"
)

// setupMigrateCLI seeds one session in a source project whose memory links
// to a memory created by another session. It returns the source and target
// directories.
func setupMigrateCLI(t *testing.T) (sourceDir, targetDir string) {
	t.Helper()
	configHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", configHome)
	t.Setenv("CLAUDEORCH_HOME", t.TempDir())
	sourceDir, targetDir = t.TempDir(), t.TempDir()
	if resolved, err := filepath.EvalSymlinks(sourceDir); err == nil {
		sourceDir = resolved
	}
	if resolved, err := filepath.EvalSymlinks(targetDir); err == nil {
		targetDir = resolved
	}
	sourceProject, err := migrate.ProjectDir(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	sid := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	memDir := filepath.Join(sourceProject, "memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(memDir, "x, y.md"):           "---\nname: xy\ndescription: comma\nmetadata:\n  originSessionId: older\n---\nBody\n",
		filepath.Join(sourceProject, sid+".jsonl"): `{"type":"user","cwd":"` + sourceDir + `"}` + "\n",
		filepath.Join(memDir, "note.md"):           "---\nname: note\ndescription: n\nmetadata:\n  originSessionId: " + sid + "\n---\nSee [[rule]].\n",
		filepath.Join(memDir, "rule.md"):           "---\nname: rule\ndescription: Always ask first\nmetadata:\n  originSessionId: older\n---\nBody\n",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return sourceDir, targetDir
}

func TestSessionMigrate_ExtraMemoryFlagsRequireWithMemory(t *testing.T) {
	sourceDir, targetDir := setupMigrateCLI(t)

	_, errRefs := runRoot(t, "session", "migrate", "--from", sourceDir, "--to", targetDir, "--include-refs", "--dry-run")
	_, errNames := runRoot(t, "session", "migrate", "--from", sourceDir, "--to", targetDir, "--memory", "rule", "--dry-run")

	if errRefs == nil || !strings.Contains(errRefs.Error(), "require --with-memory") {
		t.Errorf("errRefs = %v, want a --with-memory requirement error", errRefs)
	}
	if errNames == nil || !strings.Contains(errNames.Error(), "require --with-memory") {
		t.Errorf("errNames = %v, want a --with-memory requirement error", errNames)
	}
}

func TestSessionMigrate_RefDepthValidation(t *testing.T) {
	sourceDir, targetDir := setupMigrateCLI(t)
	base := []string{"session", "migrate", "--from", sourceDir, "--to", targetDir, "--with-memory", "copy", "--dry-run"}

	_, errNoRefs := runRoot(t, append(base, "--include-refs-depth", "2")...)
	_, errZero := runRoot(t, append(base, "--include-refs", "--include-refs-depth", "0")...)
	_, errHigh := runRoot(t, append(base, "--include-refs", "--include-refs-depth", "11")...)

	if errNoRefs == nil || !strings.Contains(errNoRefs.Error(), "requires --include-refs") {
		t.Errorf("errNoRefs = %v", errNoRefs)
	}
	if errZero == nil || errHigh == nil {
		t.Errorf("errZero = %v, errHigh = %v, want both errors", errZero, errHigh)
	}
}

func TestSessionMigrate_DryRunShowsLinkedMemoryHint(t *testing.T) {
	sourceDir, targetDir := setupMigrateCLI(t)

	out, err := runRoot(t, "session", "migrate", "--from", sourceDir, "--to", targetDir, "--with-memory", "copy", "--dry-run")

	if err != nil {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if !strings.Contains(out, `Linked, not migrated: rule.md — "Always ask first"`) {
		t.Errorf("output lacks the unmigrated-link line:\n%s", out)
	}
	if !strings.Contains(out, "--include-refs, or with --memory rule.md") {
		t.Errorf("output lacks the fix hint:\n%s", out)
	}
}

func TestSessionMigrate_IncludeRefsDryRunPlansCopy(t *testing.T) {
	sourceDir, targetDir := setupMigrateCLI(t)

	out, err := runRoot(t, "session", "migrate", "--from", sourceDir, "--to", targetDir, "--with-memory", "move", "--include-refs", "--dry-run")

	if err != nil {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if !strings.Contains(out, "Move memory file: note.md") || !strings.Contains(out, "Copy memory file: rule.md (not created by this session, so never moved)") {
		t.Errorf("output does not plan move of note.md and copy of rule.md:\n%s", out)
	}
	if strings.Contains(out, "Linked, not migrated") {
		t.Errorf("rule.md is included, so no unmigrated warning expected:\n%s", out)
	}
}

func TestSessionMigrate_MemoryFlagAcceptsQuotedCommaFilename(t *testing.T) {
	sourceDir, targetDir := setupMigrateCLI(t)

	out, err := runRoot(t, "session", "migrate", "--from", sourceDir, "--to", targetDir, "--with-memory", "copy", "--memory", `"x, y.md"`, "--dry-run")

	if err != nil {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if !strings.Contains(out, "Copy memory file: x, y.md (not created by this session, so never moved)") {
		t.Errorf("output does not plan a copy of x, y.md:\n%s", out)
	}
}

func TestSessionMigrate_DryRunStepCountExcludesWarnings(t *testing.T) {
	sourceDir, targetDir := setupMigrateCLI(t)

	out, err := runRoot(t, "session", "migrate", "--from", sourceDir, "--to", targetDir, "--with-memory", "copy", "--dry-run")

	if err != nil {
		t.Fatalf("err = %v\n%s", err, out)
	}
	// Move JSONL, source index, target index, history, copy note.md, MEMORY.md.
	if !strings.Contains(out, "Would perform 6 actions:") {
		t.Errorf("output step count is not 6:\n%s", out)
	}
}
