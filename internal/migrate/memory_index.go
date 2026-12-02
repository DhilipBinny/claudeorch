package migrate

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/DhilipBinny/claudeorch/internal/fsio"
)

// MEMORY.md holds one entry per line, written by Claude Code as
// "- [Title](file.md) — description". An entry's file is the destination of
// the line's first markdown link. A line with no link is matched by an
// exact mention of the filename, as plain-text indexes do.

// UpdateMemoryIndex adds entries for added to the target MEMORY.md and
// removes the entries of removedFromSource from the source MEMORY.md.
func UpdateMemoryIndex(sourceProjectDir, targetProjectDir string, added, removedFromSource []MemoryFile) error {
	if len(added) > 0 {
		targetIndex := filepath.Join(targetProjectDir, "memory", memoryIndexName)
		if err := addToMemoryIndex(targetIndex, added); err != nil {
			return fmt.Errorf("migrate: update target MEMORY.md: %w", err)
		}
	}
	if len(removedFromSource) > 0 {
		sourceIndex := filepath.Join(sourceProjectDir, "memory", memoryIndexName)
		if err := removeFromMemoryIndex(sourceIndex, removedFromSource); err != nil {
			return fmt.Errorf("migrate: update source MEMORY.md: %w", err)
		}
	}
	return nil
}

func addToMemoryIndex(indexPath string, files []MemoryFile) error {
	existing := ""
	if data, err := os.ReadFile(indexPath); err == nil {
		existing = string(data)
	}
	lines := strings.Split(existing, "\n")

	var toAdd []string
	for _, mf := range files {
		if anyLineIndexes(lines, mf.Filename) {
			continue
		}
		toAdd = append(toAdd, formatIndexEntry(mf))
	}
	if len(toAdd) == 0 {
		return nil
	}

	content := strings.TrimRight(existing, "\n")
	if content == "" {
		content = "# Memory"
	}
	content += "\n" + strings.Join(toAdd, "\n") + "\n"

	if err := fsio.EnsureDir(filepath.Dir(indexPath), 0o700); err != nil {
		return err
	}
	return fsio.WriteFileAtomic(indexPath, []byte(content), 0o644)
}

func removeFromMemoryIndex(indexPath string, files []MemoryFile) error {
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	// strings.Split, not bufio.Scanner: a line over the scanner's 64 KiB
	// limit would silently truncate the rewritten index.
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if !lineIndexesAny(line, files) {
			kept = append(kept, line)
		}
	}

	result := strings.Join(kept, "\n")
	if !strings.HasSuffix(result, "\n") {
		result += "\n"
	}
	return fsio.WriteFileAtomic(indexPath, []byte(result), 0o644)
}

func anyLineIndexes(lines []string, filename string) bool {
	for _, line := range lines {
		if lineIndexes(line, filename) {
			return true
		}
	}
	return false
}

func lineIndexesAny(line string, files []MemoryFile) bool {
	for _, mf := range files {
		if lineIndexes(line, mf.Filename) {
			return true
		}
	}
	return false
}

// lineIndexes reports whether a MEMORY.md line is the entry for filename.
func lineIndexes(line, filename string) bool {
	rest, ok := afterFirstLink(line)
	if !ok {
		return mentionsFilename(line, filename)
	}
	// Entries written with a raw filename, as earlier versions of this tool
	// and hand-edited indexes do: "](my note.md)" or "](<c#.md>)".
	if strings.HasPrefix(rest, filename+")") || strings.HasPrefix(rest, "<"+filename+">") {
		return true
	}
	target := ""
	if dest, angled, ok := parseLinkDestination(rest); ok {
		target = linkFilename(dest, angled)
	}
	if target == "" {
		// The first link is a URL or unparseable, so it names no memory.
		return mentionsFilename(line, filename)
	}
	return target == filename
}

