package migrate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/DhilipBinny/claudeorch/internal/fsio"
)

// MemoryFile describes a memory file discovered in a project's memory/ dir.
type MemoryFile struct {
	Filename        string // e.g. "project_tk3_incident_24jul.md"
	Name            string // from frontmatter name field
	Description     string // from frontmatter description
	OriginSessionID string // from metadata.originSessionId
	CrossRefs       []string

	// symlink is set when the directory entry is a symbolic link. Such files
	// are migrated only when the session created them, never by following a
	// link or a --memory name, so a link cannot pull in a file from
	// outside the memory dir.
	symlink bool
}

var (
	crossRefRe = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	// fencedCodeRe and inlineCodeRe match fenced code blocks and code
	// spans, whose [[...]] (such as a shell test) is not a memory link.
	fencedCodeRe = regexp.MustCompile("(?ms)^[ \t]*```.*?^[ \t]*```|^[ \t]*~~~.*?^[ \t]*~~~")
	inlineCodeRe = regexp.MustCompile("``[^\n]*?``|`[^`\n]*`")
)

// memoryIndexName is the per-project index of memory files.
const memoryIndexName = "MEMORY.md"

// DiscoverMemoryFiles scans a project's memory/ dir for .md files whose
// frontmatter originSessionId matches sessionID.
func DiscoverMemoryFiles(projectDir, sessionID string) ([]MemoryFile, error) {
	if sessionID == "" {
		return nil, nil
	}
	all, err := LoadMemoryFiles(projectDir)
	if err != nil {
		return nil, err
	}
	var matched []MemoryFile
	for _, mf := range all {
		if mf.OriginSessionID == sessionID {
			matched = append(matched, mf)
		}
	}
	return matched, nil
}

// LoadMemoryFiles returns every memory file in a project's memory/ dir
// except the MEMORY.md index, sorted by filename. Files without frontmatter
// are included with only Filename and CrossRefs set, so links to them can
// still be resolved by filename.
func LoadMemoryFiles(projectDir string) ([]MemoryFile, error) {
	memDir := filepath.Join(projectDir, "memory")
	entries, err := os.ReadDir(memDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("migrate: read memory dir: %w", err)
	}

	var files []MemoryFile
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".md" || e.Name() == memoryIndexName {
			continue
		}
		path := filepath.Join(memDir, e.Name())
		// Stat follows a symlink: only regular files are read, so a FIFO or a
		// link to a device can never block or exhaust memory.
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		mf, err := parseMemoryFile(path)
		if err != nil {
			continue
		}
		mf.symlink = e.Type()&os.ModeSymlink != 0
		files = append(files, *mf)
	}
	return files, nil
}

func parseMemoryFile(path string) (*MemoryFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	content := string(data)

	mf := &MemoryFile{
		Filename: filepath.Base(path),
	}

	if !strings.HasPrefix(content, "---\n") {
		mf.CrossRefs = extractCrossRefs(content)
		return mf, nil
	}
	endIdx := strings.Index(content[4:], "\n---")
	if endIdx < 0 {
		mf.CrossRefs = extractCrossRefs(content)
		return mf, nil
	}
	frontmatter := content[4 : 4+endIdx]

	for _, line := range strings.Split(frontmatter, "\n") {
		trimmed := strings.TrimSpace(line)
		if k, v, ok := parseYAMLField(trimmed); ok {
			switch k {
			case "name":
				mf.Name = v
			case "description":
				mf.Description = v
			case "originSessionId":
				mf.OriginSessionID = v
			}
		}
	}

	mf.CrossRefs = extractCrossRefs(content[4+endIdx+4:])
	return mf, nil
}

// extractCrossRefs returns the text of the [[...]] links in body, trimmed.
// Links inside ``` or ~~~ fences and `code spans` are ignored, as are links
// with no target, such as [[#heading]] (a link within the same file).
func extractCrossRefs(body string) []string {
	body = fencedCodeRe.ReplaceAllString(body, "")
	body = inlineCodeRe.ReplaceAllString(body, "")
	var refs []string
	for _, m := range crossRefRe.FindAllStringSubmatch(body, -1) {
		if normalizeRef(m[1]) != "" {
			refs = append(refs, strings.TrimSpace(m[1]))
		}
	}
	return refs
}

