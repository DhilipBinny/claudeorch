package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const refTestSID = "session-abc"

func filenames(files []MemoryFile) string {
	return strings.Join(memoryFilenames(files), ",")
}

// seedLinkedMemories creates a source project where the session's note
// links to rule, rule links to deep, and note also links to a missing slug.
func seedLinkedMemories(t *testing.T) (source, target string) {
	t.Helper()
	source, target = t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "note.md", "note", "session note", refTestSID, "See [[rule]] and [[missing]].\n")
	writeMemoryFile(t, source, "rule.md", "rule", "a rule", "older-session", "Depends on [[deep]].\n")
	writeMemoryFile(t, source, "deep.md", "deep", "deep fact", "older-session", "Leaf.\n")
	writeMemoryFile(t, source, "unrelated.md", "unrelated", "x", "older-session", "Nothing.\n")
	return source, target
}

func writeRawMemory(t *testing.T, project, filename, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(project, "memory"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "memory", filename), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSelectMemory_DefaultReportsLinksWithoutFollowing(t *testing.T) {
	source, target := seedLinkedMemories(t)

	sel, err := SelectMemory(source, target, refTestSID, nil, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Session); got != "note.md" {
		t.Errorf("Session = %q, want note.md", got)
	}
	if got := filenames(sel.Extra); got != "" {
		t.Errorf("Extra = %q, want none", got)
	}
	if got := filenames(sel.Unmigrated); got != "rule.md" {
		t.Errorf("Unmigrated = %q, want rule.md", got)
	}
	if got := strings.Join(sel.Dangling, ","); got != "missing" {
		t.Errorf("Dangling = %q, want missing", got)
	}
}

func TestSelectMemory_DepthOneFollowsOneLevel(t *testing.T) {
	source, target := seedLinkedMemories(t)

	sel, err := SelectMemory(source, target, refTestSID, nil, 1)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != "rule.md" {
		t.Errorf("Extra = %q, want rule.md", got)
	}
	if got := filenames(sel.Unmigrated); got != "deep.md" {
		t.Errorf("Unmigrated = %q, want deep.md (linked from rule.md)", got)
	}
}

func TestSelectMemory_DepthTwoFollowsTransitiveLinks(t *testing.T) {
	source, target := seedLinkedMemories(t)

	sel, err := SelectMemory(source, target, refTestSID, nil, 2)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != "rule.md,deep.md" {
		t.Errorf("Extra = %q, want rule.md,deep.md", got)
	}
	if got := filenames(sel.Unmigrated); got != "" {
		t.Errorf("Unmigrated = %q, want none", got)
	}
}

func TestSelectMemory_CycleTerminates(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, "[[b]]\n")
	writeMemoryFile(t, source, "b.md", "b", "", "other", "[[a]] [[b]]\n")

	sel, err := SelectMemory(source, target, refTestSID, nil, MaxMemoryRefDepth)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.All()); got != "a.md,b.md" {
		t.Errorf("All = %q, want a.md,b.md", got)
	}
	if got := filenames(sel.Unmigrated) + strings.Join(sel.Dangling, ","); got != "" {
		t.Errorf("unresolved = %q, want none", got)
	}
}

func TestSelectMemory_NamesMatchFilenameOrName(t *testing.T) {
	source, target := seedLinkedMemories(t)

	sel, err := SelectMemory(source, target, refTestSID, []string{"rule", "deep.md", " unrelated ", "", "note"}, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Session); got != "note.md" {
		t.Errorf("Session = %q, want note.md (a named session memory stays in Session)", got)
	}
	if got := filenames(sel.Extra); got != "rule.md,deep.md,unrelated.md" {
		t.Errorf("Extra = %q, want rule.md,deep.md,unrelated.md", got)
	}
}

func TestSelectMemory_UnknownNameIsError(t *testing.T) {
	source, target := seedLinkedMemories(t)

	_, err := SelectMemory(source, target, refTestSID, []string{"rule", "nope", "also-nope"}, 0)

	if err == nil || !strings.Contains(err.Error(), `"nope" matches no memory file; "also-nope" matches no memory file`) {
		t.Errorf("err = %v, want one naming both unknown memories", err)
	}
}

