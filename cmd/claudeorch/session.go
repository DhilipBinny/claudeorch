package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/DhilipBinny/claudeorch/internal/migrate"
	"github.com/DhilipBinny/claudeorch/internal/ui"
	"github.com/spf13/cobra"
)

func init() {
	registerSubcommand(func(root *cobra.Command) {
		root.AddCommand(newSessionCmd())
	})
}

func newSessionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "Manage Claude Code sessions (list, migrate, backups).",
		Long: `Discover, migrate, and manage Claude Code sessions stored in ~/.claude/projects/.

Session migration moves a session from one project directory to another
so that '/resume' in the new directory picks it up. All modifications
are backed up before execution.`,
	}
	cmd.AddCommand(newSessionListCmd())
	cmd.AddCommand(newSessionMigrateCmd())
	cmd.AddCommand(newSessionBackupsCmd())
	cmd.AddCommand(newSessionRestoreCmd())
	return cmd
}

func newSessionListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "list <directory>",
		Short:         "List all Claude Code sessions for a directory.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSessionList(cmd, args[0])
		},
	}
	return cmd
}

func runSessionList(cmd *cobra.Command, dir string) error {
	ui.Init(NoColor())

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}

	projectDir, err := migrate.ProjectDir(absDir)
	if err != nil {
		return err
	}

	if _, err := os.Stat(projectDir); os.IsNotExist(err) {
		fmt.Fprintf(cmd.OutOrStdout(), "No Claude project found for: %s\n", absDir)
		fmt.Fprintf(cmd.OutOrStdout(), "  (looked for: %s)\n", projectDir)
		return nil
	}

	sessions, err := migrate.DiscoverSessions(projectDir)
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()

	if len(sessions) == 0 {
		fmt.Fprintf(out, "No sessions found in: %s\n", absDir)
		return nil
	}

	fmt.Fprintf(out, "\nSessions for: %s\n", absDir)
	fmt.Fprintf(out, "Project dir:  %s\n", projectDir)
	fmt.Fprintf(out, "%s\n", dashLine(90))
	fmt.Fprintf(out, "%-4s %-40s %-22s %s\n", "#", "Session ID", "Modified", "Summary/Prompt")
	fmt.Fprintf(out, "%s\n", dashLine(90))

	for i, s := range sessions {
		modified := s.Modified
		if len(modified) > 19 {
			modified = modified[:19]
		}
		label := s.Summary
		if label == "" {
			label = s.FirstPrompt
		}
		if len(label) > 60 {
			label = label[:57] + "..."
		}
		sizeStr := ""
		if s.JSONLSize > 0 {
			sizeMB := float64(s.JSONLSize) / (1024 * 1024)
			sizeStr = fmt.Sprintf(" (%.1fMB)", sizeMB)
		}
		fmt.Fprintf(out, "%-4d %-40s %-22s %s%s\n", i+1, s.SessionID, modified, label, sizeStr)
	}

	fmt.Fprintf(out, "%s\n", dashLine(90))
	fmt.Fprintf(out, "Total: %d session(s)\n\n", len(sessions))
	return nil
}

// migrateFlags holds the parsed flags of 'session migrate'.
type migrateFlags struct {
	sourceDir   string
	targetDir   string
	sessionID   string
	dryRun      bool
	withMemory  string
	includeRefs bool
	refDepth    int
	memoryNames []string
}

// options validates the flags and converts them to migrate options; the
// source and target directories are resolved later.
func (f *migrateFlags) options(cmd *cobra.Command) (migrate.MigrateOptions, error) {
	memMode, err := parseMemoryMode(f.withMemory)
	if err != nil {
		return migrate.MigrateOptions{}, err
	}
	depth, err := resolveRefDepth(cmd, f.includeRefs, f.refDepth)
	if err != nil {
		return migrate.MigrateOptions{}, err
	}
	if memMode == migrate.MemoryNone && (f.includeRefs || len(f.memoryNames) > 0) {
		return migrate.MigrateOptions{}, fmt.Errorf("--include-refs and --memory require --with-memory copy or --with-memory move")
	}
	return migrate.MigrateOptions{
		SessionID:      f.sessionID,
		DryRun:         f.dryRun,
		MemoryMode:     memMode,
		MemoryNames:    f.memoryNames,
		MemoryRefDepth: depth,
	}, nil
}