// indexEntryTarget returns the file that the line's first markdown link
// points to. ok is false when the line has no link. A link to a URL yields
// an empty target.
func indexEntryTarget(line string) (string, bool) {
	rest, ok := afterFirstLink(line)
	if !ok {
		return "", false
	}
	dest, angled, ok := parseLinkDestination(rest)
	if !ok {
		return "", true
	}
	return linkFilename(dest, angled), true
}

// afterFirstLink returns the text after the line's first "](" that is not
// backslash-escaped. ok is false when there is none.
func afterFirstLink(line string) (string, bool) {
	for i := 0; i < len(line); {
		j := strings.Index(line[i:], "](")
		if j < 0 {
			return "", false
		}
		pos := i + j
		i = pos + 2
		backslashes := 0
		for k := pos - 1; k >= 0 && line[k] == '\\'; k-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return line[pos+2:], true
		}
	}
	return "", false
}

// parseLinkDestination reads a CommonMark link destination from the text
// after "](": either <...>, which may contain spaces (angled), or a run of
// non-space characters with balanced parentheses and backslash escapes.
func parseLinkDestination(s string) (dest string, angled, ok bool) {
	s = strings.TrimLeft(s, " \t")
	if strings.HasPrefix(s, "<") {
		end := strings.IndexAny(s[1:], "<>")
		if end < 0 || s[1+end] != '>' {
			return "", false, false
		}
		return s[1 : 1+end], true, true
	}
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
			continue
		case c == ' ' || c == '\t':
			return b.String(), false, b.Len() > 0
		case c == '(':
			depth++
		case c == ')':
			if depth == 0 {
				return b.String(), false, b.Len() > 0
			}
			depth--
		}
		b.WriteByte(c)
	}
	return "", false, false
}

// linkFilename reduces a link destination to the filename it names. In a
// plain destination a fragment or query is dropped and percent-escapes are
// decoded; an angled destination is taken literally. Directories are
// dropped. A URL names no memory file.
func linkFilename(dest string, angled bool) string {
	if strings.Contains(dest, "://") {
		return ""
	}
	if !angled {
		if i := strings.IndexAny(dest, "#?"); i >= 0 {
			dest = dest[:i]
		}
		if decoded, err := url.PathUnescape(dest); err == nil {
			dest = decoded
		}
	}
	if dest == "" {
		return ""
	}
	return filepath.Base(dest)
}

// mentionsFilename reports whether line contains filename as a whole
// token: not preceded or followed by a character that could extend it.
func mentionsFilename(line, filename string) bool {
	for from := 0; from <= len(line)-len(filename); {
		i := strings.Index(line[from:], filename)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(filename)
		if (start == 0 || !isFilenameByte(line[start-1])) && (end == len(line) || !isFilenameByte(line[end])) {
			return true
		}
		from = start + 1
	}
	return false
}

func isFilenameByte(c byte) bool {
	return c == '_' || c == '-' || c == '.' ||
		(c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// formatIndexEntry writes an entry that indexEntryTarget reads back as
// mf.Filename.
func formatIndexEntry(mf MemoryFile) string {
	title := mf.Name
	if title == "" {
		title = strings.TrimSuffix(mf.Filename, ".md")
	}
	title = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(title)
	desc := mf.Description
	if desc == "" {
		desc = "migrated memory"
	}
	return fmt.Sprintf("- [%s](%s) — %s", title, linkDestination(mf.Filename), desc)
}

// linkDestination writes filename as a link destination that parses back
// to filename. Plain names are written as is; names with spaces or other
// special characters are written as <name>, which stays readable; names
// that cannot go inside <...> are percent-encoded.
func linkDestination(filename string) string {
	if !strings.ContainsAny(filename, " \t()<>\\#?%") && !hasControlByte(filename) {
		return filename
	}
	if !strings.ContainsAny(filename, "<>") && !hasControlByte(filename) {
		return "<" + filename + ">"
	}
	var b strings.Builder
	for i := 0; i < len(filename); i++ {
		c := filename[i]
		if c < 0x20 || c == 0x7f || strings.IndexByte(" \t()<>\\#?%", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}
