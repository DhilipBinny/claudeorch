# Commands reference

Full reference for every `claudeorch` subcommand. For a short description run `claudeorch <command> --help` — this file exists for browsing before installation.

## Global flags

| Flag | Effect |
|---|---|
| `--debug` | Verbose structured logs to stderr + `~/.claudeorch/log/claudeorch.log`. Tokens are redacted. Also enabled by `CLAUDEORCH_DEBUG=1`. |
| `--json` | Machine-readable output (where applicable, e.g. `list --json`). |
| `--no-color` | Disable ANSI colors. Also honors `NO_COLOR` env var and piped stdout. |
| `--force` | Override safety gates (swap with running sessions, remove active profile, etc.). Prints a warning. |
| `--version` | Print version + commit + build date. |
| `--help` | Command-specific help. |

## Profile management

### `claudeorch add [name]`

Snapshot the currently-active Claude Code credentials as a named profile. Reads `~/.claude/.credentials.json` and `~/.claude.json`, writes a copy under `~/.claudeorch/profiles/<name>/` at `0600`, and marks the new profile active in `store.json`.

**Golden rule:** run this BEFORE `claude /logout` or a re-`login`, or the tokens are gone.

**Name argument:**
- Provided → used literally, validated against `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`.
- Omitted on a TTY → interactive prompt, defaults to the email local-part.
- Omitted on a non-TTY → email prefix is used with `-N` suffix for collision.

**Duplicate detection:**
- Same `(email, org_uuid)` already saved under the SAME name → refresh-in-place (updates creds).
- Same identity saved under a DIFFERENT name → refuses with a clear error (suggests `claude /logout` + `/login` as a different account first).

### `claudeorch list`

Table of every saved profile with live 5H + 7D usage bars fetched from `api.anthropic.com/api/oauth/usage`. One HTTP request per profile.

**Flags:**
- `--no-usage` skip the API calls (instant, shows `-` in usage columns).
- `--json` emit JSON instead of the table.

Columns: profile name, email, organization, 5H bar + % + reset, 7D bar + % + reset, status (active / needs-reauth).

### `claudeorch status`

"Right now" dashboard for the active profile:
- Active profile name + email
- 5H + 7D usage bars for the active profile (one API call)
- Running Claude sessions (terminal + IDE), each tagged with the profile it's using
- Footer teasing `list` when other profiles exist

**Flags:**
- `--no-usage` skip the API call.

### `claudeorch rename <old> <new>`

Rename a profile. Validates the new name, moves `profiles/<old>/` to `profiles/<new>/`, also moves `isolate/<old>/` to `isolate/<new>/` if it exists, and updates the active pointer if needed.

### `claudeorch remove <name>`

Delete a profile. Zero-overwrites every credential file in `profiles/<name>/` before unlinking, then removes the directory. Also wipes `isolate/<name>/` if present.

Refuses to remove the active profile unless `--force`.

## Switching

### `claudeorch swap <name>`