func TestSelectMemory_FilenameWinsOverSameTextName(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeRawMemory(t, source, "notes.md", "plain file\n")
	writeMemoryFile(t, source, "other.md", "notes.md", "", "x", "\n")

	sel, err := SelectMemory(source, target, refTestSID, []string{"notes.md"}, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != "notes.md" {
		t.Errorf("Extra = %q, want notes.md", got)
	}
}

func TestSelectMemory_DuplicateNameIsAmbiguous(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, "[[dup]]\n")
	writeMemoryFile(t, source, "x.md", "dup", "", "o", "\n")
	writeMemoryFile(t, source, "y.md", "dup", "", "o", "\n")

	sel, linkErr := SelectMemory(source, target, refTestSID, nil, 1)
	_, nameErr := SelectMemory(source, target, refTestSID, []string{"dup"}, 0)

	if linkErr != nil {
		t.Fatal(linkErr)
	}
	if got := filenames(sel.Extra); got != "" {
		t.Errorf("Extra = %q, want none (ambiguous link is not followed)", got)
	}
	if got := strings.Join(sel.Ambiguous, ","); got != "dup" {
		t.Errorf("Ambiguous = %q, want dup", got)
	}
	if nameErr == nil || !strings.Contains(nameErr.Error(), "x.md, y.md") {
		t.Errorf("nameErr = %v, want ambiguity error listing x.md, y.md", nameErr)
	}
}

func TestSelectMemory_NamesWithSpecialCharacters(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, "[[C# tips]] [[x, y|label]]\n")
	writeMemoryFile(t, source, "c.md", "C# tips", "", "o", "\n")
	writeMemoryFile(t, source, "xy.md", "x, y", "", "o", "\n")

	sel, err := SelectMemory(source, target, refTestSID, nil, 1)
	named, nameErr := SelectMemory(source, target, refTestSID, []string{"C# tips"}, 0)

	if err != nil || nameErr != nil {
		t.Fatalf("err = %v, nameErr = %v", err, nameErr)
	}
	if got := filenames(sel.Extra); got != "c.md,xy.md" {
		t.Errorf("Extra = %q, want c.md,xy.md", got)
	}
	if got := filenames(named.Extra); got != "c.md" {
		t.Errorf("named Extra = %q, want c.md", got)
	}
}

func TestSelectMemory_LinkResolvableInTargetIsNeitherCopiedNorReported(t *testing.T) {
	source, target := seedLinkedMemories(t)
	writeMemoryFile(t, target, "rule_v2.md", "rule", "a rule", "older-session", "\n")

	sel, err := SelectMemory(source, target, refTestSID, nil, 1)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != "" {
		t.Errorf("Extra = %q, want none (target already has a memory named rule)", got)
	}
	if got := filenames(sel.Unmigrated); got != "" {
		t.Errorf("Unmigrated = %q, want none", got)
	}
}

func TestSelectMemory_ResolvesAliasHeadingAndFilenameLinks(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, "[[b|see b]] [[c#part]] [[plain_file]]\n")
	writeMemoryFile(t, source, "b.md", "b", "", "other", "\n")
	writeMemoryFile(t, source, "c.md", "c", "", "other", "\n")
	writeRawMemory(t, source, "plain_file.md", "no frontmatter\n")

	sel, err := SelectMemory(source, target, refTestSID, nil, 1)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != "b.md,c.md,plain_file.md" {
		t.Errorf("Extra = %q, want b.md,c.md,plain_file.md", got)
	}
	if got := strings.Join(sel.Dangling, ","); got != "" {
		t.Errorf("Dangling = %q, want none", got)
	}
}