func newSessionMigrateCmd() *cobra.Command {
	f := &migrateFlags{}
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Migrate a session from one project directory to another.",
		Long: `Migrate a Claude Code session so that '/resume' works in the new directory.

Creates a backup before any changes. The JSONL conversation log is moved
with all 'cwd' fields rewritten to the new directory. Session indexes and
history.jsonl are updated accordingly.

The --session flag accepts a full session ID, an ID prefix, or a
case-insensitive substring of the session name/summary.

Use --with-memory to include memory files that were created by the session:
  --with-memory copy   Copy memory files to target (source keeps originals)
  --with-memory move   Move memory files to target (removed from source)

Memory files are matched by their frontmatter originSessionId field.
The target MEMORY.md index is updated, and on 'move' the source index too.

Memories the session did not create can be added with --with-memory:
  --include-refs        Also copy memories that the migrated memories link
                        to with [[slug]] (one level; see --include-refs-depth)
  --memory a,b          Also copy the named memories (filename or
                        frontmatter name)

These extra memories are always copied, never moved, because other sessions
in the source project may rely on them. Links are not followed by default:
a linked memory may hold details that should not spread to another project.
A dry run lists linked memories that would be left behind.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts, err := f.options(cmd)
			if err != nil {
				return err
			}
			return runSessionMigrate(cmd, f.sourceDir, f.targetDir, opts)
		},
	}
	cmd.Flags().StringVar(&f.sourceDir, "from", "", "source project directory (required)")
	cmd.Flags().StringVar(&f.targetDir, "to", "", "target project directory (required)")
	cmd.Flags().StringVar(&f.sessionID, "session", "", "session ID, ID prefix, or name substring (default: most recent)")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "show what would be done without doing it")
	cmd.Flags().StringVar(&f.withMemory, "with-memory", "", "migrate memory files: 'copy' or 'move'")
	cmd.Flags().BoolVar(&f.includeRefs, "include-refs", false, "also copy memories linked with [[slug]] from migrated memories")
	cmd.Flags().IntVar(&f.refDepth, "include-refs-depth", 1, "levels of [[slug]] links to follow with --include-refs")
	cmd.Flags().StringSliceVar(&f.memoryNames, "memory", nil, "also copy these memories (filename or name, comma-separated)")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func parseMemoryMode(s string) (migrate.MemoryMode, error) {
	switch s {
	case "":
		return migrate.MemoryNone, nil
	case "copy":
		return migrate.MemoryCopy, nil
	case "move":
		return migrate.MemoryMove, nil
	default:
		return "", fmt.Errorf("invalid --with-memory value %q: must be 'copy' or 'move'", s)
	}
}

// resolveRefDepth returns how many levels of memory links to follow: 0
// without --include-refs, otherwise --include-refs-depth.
func resolveRefDepth(cmd *cobra.Command, includeRefs bool, depth int) (int, error) {
	if !includeRefs {
		if cmd.Flags().Changed("include-refs-depth") {
			return 0, fmt.Errorf("--include-refs-depth requires --include-refs")
		}
		return 0, nil
	}
	if depth < 1 || depth > migrate.MaxMemoryRefDepth {
		return 0, fmt.Errorf("--include-refs-depth must be between 1 and %d, got %d", migrate.MaxMemoryRefDepth, depth)
	}
	return depth, nil
}

func runSessionMigrate(cmd *cobra.Command, sourceDir, targetDir string, opts migrate.MigrateOptions) error {
	ui.Init(NoColor())

	absSource, err := filepath.Abs(sourceDir)
	if err != nil {
		return fmt.Errorf("resolve source path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(absSource); err == nil {
		absSource = resolved
	}
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("resolve target path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = resolved
	}

	if absSource == absTarget {
		return fmt.Errorf("source and target directories are the same: %s", absSource)
	}

	opts.SourceDir = absSource
	opts.TargetDir = absTarget

	out := cmd.OutOrStdout()

	if opts.DryRun {
		actions, session, err := migrate.Plan(opts)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\n[DRY RUN] Session: %s\n", session.SessionID)
		label := session.Summary
		if label == "" {
			label = session.FirstPrompt
		}
		if len(label) > 80 {
			label = label[:77] + "..."
		}
		fmt.Fprintf(out, "  Summary: %s\n", label)
		fmt.Fprintf(out, "  From:    %s\n", absSource)
		fmt.Fprintf(out, "  To:      %s\n\n", absTarget)
		fmt.Fprintf(out, "Would perform %d actions:\n", countSteps(actions))
		for _, a := range actions {
			fmt.Fprintf(out, "  %s\n", a.Desc)
		}
		printPlannedAutoPrune(out)
		fmt.Fprintf(out, "\nRe-run without --dry-run to execute.\n\n")
		return nil
	}

	result, err := migrate.Execute(opts)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "\nMigrating session: %s\n", result.SessionID)
	fmt.Fprintf(out, "  From: %s\n", absSource)
	fmt.Fprintf(out, "  To:   %s\n\n", absTarget)
	fmt.Fprintf(out, "Backup: %s\n\n", result.BackupDir)

	for _, a := range result.Actions {
		fmt.Fprintf(out, "  %s\n", a)
	}

	fmt.Fprintf(out, "\nMigration complete!\n")
	fmt.Fprintf(out, "Run 'claude' in %s and use /resume to continue this session.\n\n", absTarget)
	return nil
}

// countSteps counts planned actions, excluding link warnings, which are
// reports rather than steps.
func countSteps(actions []migrate.Action) int {
	n := 0
	for _, a := range actions {
		if a.Kind != migrate.ActionMemoryLinkWarning {
			n++
		}
	}
	return n
}

func newSessionRestoreCmd() *cobra.Command {
	return &cobra.Command{
		Use:           "restore <backup-dir>",
		Short:         "Show restore instructions for a backup.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSessionRestore(cmd, args[0])
		},
	}
}

func runSessionRestore(cmd *cobra.Command, backupDir string) error {
	absDir, err := filepath.Abs(backupDir)
	if err != nil {
		return fmt.Errorf("resolve backup path: %w", err)
	}

	if _, err := os.Stat(absDir); os.IsNotExist(err) {
		return fmt.Errorf("backup directory not found: %s", absDir)
	}

	files, err := migrate.RestoreInfo(absDir)
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Backup contents:\n")
	for _, f := range files {
		fmt.Fprintf(out, "  %s\n", f)
	}
	fmt.Fprintf(out, "\nTo restore manually, copy .bak files back to their original locations.\n")
	fmt.Fprintf(out, "The backup filenames indicate where they came from.\n")
	return nil
}

func dashLine(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '-'
	}
	return string(b)
}
