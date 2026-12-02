package migrate

import (
	"path/filepath"
	"strings"
	"testing"
)

func assertEntryTarget(t *testing.T, line, want string, wantOK bool) {
	t.Helper()
	got, ok := indexEntryTarget(line)
	if got != want || ok != wantOK {
		t.Errorf("indexEntryTarget(%q) = (%q, %v), want (%q, %v)", line, got, ok, want, wantOK)
	}
}

func TestIndexEntryTarget_PlainLink(t *testing.T) {
	assertEntryTarget(t, "- [Rule](rule.md) — always ask", "rule.md", true)
}

func TestIndexEntryTarget_AngleBracketsWithSpace(t *testing.T) {
	assertEntryTarget(t, "- [A](<a b.md>) — x", "a b.md", true)
}

func TestIndexEntryTarget_AngleBrackets(t *testing.T) {
	assertEntryTarget(t, "- [A](<ab.md>)", "ab.md", true)
}

func TestIndexEntryTarget_BalancedParentheses(t *testing.T) {
	assertEntryTarget(t, "- [A](a(1).md) — x", "a(1).md", true)
}

func TestIndexEntryTarget_FragmentAndTitleDropped(t *testing.T) {
	assertEntryTarget(t, `- [A](x.md#sec "Title") — x`, "x.md", true)
}

func TestIndexEntryTarget_SubdirAndPercentEncoding(t *testing.T) {
	assertEntryTarget(t, "- [A](memory/a%20b.md)", "a b.md", true)
}

func TestIndexEntryTarget_URLMatchesNoFile(t *testing.T) {
	assertEntryTarget(t, "- [Docs](https://example.com/rule.md)", "", true)
}

func TestIndexEntryTarget_EscapedBracketInTitle(t *testing.T) {
	assertEntryTarget(t, `- [a\](b)](real.md) — x`, "real.md", true)
}

func TestIndexEntryTarget_NoLink(t *testing.T) {
	assertEntryTarget(t, "- rule.md — plain mention", "", false)
}

func TestLineIndexes_PlainMentionIsWholeToken(t *testing.T) {
	if !lineIndexes("- rule.md — plain mention", "rule.md") {
		t.Error("plain mention of rule.md should index rule.md")
	}
	if lineIndexes("- my_rule.md — other", "rule.md") {
		t.Error("my_rule.md must not index rule.md")
	}
	if lineIndexes("- rule.md.bak — other", "rule.md") {
		t.Error("rule.md.bak must not index rule.md")
	}
}

func TestLineIndexes_OnlyFirstLinkIsTheEntry(t *testing.T) {
	line := "- [A](a.md) — see also [B](b.md)"

	if !lineIndexes(line, "a.md") || lineIndexes(line, "b.md") {
		t.Errorf("line %q should be the entry for a.md only", line)
	}
}

func assertRoundTrip(t *testing.T, mf MemoryFile) {
	t.Helper()
	line := formatIndexEntry(mf)
	if got, ok := indexEntryTarget(line); !ok || got != mf.Filename {
		t.Errorf("formatIndexEntry(%q) = %q, reads back as (%q, %v)", mf.Filename, line, got, ok)
	}
}

func TestFormatIndexEntry_RoundTripsUnusualFilenames(t *testing.T) {
	assertRoundTrip(t, MemoryFile{Filename: "sp ace.md"})
	assertRoundTrip(t, MemoryFile{Filename: "a(1.md"})
	assertRoundTrip(t, MemoryFile{Filename: "x#y?.md"})
	assertRoundTrip(t, MemoryFile{Filename: "100%.md"})
	assertRoundTrip(t, MemoryFile{Filename: "<odd>.md"})
	assertRoundTrip(t, MemoryFile{Filename: "plain.md", Name: `tricky](x.md) \ name`})
}

func TestUpdateMemoryIndex_UnusualFilenameAddedOnceAndRemoved(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	files := []MemoryFile{{Filename: "sp ace.md", Name: "space"}}

	errAdd1 := UpdateMemoryIndex(srcDir, dstDir, files, nil)
	errAdd2 := UpdateMemoryIndex(srcDir, dstDir, files, nil)
	errRemove := UpdateMemoryIndex(dstDir, srcDir, nil, files)

	if errAdd1 != nil || errAdd2 != nil || errRemove != nil {
		t.Fatalf("errors: %v, %v, %v", errAdd1, errAdd2, errRemove)
	}
	if got := readFileString(t, filepath.Join(dstDir, "memory", "MEMORY.md")); got != "# Memory\n" {
		t.Errorf("index after add, add, remove = %q, want only the heading", got)
	}
}