func TestSelectMemory_IgnoresLinksInCodeAndToIndex(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	body := "```bash\nif [[ -f x ]]; then echo; fi\n```\nInline `[[ -d y ]]` and [[MEMORY]] and [[MEMORY.md]].\n"
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, body)

	sel, err := SelectMemory(source, target, refTestSID, nil, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sel.Dangling, ","); got != "" {
		t.Errorf("Dangling = %q, want none", got)
	}
}

func TestSelectMemory_SymlinkIsNeverFollowedOrNamed(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, "[[s]]\n")
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(source, "memory", "s.md")); err != nil {
		t.Fatal(err)
	}

	sel, err := SelectMemory(source, target, refTestSID, nil, 1)
	_, nameErr := SelectMemory(source, target, refTestSID, []string{"s"}, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != "" {
		t.Errorf("Extra = %q, want none", got)
	}
	if got := filenames(sel.Symlinked); got != "s.md" {
		t.Errorf("Symlinked = %q, want s.md", got)
	}
	if nameErr == nil || !strings.Contains(nameErr.Error(), "symlink") {
		t.Errorf("nameErr = %v, want symlink refusal", nameErr)
	}
}

func TestSelectMemory_RejectsDepthOutOfRange(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()

	_, errLow := SelectMemory(source, target, refTestSID, nil, -1)
	_, errHigh := SelectMemory(source, target, refTestSID, nil, MaxMemoryRefDepth+1)

	if errLow == nil || errHigh == nil {
		t.Errorf("errLow = %v, errHigh = %v, want both to be errors", errLow, errHigh)
	}
}

func TestDiscoverMemoryFiles_EmptySessionIDMatchesNothing(t *testing.T) {
	dir := t.TempDir()
	writeRawMemory(t, dir, "plain.md", "no frontmatter\n")

	files, err := DiscoverMemoryFiles(dir, "")

	if err != nil || len(files) != 0 {
		t.Errorf("files = %v, err = %v, want none", files, err)
	}
}

func TestIncludeHint_QuotesFilenamesForShellAndCommaList(t *testing.T) {
	files := []MemoryFile{{Filename: "rule.md"}, {Filename: "x, y's.md"}}

	hint := includeHint(files, 0)

	want := `To include them, re-run with --include-refs, or with --memory rule.md --memory '"x, y'\''s.md"'`
	if hint != want {
		t.Errorf("hint =\n%s\nwant\n%s", hint, want)
	}
}

func TestIncludeHint_DepthVariants(t *testing.T) {
	files := []MemoryFile{{Filename: "rule.md"}}

	deeper := includeHint(files, 2)
	atMax := includeHint(files, MaxMemoryRefDepth)

	if deeper != "To include them, re-run with --include-refs-depth 3, or with --memory rule.md" {
		t.Errorf("deeper = %q", deeper)
	}
	if atMax != "To include them, re-run with --memory rule.md" {
		t.Errorf("atMax = %q", atMax)
	}
}

func TestSelectMemory_NamingSessionMemoryIsNoOp(t *testing.T) {
	source, target := seedLinkedMemories(t)

	sel, err := SelectMemory(source, target, refTestSID, []string{"note.md"}, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Session) + "|" + filenames(sel.Extra); got != "note.md|" {
		t.Errorf("Session|Extra = %q, want note.md|", got)
	}
}

func TestSelectMemory_FilenameWithSurroundingSpace(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeRawMemory(t, source, " lead.md", "plain\n")

	sel, err := SelectMemory(source, target, refTestSID, []string{" lead.md"}, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(sel.Extra); got != " lead.md" {
		t.Errorf("Extra = %q, want \" lead.md\"", got)
	}
}

func TestSelectMemory_SelfLinksIgnoredAndAliasesCountedOnce(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeMemoryFile(t, source, "a.md", "a", "", refTestSID, "[[#top]] [[|x]] [[gone]] [[gone|again]] ``[[dbl]]``\n~~~\n[[fenced]]\n~~~\n")

	sel, err := SelectMemory(source, target, refTestSID, nil, 0)

	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sel.Dangling, ","); got != "gone" {
		t.Errorf("Dangling = %q, want gone", got)
	}
}