// normalizeRef drops a link's "|alias" or "#heading" suffix.
func normalizeRef(ref string) string {
	if i := strings.IndexAny(ref, "|#"); i >= 0 {
		ref = ref[:i]
	}
	return strings.TrimSpace(ref)
}

func parseYAMLField(line string) (key, value string, ok bool) {
	idx := strings.Index(line, ":")
	if idx < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:idx])
	value = strings.TrimSpace(line[idx+1:])
	value = strings.Trim(value, "\"'")
	return key, value, key != ""
}

// CopyMemoryFiles copies matched memory files from source to target memory/ dir.
// Creates the target memory/ dir if needed. Returns the list of files that had
// name conflicts and were skipped.
func CopyMemoryFiles(sourceProjectDir, targetProjectDir string, files []MemoryFile) (skipped []string, err error) {
	srcMemDir := filepath.Join(sourceProjectDir, "memory")
	dstMemDir := filepath.Join(targetProjectDir, "memory")
	if err := fsio.EnsureDir(dstMemDir, 0o700); err != nil {
		return nil, fmt.Errorf("migrate: create target memory dir: %w", err)
	}

	for _, mf := range files {
		srcPath := filepath.Join(srcMemDir, mf.Filename)
		dstPath := filepath.Join(dstMemDir, mf.Filename)

		// Lstat, not Stat: a dangling symlink in the target also counts as
		// existing, so a copy can never be written through it.
		if _, err := os.Lstat(dstPath); err == nil {
			skipped = append(skipped, mf.Filename)
			continue
		}

		if err := copyFile(srcPath, dstPath); err != nil {
			return skipped, fmt.Errorf("migrate: copy memory file %s: %w", mf.Filename, err)
		}
	}
	return skipped, nil
}

// MoveMemoryFiles moves matched memory files from source to target memory/ dir.
func MoveMemoryFiles(sourceProjectDir, targetProjectDir string, files []MemoryFile) (skipped []string, err error) {
	srcMemDir := filepath.Join(sourceProjectDir, "memory")
	dstMemDir := filepath.Join(targetProjectDir, "memory")
	if err := fsio.EnsureDir(dstMemDir, 0o700); err != nil {
		return nil, fmt.Errorf("migrate: create target memory dir: %w", err)
	}

	for _, mf := range files {
		srcPath := filepath.Join(srcMemDir, mf.Filename)
		dstPath := filepath.Join(dstMemDir, mf.Filename)

		// Lstat, not Stat: a dangling symlink in the target also counts as
		// existing, so a copy can never be written through it.
		if _, err := os.Lstat(dstPath); err == nil {
			skipped = append(skipped, mf.Filename)
			continue
		}

		if err := os.Rename(srcPath, dstPath); err != nil {
			if cpErr := copyFile(srcPath, dstPath); cpErr != nil {
				return skipped, fmt.Errorf("migrate: move memory file %s: %w", mf.Filename, cpErr)
			}
			if err := os.Remove(srcPath); err != nil {
				return skipped, fmt.Errorf("migrate: remove source memory file %s: %w", mf.Filename, err)
			}
		}
	}
	return skipped, nil
}

func copyFile(src, dst string) error {
	s, err := os.Open(src)
	if err != nil {
		return err
	}
	defer s.Close()

	// O_EXCL and no-follow: never write through a file or symlink that
	// appeared at dst after the caller checked it.
	d, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|openNoFollow, 0o600)
	if err != nil {
		return err
	}

	if _, err := io.Copy(d, s); err != nil {
		d.Close()
		return err
	}
	if err := d.Sync(); err != nil {
		d.Close()
		return err
	}
	return d.Close()
}