func TestRemoveFromMemoryIndex_HandWrittenEntryForms(t *testing.T) {
	dir := t.TempDir()
	writeMemoryIndex(t, dir, "# Memory\n- [S](<sp ace.md>) — s\n- [P](p(1).md) — p\n- [A](anch.md#top) — a\n- plain.md — p\n- [K](keep.md) — k\n")
	files := []MemoryFile{{Filename: "sp ace.md"}, {Filename: "p(1).md"}, {Filename: "anch.md"}, {Filename: "plain.md"}}

	err := removeFromMemoryIndex(filepath.Join(dir, "memory", "MEMORY.md"), files)

	if err != nil {
		t.Fatal(err)
	}
	if got := readFileString(t, filepath.Join(dir, "memory", "MEMORY.md")); got != "# Memory\n- [K](keep.md) — k\n" {
		t.Errorf("index = %q, want only the heading and keep.md", got)
	}
}

func TestAddToMemoryIndex_RecognisesAngleBracketEntry(t *testing.T) {
	dir := t.TempDir()
	writeMemoryIndex(t, dir, "# Memory\n- [anch](<anch.md>) — existing\n")

	err := addToMemoryIndex(filepath.Join(dir, "memory", "MEMORY.md"), []MemoryFile{{Filename: "anch.md"}})

	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(readFileString(t, filepath.Join(dir, "memory", "MEMORY.md")), "anch.md"); got != 1 {
		t.Errorf("anch.md appears %d times, want 1", got)
	}
}

func TestLineIndexes_RawFilenameEntriesAsWrittenByEarlierVersions(t *testing.T) {
	if !lineIndexes("- [my note](my note.md) — spacey", "my note.md") {
		t.Error(`"](my note.md)" should be the entry for "my note.md"`)
	}
	if !lineIndexes("- [c](c#.md) — hash", "c#.md") {
		t.Error(`"](c#.md)" should be the entry for "c#.md"`)
	}
	if !lineIndexes("- [lit](a%20b.md) — literal percent", "a%20b.md") {
		t.Error(`"](a%20b.md)" should be the entry for a file literally named "a%20b.md"`)
	}
}

func TestLineIndexes_AngledDestinationIsLiteral(t *testing.T) {
	if !lineIndexes("- [c](<c#.md>) — hash", "c#.md") {
		t.Error(`"](<c#.md>)" should be the entry for "c#.md"`)
	}
}

func TestLineIndexes_URLFirstLinkFallsBackToMention(t *testing.T) {
	line := "- foo.md — see [docs](https://example.com/x)"

	if !lineIndexes(line, "foo.md") {
		t.Errorf("line %q should be the entry for foo.md", line)
	}
}

func TestLineIndexes_TitleEndingInBackslash(t *testing.T) {
	line := formatIndexEntry(MemoryFile{Filename: "foo.md", Name: `ends\`, Description: "see [b](bar.md)"})

	if !lineIndexes(line, "foo.md") || lineIndexes(line, "bar.md") {
		t.Errorf("line %q should be the entry for foo.md only", line)
	}
}

func TestFormatIndexEntry_SpacesWrittenReadably(t *testing.T) {
	got := formatIndexEntry(MemoryFile{Filename: "my note.md", Name: "my note", Description: "d"})

	if got != "- [my note](<my note.md>) — d" {
		t.Errorf("entry = %q, want an angle-bracket destination", got)
	}
}

func TestUpdateMemoryIndex_RawEntryNotDuplicatedAndRemoved(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	writeMemoryIndex(t, dstDir, "# Memory\n- [my note](my note.md) — old\n")
	writeMemoryIndex(t, srcDir, "# Memory\n- [my note](my note.md) — old\n- [k](k.md) — k\n")
	files := []MemoryFile{{Filename: "my note.md", Name: "my note"}}

	err := UpdateMemoryIndex(srcDir, dstDir, files, files)

	if err != nil {
		t.Fatal(err)
	}
	if got := readFileString(t, filepath.Join(dstDir, "memory", "MEMORY.md")); got != "# Memory\n- [my note](my note.md) — old\n" {
		t.Errorf("target index = %q, want unchanged (entry already present)", got)
	}
	if got := readFileString(t, filepath.Join(srcDir, "memory", "MEMORY.md")); got != "# Memory\n- [k](k.md) — k\n" {
		t.Errorf("source index = %q, want my note.md removed", got)
	}
}