Atomically replace `~/.claude/.credentials.json` + `~/.claude.json` with the saved profile. See [ARCHITECTURE.md → Swap](ARCHITECTURE.md#swap-atomic-two-file-replacement) for the full algorithm.

Refuses with exit code **2** when any Claude session is running, unless `--force` is passed (prints a visible warning). Exit code 2 is distinct from exit 1 (generic error) so scripts can differentiate "not safe right now" from "actually broken."

### `claudeorch launch <name> [-- claude-args...]`

Materialize a per-profile isolate directory at `~/.claudeorch/isolate/<name>/` and `exec` `claude` with `CLAUDE_CONFIG_DIR` pointed at it. Use it to run different accounts side by side in separate terminals.

A profile can be launched **any number of times, from any folder**, like plain `claude`. All launches of one profile share the same isolate directory and so the same credentials file. Credentials are copied in from the profile only when the isolate has none or the profile's are strictly fresher, and `.claude.json` is copied only when it is absent or the credentials were just replaced. A launch also leaves an isolate alone when a running session already owns it but has no credentials file (macOS Claude Code deletes it once the login is in the Keychain).

Two cases are refused, because they would hold one refresh token in two places (override with `claudeorch --force launch <name>`):
- the profile's tokens are live in `~/.claude/` (e.g. after `swap`);
- the profile is running in an isolate session **and** is also live in `~/.claude/`.

**Flags** (must come **before** the profile name; everything after it goes to `claude`):
- `--cwd <dir>` start `claude` in `<dir>` instead of the current directory.
- `--isolated` skip the shared-content symlinks (no `CLAUDE.md`, `projects/`, etc. linked from `~/.claude/`). Full isolation.

`--force` and `--isolated` written after the profile name are rejected with a hint rather than silently passed to `claude`. Other flags after the name, including ones claudeorch also defines such as `--debug` and `--json`, go to `claude`.

**Pass-through:** arguments after the profile name go straight to `claude`. A `--` directly after the name is consumed (it only marks where claudeorch's flags end); a later `--` is passed through:
```bash
claudeorch launch work -- --dangerously-skip-permissions
```

## Token management

### `claudeorch refresh <name>`

Exchange the profile's refresh token for a new access + refresh token pair via Anthropic's OAuth endpoint. Writes the rotated tokens back to the profile atomically; if the profile is active, also syncs `~/.claude/.credentials.json` and the isolate copy (if any).

Refuses to refresh the active profile unless `--force` (the rotation invalidates the old token, which may break running sessions).

**Errors:**
- `invalid_grant` (refresh token expired or revoked) → marks `needs_reauth: true` on the profile, exits 1, instructs the user to `claude /login` and re-add.
- 5xx / network → returns a wrapped `ErrNetwork`.

## Session migration

### `claudeorch session migrate --from <dir> --to <dir>`

Move a session so that `/resume` in the target directory picks it up. `--session` takes a full ID, an ID prefix or a summary substring (default: most recent). `--dry-run` shows every planned step.

**Memory files:**
- `--with-memory copy|move` — include the memory files the session created (matched by frontmatter `originSessionId`). The target `MEMORY.md` gets their entries; on `move`, the source `MEMORY.md` loses the entries of files actually moved.
- `--include-refs` — also include memories that the migrated memories link to with `[[...]]`. One level by default; `--include-refs-depth N` follows up to `N` levels (max `10`). Cycles are handled.
- `--memory a,b` — also include the named memories, whichever session created them. A name that matches no file, or several, is an error before anything changes. Quote a filename that contains a comma: `--memory '"x, y.md"'`.

A link or name matches a memory's exact filename first, then its frontmatter `name`, then its filename without `.md`; a `|alias` or `#heading` suffix is ignored. `[[...]]` inside a ```` ``` ```` or `~~~` fenced block or a `code span` is not a link (indented code blocks are still scanned).

A `MEMORY.md` line is the entry for the file its first markdown link points to. Raw filenames such as `](my note.md)`, `<...>` destinations, `#anchors`, titles and `%20`-style escapes are all understood. A line whose first link is a web URL, or that has no link, is the entry for a filename it mentions as a whole word. New entries for filenames with spaces or special characters are written as `[Title](<my note.md>)`.

Both extra options require `--with-memory`. Memories they add are always **copied**, even with `move`, because other sessions in the source project may rely on them. A file that already exists in the target is skipped, and a link that already resolves in the target is not followed. Symlinked memory files are never followed or selected by name.

Links are not followed by default, since a linked memory may hold details that should not spread to another project. Instead, a dry run lists each linked memory that would be left behind, with its description and the exact flags that would include it, and reports ambiguous links and links that match no memory file separately. A real run prints the same problems once, as warnings.

## Session backups

`claudeorch session migrate` writes a backup to `~/.claude/backups/migration-<session>-<unix-ts>/` before changing anything. Each one holds pre-migration copies of the session log, `history.jsonl`, session indexes and `MEMORY.md` files, so long sessions can make these large.

**Automatic retention:** after every successful migration, backups older than 30 days are pruned, always keeping the 10 newest. A burst of recent migrations is never pruned until it ages out. `session migrate --dry-run` lists any backups this would delete.

### `claudeorch session backups [list]`

List migration backups, newest first, with date, file count and size.

### `claudeorch session backups prune`

Delete backups beyond the newest `--keep`. Shows the exact list first and only ever deletes what was shown.

**Flags:**
- `--keep N` — newest backups to always keep (default `10`; `0` allowed).
- `--older-than-days N` — only prune backups older than N days (default `0` = no age limit, max `36500`).
- `--dry-run` — show what would be deleted.
- `--yes` — skip the confirmation prompt (required when stdin is not a terminal).

A backup is renamed to `.pruning-<name>` before anything is overwritten, so an interrupted or failed removal never leaves a zeroed directory that still looks restorable; the next prune finishes it. Only `migration-*` directories are touched; Claude Code's own files in `~/.claude/backups/` are left alone. Backups with no parseable timestamp are never pruned. Files are zero-overwritten before deletion (hard-linked files are only unlinked). This is best-effort: copy-on-write filesystems (APFS, Btrfs, ZFS), SSDs and snapshots may retain the old data — full-disk encryption (FileVault, LUKS) is the reliable protection.

## Diagnostics

### `claudeorch doctor`

Runs a set of health checks:

- `~/.claudeorch/` permissions (`0700`)
- `store.json` parses and schema version matches
- Each profile directory + credentials at `0700` / `0600`
- `claude --version` responsive (2s timeout)
- Stale session files (dead PIDs in `~/.claude/sessions/`)
- OAuth token expiry per profile
- Orphaned `.pre-swap` backup files
- `~/.claudeorch/locks/.lock` status

**Flags:**
- `--fix` repair fixable issues (chmod permissions, remove stale PID session files, clean orphan tmp-swap dirs).

Doctor is non-destructive by default.

## Statusline

### `claudeorch statusline`

Reads Claude Code's statusLine JSON on stdin, writes a colored line with the active profile indicator. Invoked automatically by Claude on every prompt refresh; not meant to be run manually.

### `claudeorch statusline install`

Writes a `statusLine` entry to `~/.claude/settings.json` pointing to the installed `claudeorch statusline` command. Uses the absolute binary path so it survives `$PATH` changes.

**Flags:**
- `--uninstall` remove the entry (only if it's ours — foreign statusLines are left alone).

## Lifecycle

### `claudeorch upgrade`

Self-update the running binary to the latest GitHub release. Fetches the latest tag, downloads the matching binary with a live progress bar (visible bar + size + speed + ETA), verifies SHA-256, and atomically replaces the running binary via POSIX rename-in-place.

**Flags:**
- `--check` dry-run: report current + latest versions without installing.
- `--to VERSION` pin to a specific tag (e.g. `--to v0.1.0`).

### `claudeorch purge`

Wipe all `claudeorch` state:
- Zero-overwrite every credential file under `~/.claudeorch/`
- Remove the entire `~/.claudeorch/` directory

`~/.claude/` is never touched (use `claudeorch session backups prune` for migration backups). Requires interactive confirmation (`type "purge" to confirm`) unless `--force --yes` is given.

### `claudeorch uninstall`

Nuclear option. Prints a pre-flight identity summary (which account is live, which profiles will be destroyed), requires `type "uninstall"` confirmation, then:

1. Zero-overwrites + removes `~/.claudeorch/`
2. Removes the `statusLine` entry from `~/.claude/settings.json` (only if it's ours)
3. Removes the binary itself (via POSIX rename-over-running — the kernel holds the inode until exit)

**Flags:**
- `--yes` skip confirmation (required on non-TTY).
- `--keep-binary` only remove state + statusline; keep the binary installed.
- `--keep-state` only remove the binary; keep `~/.claudeorch/` and statusline.

Both `--keep-binary` and `--keep-state` together is rejected as a no-op.

If `statusLine` cleanup fails AND we're about to remove the binary, uninstall aborts BEFORE state removal — otherwise Claude Code's settings.json would point at a dead path.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Generic error (bad input, failed operation, parse error) |
| 2 | Safety refusal (swap / remove / refresh blocked by running session) |
