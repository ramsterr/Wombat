# Changelog

All notable changes to Wombat are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[semantic versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- **Streaming no longer exhausts the TUI heap.** Each streamed delta used to
  re-parse the whole assistant message and rebuild every block for it, which
  stalled the frame loop and then aborted the Node frontend with
  `JavaScript heap out of memory`. Deltas are now batched (at most one store
  write per 33 ms) and unchanged markdown blocks keep their identity, so a
  message is reconciled instead of recreated. A fast provider streaming a
  table-heavy message holds a flat heap instead of climbing to the limit.
  Clearing the transcript drops buffered deltas, so a partial reply cannot
  reappear after `/clear`.
- **Table cells no longer duplicate words when they wrap.** `wrapCell` emitted
  the overflowing word on both lines; it now closes the line at the break and
  carries the overflow to the next one.
- **The terminal is restored when the UI dies.** The frontend resets the tty on
  uncaught errors and termination signals, and the Go parent writes the
  undo sequences and restores the saved termios state if the Node child is
  killed, so the shell prompt is no longer buried under raw escape output.

## [0.3.0] — 2026-12-27

### Added

- **Solo tool profile.** `tool_profile solo` / `wombat run --profile solo` is
  the lean four-tool loop: read, bash, edit, and write. It removes the todo
  list, capability loading, job tools, the question tool, apply_patch, MCP
  tools, and the visual hand-off. It uses a short system prompt and trims
  stale reasoning by default, so less context is replayed each turn.
- **Multi-edit in one call.** `edit` now accepts an `edits[]` array of
  disjoint exact replacements matched against the original file. Several
  changes cost one model call instead of several. Single
  `old_string`/`new_string` edits keep the existing fuzzy matching.
- **TUI power modes.** `/power max|zen` is the first slash-palette entry.
  `max` is the current Wombat default: full tools and your existing config.
  `zen` is the solo loop: four tools, short prompt, no plan/todos, no
  subagents, no visual hand-off, and reasoning trimming. The choice is stored
  per session, survives resume, and shows as `MAX` or `ZEN` in the footer.
  Switching rebuilds the agent and is blocked during a streaming run.

### Fixed

- **The README installer reports a real version and the current interface.**
  `update.sh` built a shallow clone that carried no tags, so `go build` stamped
  the binary `v0.0.0-<date>-<sha>` and `wombat version` printed `0.0.0-...`.
  The script now fetches the tags and stamps the next patch as `<version>-dev`
  with the commit and date, so a build from `main` reports for example
  `0.2.7-dev (275666a, 2026-12-19T01:42:45+05:30)`. A pseudo-version from a
  tagless clone no longer shows as `0.0.0`.
- **An installed UI bundle wins over a checkout's copy.** `wombat` looked for
  `tui/dist/app.mjs` in the working directory before `~/.wombat/ui/app.mjs`,
  so a fresh binary started inside a checkout opened that checkout's stale
  frontend. The installed bundle is now used unless the binary itself sits
  beside a `tui/` directory.
- **The Homebrew formula builds current `main`.** The tap pinned the 0.2.6
  release, whose binary opened the classic interface, so `brew install wombat`
  never got the opentui UI. `Formula/wombat.rb` now pins `update.sh` at the
  release commit, runs it during `brew install`, and installs the binary plus
  the built frontend under `share/wombat`; `wombat` finds the UI beside its
  binary. `update.sh` accepts `WOMBAT_BIN_DIR`, `WOMBAT_HOME`, and
  `WOMBAT_SKIP_PATH_CHECK=1` for such prefix installs, and still warns when an
  old `/opt/homebrew/bin/wombat` copy shadows `~/.local/bin/wombat`.
- **Compaction now counts the tokens it is trying to remove.** The split that
  chooses the verbatim tail used only message content, while the context
  report also counts reasoning, tool-call arguments, and attachments. A
  reasoning-heavy session could therefore summarize and still report almost
  no reduction. Both paths now share one accounting, and a summary that
  reclaims less than 5% (minimum 1000 tokens) is treated as ineffective and
  not retried until the history grows. Successful compactions emit a
  `compact` trace event with the before/after counts.
- **`/power` in the opentui bridge.** The command was listed in the palette
  but the Go bridge returned `unknown command`. It now switches max/zen,
  persists the choice in session metadata, rebuilds the agent, and reports the
  profile in bridge state and the footer.

### Removed

- **The classic Bubble Tea TUI is gone.** `internal/tui` (34 files, ~12k lines)
  is deleted, along with the `bubbletea`, `bubbles`, and `lipgloss`
  dependencies. The opentui frontend is the only UI. The bridge still serves
  the theme catalog (now `internal/theme/catalog.json`) and the branch label
  (`internal/cli/gitbranch.go`), so `/theme` and the footer are unchanged.
- **The hard-coded bash search-scope guard.** `find`, `grep`, `ls`, `du`,
  `tree`, `mdfind`, and `locate` commands are no longer rejected with a hard
  error when they name a path outside the workspace. The guard had no config
  override, rejected legitimate commands whose arguments merely looked like
  paths (for example `grep "/api/v1" file.go`), and was inconsistent with the
  read, glob, grep, and other shell paths that were already unrestricted.
  Workspace write checks and the permission classes are unchanged.

### Changed

- **Lean minimal is the default tool profile.** The default now includes
  apply_patch and background job output/kill but not verification, web, LSP,
  image search, or orchestration tools. Optional capabilities load through
  `tool_search` + `request_capability`; orchestration remains an explicit
  profile/config choice.
- **Verification pass guard.** `max_verify_calls` (default 2) bounds
  `verify`/`run_checks` after the last real change. Once a check passes,
  further checks are refused until the workspace changes; a no-project-checks
  result also stops the loop.
- **Artifact inspection guard.** `max_inspect_calls` (default 8) bounds
  read-only bash/read inspections after a PDF/image/video artifact is produced.
  A real mutation resets the count, so fixing a failed check still works.
- **Cost-aware, frontier-oriented compaction.** `compact_at` sets a token
  ceiling independent of the model window (default 150k), `compact_auto` can disable the
  automatic pass, and `compact_summary_tokens` raises the handoff beyond the
  old 2k cap. The summarizer now sees a much less clipped transcript, keeps a
  durable file trail across the summary, can precompute a background summary,
  uses a provider `Compactor` when available, and recovers from a context
  overflow before dropping exchanges. `/compact <focus>` guides the summary.
  `compact_policy adaptive` is an opt-in bounded policy that moves the
  threshold with measured input, cache hit rate, growth, and remaining token
  budget; `fixed` remains the default.
- **Cache-stable system prompts.** The todo list no longer rides in the
  system prompt, which used to change every step and defeat provider prompt
  caching. Volatile state now travels as a trailing `[Task state]` message,
  so the system prompt and tool schemas stay byte-stable for a whole run
  and cached prefixes survive.
- **Token accounting calibrated against the provider.** The heuristic
  estimate now folds the provider's measured input tokens back in as a
  running correction factor, so compaction triggers track reality instead
  of a chars-per-token guess.
- **Masking-first compaction.** Old tool outputs are elided with a stub
  that says how to re-run the call (`re-run bash {"command":…}`) instead of
  being dropped, failure output stays verbatim, and the verbatim/protect
  budgets scale with the context window. The summarizer became a
  structured last resort with fixed headings (goal, decisions, failures,
  todos), optionally on a cheaper `compact_model`.
- **Silent turn-level retries.** Retries after provider backoff exhaustion
  no longer append a network-error note to the transcript; they back off
  exponentially with jitter, respect `Retry-After`, and are capped at 30s.

### Added

- **PDF/LaTeX artifact detection.** `pdflatex`, `xelatex`, `lualatex`,
  `latexmk`, `tectonic`, `typst compile`, `weasyprint`, `wkhtmltopdf`,
  `ps2pdf`, `groff`, and `pandoc -o` are treated as workspace mutations, and
  the expected `.pdf` output is used for the per-artifact attempt budget.
- **General run and artifact budgets.** `max_steps` and `token_budget` cap the
  lead run; `max_attempts` refuses a fourth generation of the same media
  artifact and tells the model to settle; `max_tool_calls.<tool>` caps a
  specific tool. This is the general convergence guard against long
  regenerate-until-perfect loops.
- **Memory-safe image ingestion.** Every image path (read, browser screenshots,
  image search, MCP images, and user attachments) now goes through one bounded
  preparer: header dimension/decoded-byte checks, serialized decode/resize,
  downscaling, and a payload budget. Large screenshots fall back to the
  viewport when a full-page capture cannot be decoded safely.
- **Width-aware TUI tables.** Markdown tables now use the transcript width,
  wrap cells into multiple lines, keep borders aligned, and fall back to a
  stacked layout when columns would be too cramped.
- **Claude Code as a provider.** `wombat setup` now offers `claude-code`, which
  drives the installed `claude` CLI in headless `stream-json` mode through the
  existing Claude Code login, so no API key is needed. Claude Code's built-in
  tools are disabled and Wombat's tools are exposed to it over a token-guarded
  loopback MCP endpoint, so shell, file, MCP, and checkpoints still run through
  Wombat's permission gate. The provider accepts `command` (binary path, or
  `WOMBAT_CLAUDE_BIN`) and `permission_mode` (`--permission-mode`) settings.
  This depends on Anthropic's Claude Code runtime rather than the API, and
  Anthropic has not publicly approved third-party use of subscription logins.
  Providers can be disabled with `wombat config set providers.<name>.disabled
  true`, and `wombat doctor` now checks the Claude Code binary, required flags,
  and login.
- **Mid-run steering.** Typing while a run is active now queues the message
  for the agent (`enter`) instead of being ignored; it joins between steps,
  after the current tool batch has committed, so tool pairing never breaks.
  `Agent.Steer(msg)` is the plumbing behind it.
- **Gemini as a first-class provider.** `wombat setup` now offers Gemini, with
  the API key read from `GEMINI_API_KEY` (or `GOOGLE_API_KEY`) and sent in the
  `x-goog-api-key` header so it never appears in a URL. Streaming, reasoning,
  tools, vision, and model listing use the native Google API.
- **Custom agents.** Define specialists with their own system prompt, skills,
  tool allowlist, permissions, MCP servers, and provider/model. Definitions
  live in `agents` in `config.json`, `~/.wombat/agents/<name>.json|.md`, or
  `.wombat/agents/<name>.json|.md` (project wins); `wombat agent new <name>`
  scaffolds one and `wombat agent list` shows what Wombat sees. Select any
  number for a session with the `/agents` picker (which also creates agents),
  `/agents a,b`, or `wombat run --agents a,b`. The in-TUI builder has sections
  for the system prompt, tools, MCP servers, permissions, skills, and options.
  The planner assigns ledger steps to agents, runs independent steps in
  parallel, and passes upstream reports to dependents. `readonly` definitions
  cannot write, chat mode forces read-only, and `max_parallel_agents`
  (default 5) caps concurrency. Selections persist with the session and
  return on resume.
- **A skills browser.** `/skill` lists installed skills, shows where each one
  lives and which agents enable it, and expands the instructions in place
  (`/skill <name>` prints them). Skills are markdown in `~/.wombat/skills` or
  `.wombat/skills`, and the agent builder has a multi-select Skills section.
- **Model Context Protocol servers.** Add local stdio or remote HTTP/SSE
  servers with `wombat mcp add`, check them with `wombat mcp test`, and import
  existing `mcpServers` or OpenCode configs. Their tools appear to the agent as
  `mcp__<server>__<tool>`, with per-server permission gates, tool filters,
  timeouts, session call counts, and a TUI `/mcp` view. Remote OAuth servers
  use `wombat mcp login`/`logout`, with PKCE, loopback callbacks, automatic
  refresh, and tokens stored under `~/.wombat/mcp-auth` with `0600` permissions.
- **A rebuilt terminal interface.** The chat now has a framed inspector with
  session facts, context usage, live preview, attachments, recent tool calls,
  and the key map; a live `ctrl+o` preview opener; prompt history; a searchable
  command palette with command groups and inline options; and `@`-file
  completion with `Tab`.
- **Fifteen colour themes** — `wombat`, `tokyo`, `catppuccin`, `gruvbox`,
  `nord`, `rosepine`, `dracula`, `everforest`, `kanagawa`, `solarized`,
  `monokai`, `iceberg`, `nightfox`, `onedark`, and `github` — with `/theme`, a
  picker, and `ctrl+t` cycling. The choice is saved in the config.
- **A help and command centre** on `ctrl+g`/`?`/`/help` (`/keys`), plus a
  grouped command reference. `alt+1..5` jumps between chat, sessions, models,
  usage, and doctor. The `/` palette shows theme names and swatches inline.
- **Richer transcripts**: tool glyphs and live timers, diff-coloured tool
  output, box tables, numbered lists, links, and fenced-code labels.
- The Wombat banner shown at the start of every new session, plus a compact
  WOMBAT mark pinned to the bottom of the inspector. The inspector key list was
  removed.
- **Project references** in the inspector (`ctrl+r`, `/reference add|rm|clear`).
  Files, folders, and URLs are stored per project under `~/.wombat/references/`
  and survive sessions.
- **An interactive sources browser** (`/sources`) with all/sites/files tabs;
  enter opens a site or attaches a file.
- A scrollbar for the transcript, `ctrl+up/down` and `ctrl+home/end` scrolling,
  optional mouse-wheel scrolling via `/mouse`, and a themed terminal background
  that is restored when Wombat exits.
- **Multiple previews**: local servers, HTML, PDFs, images, and video are
  collected, de-duplicated by origin or file path, ordered newest-first in a
  left preview rail, and browsable with `/previews` or `/preview <n>`.
- **A visual hand-off gate**: after the first complete visual artifact, the
  harness asks "Looks good" / "Needs changes" before another modelling step.
  Approval stops the run; feedback continues it. Headless runs stop after three
  visual passes instead of polishing without a reviewer.
- **Opt-in image generation**: `imagegen` is hidden from the model by default.
  `/imagen` enables it for the session and `/imagen <prompt>` generates
  directly, so the agent cannot start generating images on its own.
- **Provider configuration**: selecting a provider opens a Configure form for
  its base URL and API key. `/configure` is the primary command, with
  `/provider` and `/providers` as aliases. Provider tabs switch with ←/→.
- **Unconfigured models stay selectable**: Wombat shows the chosen model with
  `no key` in the header, keeps it blocked from chat, and tells you to run
  `/configure <provider>`. Providers no longer inherit an unrelated
  `OPENAI_API_KEY`.
- **Reasoning picker**: after selecting a reasoning model, choose off/low/
  medium/high/max; `/reasoning` reopens it.
- **Copy support**: `ctrl+y` copies the last reply; `/copy` opens a picker for
  any earlier reply; `/copy all` copies the transcript. A terminal-clipboard
  fallback keeps copy working when the platform helper is unavailable. Mouse
  reporting is off by default so terminal text selection works; `/mouse`
  enables wheel scrolling. Terminal control sequences and stray mouse reports
  are scrubbed from the composer and transcript so scrolling cannot corrupt
  the screen.

- `wombat setup` now persists the provider, base URL, and API key to the global
  config as soon as they are entered. Ctrl+C during model probing no longer
  loses them, rerunning setup keeps an existing key, and discovered
  environment/app keys are saved instead of being used only for that process.
- Research budget extensions now add time as well as soft search/fetch counts,
  are capped per mode (2/3/4 extensions), and are rejected until the current
  allowance is actually exhausted. Initial time budgets are more generous, and
  the TUI resets the budget per user turn instead of carrying one timer for the
  whole session.
- Checkpoints no longer fill session storage with an entire workspace. Root,
  home, and home-parent directories skip snapshotting, oversized workspaces
  are skipped before any data is written, and a mutation stages only the paths
  it changed instead of running `git add -A` over everything.
- Checkpoint snapshots are independent root commits, the newest
  `checkpoint_keep` (20) are retained per session, and sessions in the same
  workspace share one object store, so unchanged files are no longer copied
  per session. `wombat checkpoint prune [--keep N] [--all]` reclaims old
  checkpoints and object stores left behind by interrupted first snapshots.
- A checkpoint restore now aborts when git reports a real error instead of
  silently reporting success. A scoped path that did not exist at snapshot time
  is still skipped.
- Transient network errors no longer stop a turn after streaming has begun:
  retries reset the partial stream, retry with backoff, and the agent adds an
  explicit "Retry the last request" message if provider retries are exhausted.
  The TUI shows the retry status instead of silently stopping.
- Images a tool reads are copied into the session attachment store, so
  deleting the original afterwards no longer breaks the session. Attachments
  whose file is already gone are dropped with a note before the request is
  built, and filesystem errors are no longer misclassified as retryable
  network errors.

## [0.2.6] — 2026-10-22

### Removed

- The OS sandbox, entirely. There is no jail for commands any more: the agent
  works with your own permissions, and the permission classes are the only
  gate. `sandbox` and `sandbox_network` are gone from the config.
- Every cap that was holding the agent back: `max_steps`, the turn budgets,
  the worker and writer token budgets, the delegation cap, and the step caps.
  The agent works until the task is done; the doom-loop guard is the only backstop.
- The context and output limits: tool output is no longer trimmed to a
  fraction of what it used to be, and the history keeps far more.

### Changed

- **The new opentui interface is the only interface.** Wombat no longer falls
  back to the classic Bubble Tea TUI when Node or the UI bundle is missing; it
  prints the installer command instead. `install.sh`, `update.sh`, and
  `wombat upgrade` all build current main and install the UI assets, and
  `wombat doctor` reports Node, bundle, and renderer status.
- Writer slots are counted while writers are active instead of being reserved
  for a whole turn, so a writer reuses the slot as soon as its patch merges.
- Warm worktrees are pooled and reset between writers (ignored files such as
  `node_modules` survive), and writer checks run once before merge when the
  base is unchanged.
- `delegate_many` accepts `id` and `depends_on` to run a dependency DAG; a
  dependent starts after its upstream reports are available.
- `run_plan` prefers the critical path (longest chain of dependents) when
  slots are contested.
- Browser screenshots are attached in memory and are never written into the
  project. A site or UI task checks one desktop and one mobile view, starts
  the preview, and asks for feedback ("Looks good" / "Needs changes" / a typed
  answer) before polishing further.
- `run_plan` now schedules continuously instead of in barrier waves. A slow
  step no longer holds back independent or newly-ready work, writers can merge
  while scouts are still running, timed-out and transient steps get one retry,
  and slots are shared between scouts and writers.
- Checkpoints now use a private shadow git repository instead of copying the
  workspace. Unchanged files are stored once, old full-copy snapshots are gone,
  and restoring a checkpoint still reverts added files while preserving files
  that were already present but ignored by `.gitignore`.
- Permissions default to `allow` for `bash`, `write`, `edit` and `network`,
  so a headless `wombat run` actually does the work instead of refusing
  every call. Set a class to `ask` to be consulted first.
- Parallel workers stay on: the agent fans out two to five workers for
  anything past two steps.

### Added

- **Batched browser checks.** `browser action=script` runs a whole sequence of
  navigate, click, type, eval, and screenshot steps in one call. Assertions
  written as `{ok, failures}` are compacted, and only failed steps are shown
  by default.
- **Site verification.** `verify_site` runs the project's check script and
  audits pages for console errors, failed requests, broken links and anchors,
  missing assets, JavaScript syntax errors, and horizontal overflow at desktop
  and mobile widths. Results are cached by page fingerprint, so unchanged
  pages are skipped.
- **Multi-file replacement.** `replace` applies a literal or regular
  expression across files, directories, or globs in one call, with capture
  groups and case-insensitive matching.
- **Workers can ask instead of guessing.** A worker or writer can finish with
  `status=needs_input` and questions. `resume_worker` answers it and continues
  the same session (and worktree, for writers), so no work is thrown away.
- **Background plans.** `run_plan background=true` returns immediately; the
  lead can do other work and join with a plain `run_plan`, or stop it with
  `cancel=true`. Cancellation leaves unfinished steps pending, and a later
  `run_plan` resumes them while skipping completed steps.
- **Policy controls.** `check_policy` chooses whether checks run in the
  worktree, after merge, both, or automatically; `review_policy` chooses
  whether every writer is reviewed, only risky ones, or none.
- **Credentials are gated and redacted.** Reads of `.env`, `~/.ssh`, `~/.aws`,
  `~/.wombat/config.json`, and other credentials files require a
  `sensitive-read` decision; shell commands that name one require the same
  approval. Tool output is redacted before it enters the model, and `grep`
  skips credentials files. A `.env` written outside `.gitignore` gets a
  warning.
- **Dangerous commands are a separate permission.** `sudo`, recursive deletes
  of `/` or `$HOME`, force pushes, `terraform destroy`, database drops, and
  piping a download into a shell ask first; with nobody available to approve
  them, they are refused.
- **A diff before every write.** `write`, `edit`, `multi_edit`, and
  `apply_patch` show the proposed change in the permission prompt.
- **Fuzzy edits and atomic multi-file patches.** Edits retry with CRLF and
  whitespace normalization, then match a unique code-token sequence so
  reindented or reformatted blocks are found without matching the wrong one;
  Go files use `go/scanner`, other files use a language-agnostic lexer.
  `apply_patch` validates every hunk before writing and rolls back files it
  already changed if a later write fails.
- **Background jobs.** `bash background=true` starts a managed process;
  `jobs`, `job_output` (`since`, `wait_ms`, `follow`), and `job_kill` manage
  it, and jobs are stopped when the session ends.
- **`verify` and project detection.** Wombat detects Go, Node, Python, Rust,
  Maven, Gradle, Ruby, PHP, CMake, and Makefile projects and runs their own
  test, build, typecheck, lint, and format commands.
- **`symbols`.** Go definitions and references come from the AST, with
  declaration patterns for other languages, so a comment is not mistaken for
  code.
- **Automatic model capability detection.** Attachments, context and output
  limits, reasoning support, tool calling, and the OpenCode wire protocol are
  read from the models.dev catalogue, cached and refreshed daily, so new models
  are recognized without a Wombat release. The built-in model families remain
  as an offline fallback.
- **Browser automation and visual verification.** `browser` opens a local
  Chromium page, clicks, types, presses keys, scrolls, runs JavaScript, resizes
  the viewport, and captures viewport or full-page screenshots. Screenshots are
  attached to the conversation, so frontend work can be checked instead of
  inferred from HTML. It finds Chrome, Chromium, Edge, Brave, Playwright, and
  Puppeteer installs, or uses `WOMBAT_BROWSER`.
- **Image generation and editing.** `imagegen` calls an OpenAI-compatible
  image API, saves the result in the workspace, and attaches it for review.
  It supports generate and edit (with an optional mask), configurable through
  `image_provider` / `image_model` or `WOMBAT_IMAGE_*` variables.
- **Semantic code intelligence through real language servers.** `lsp` asks
  gopls (or the installed server for TypeScript, Python, Rust, C/C++, Java,
  Ruby, PHP, Lua, C#, Swift, Kotlin, or shell) for definitions, references,
  diagnostics, completions, workspace symbols, or a file outline. `rename`
  computes a semantic rename, shows one combined diff, and applies every file
  atomically with a snapshot and rollback. `refactor` applies the server's
  AST-aware code actions — extract or inline code, organize imports, rewrite
  expressions, and quick fixes — through the same preview, permission, and
  rollback path. Servers are discovered on `PATH`, in Go and Cargo bin
  directories, or through `WOMBAT_LSP` / `WOMBAT_LSP_<LANG>`.
- **Semantic search.** `semantic_search` indexes the workspace into chunks and
  ranks them by embedding similarity, so code can be found by what it does
  rather than its exact text. The index is cached outside the repository and
  updated incrementally. It uses any OpenAI-compatible embedding endpoint
  (`embedding_provider` / `embedding_model`, or `WOMBAT_EMBED_*`) and falls
  back to a deterministic offline embedder.
- **Plan scheduler and reviewed delegation.** `run_plan` executes the ledger as
  a dependency graph: ready steps run in parallel, write steps get worktrees,
  declared file ownership, checks, an independent reviewer, and a three-way
  merge, and a failure blocks only its dependents. Delegates now report through
  a `submit_report` tool with a robust JSON fallback, and writers block on
  reviewer verdicts when `review_writers` is enabled (the default). Successful
  merges are applied with git's three-way fallback and left unstaged.
- **Full-power parallel workers.** Delegated workers now default to full access:
  write/edit, network, browser, image generation, and the rest of the
  non-orchestration tools, running in isolated git worktrees with review and
  merge. Research tasks that make no changes complete normally.
  `worker_full_access false` restores read-only scouts. Worker and writer token
  budgets default to unlimited; `worker_token_budget` and the turn caps can be
  set to a positive number to opt back into limits.
- **Faster web research.** `websearch` hedges Exa and Tavily (keyless by
  default), falls back to Bing RSS and DuckDuckGo HTML after a short grace
  period, caches results, and supports Exa/Tavily/Brave/Serper keys. `webfetch`
  caches responses, retries connection failures, extracts main article text,
  and uses a shared 12-second client. Independent `websearch`/`webfetch` calls
  now run alongside other reads.
- **Compaction crash fixed.** Summarizing a short history no longer indexes past
  the message slice; the TUI also recovers an internal panic and reports it
  instead of terminating the session.
- **Unlimited delegations by default.** The per-turn delegation cap is gone;
  `max_parallel_scouts` still bounds concurrency and tokens remain optional.
- **Delegation discipline.** The lead is told to use scripts for scraping and
  repeated shell work, give each worker a disjoint slice and output file, use
  `run_plan` for dependencies, and stop when the artifact and checks pass.
- **Transient network retries.** Connection resets, refused connections,
  DNS failures, timeouts, and unexpected EOFs are retried up to four times
  with backoff before the turn is allowed to fail. Non-streaming requests only,
  so output is never duplicated.
- **Preview-ready banner.** When a tool reports a local dev-server URL, the TUI
  shows a highlighted bar under the header with the URL and whether the agent
  is still iterating. `/preview` opens it; `esc` stops the run.
- **Reasoning-replay recovery.** If a thinking-mode provider rejects a request
  because `reasoning_content` must be passed back, Wombat now disables
  older-reasoning trimming for that session, repairs assistant turns whose
  reasoning was never captured, and retries instead of failing. Providers that
  do not require replay are unaffected.
- **Provider fallback.** `fallback_models` tries the next model on a
  rate-limit, outage, or server error, but never after output has streamed.
- **Binary and image safety.** `read` refuses binary files and attaches images
  (downscaling a large one) instead of dumping bytes into the context.
- **A scratch directory per session** (`~/.wombat/tmp/<session>`, also in
  `$WOMBAT_TMP`), so temporary files stay out of the project and out of the
  checkpoints.
- **Parallel workers are the default.** The prompt, the tool descriptions, and
  the plan all push the agent to dispatch a fleet of two to five workers for
  anything past two steps. `wombat config set parallel_agents false` turns it
  off.

### Fixed

- A checkpoint no longer dies on a directory it cannot read. The macOS trash
  (`~/.Trash`) and `~/Library` are hidden by the operating system, so a
  snapshot of the home directory failed and blocked every command. They are
  skipped now, and an unreadable directory is recorded as skipped rather than
  failing the snapshot or the restore.
- Pressing Enter in the question prompt now takes the highlighted option.
- The snapshot no longer fails when the workspace is too big. It captures what
  it can, stops early instead of walking gigabytes, and a restore only puts
  back the files it captured, so nothing is deleted. The old "checkpoint is
  too large" and "too many files" errors are gone.
- A redirect to /dev/null or a file-descriptor copy no longer counts as a
  mutation, so read-only commands no longer trigger a checkpoint at all.
- Running out of steps is no longer an error. The last step gives the model no
  tools, so it has to answer in text, and the turn ends normally instead of
  failing with "stopped after N steps without completing".

### Added

- **A `question` tool**: when the output depends on a choice only the user can
  make, the agent asks - with two or three concrete options, and the user can
  type their own answer - instead of guessing. The prompt also tells the agent
  to hand the work back when it is done rather than keep polishing on its own.

- **Web tools**: `websearch` and `webfetch` are real tools now, so research
  costs one round-trip instead of a shell command plus a permission prompt.
  The read-only workers get them as well.
- **`batch`**: several read, grep, and glob calls in one round-trip.
- **`multi_edit`**: several edits to one file, checked before any of them is
  written, so the file is never half-edited.
- Large search results are written to a file with a pointer, so the model
  reads only the part it needs instead of carrying the whole output.
- **Parallel tool execution**: independent read-only tool calls now run at the
  same time, while anything that can change the workspace still runs alone and
  in order. Tool execution is about half of an agent's wall-clock time, so
  this is the largest single speed win.
- A doom-loop guard: the same call repeated with the same arguments three
  times stops with "stop repeating it" instead of burning the turn.
- `/thinking on|off` and a `show_thinking` setting. The thinking is hidden by
  default and shown as a one-line summary; it is always kept in the session.
- A `scout_model` setting: the read-only workers can run on a cheaper model
  than the lead, which is where most of the reading happens.
- A `reasoning` setting (off, low, medium, high) that maps to the provider's
  thinking controls, so the cost of thinking is the user's choice.

### Changed

- Only the newest assistant turn keeps its reasoning in the request. Older
  reasoning was replayed on every request, paying input tokens for text the
  model no longer needs. The session still keeps it for the transcript.

### Added

- The agent can look at images it finds: reading an image file attaches it to
  the next message, so a vision-capable model sees it exactly like a pasted
  image. Download with curl, then read the file.
- The system prompt tells the agent to work in parallel: fan out two to five
  workers with `delegate_many` for research, comparison, or anything with
  more than two steps, each on a different angle, then synthesize.

### Changed

- The system prompt is compressed by about 40% (it is sent with every
  request), and the orchestration rules were tightened the same way.
- The lead keeps far less tool output verbatim in its history (16k tokens
  instead of 40k) and tool results are smaller, so every request is cheaper.
- Five scouts run at once by default, each with a tighter step and token
  budget, so a fleet finishes in one wave. The per-turn delegation budget is
  now six, so a five-scout fleet fits in a single turn.

### Removed

- The agent's turn budgets: `max_turn_tokens`, `max_turn_cost`,
  `max_turn_duration_seconds`, and `max_tool_calls` (and the `price_*`
  settings that fed the cost budget). A turn now ends when the work is done
  or when `max_steps` is reached. Worker, writer, and delegation budgets are
  unchanged.

### Added

- A **craft standard** in the system prompt: aim at a professional result, and
  research before building whenever the network is available. The agent is
  told to study how professionals do the work, prefer proven and licensed
  sources, match the repository's own examples, and verify the result by
  building and looking at it. Concrete starting points are named per kind of
  work (3D, frontend, charts, icons, code, audio).

### Changed

- The model is now told explicitly whether the network is available, so it
  researches when it can and asks when it cannot.

- **Modes**: `chat` (look and explain, change nothing) and `create` (read, write,
  edit, run anything). Switch with `/mode chat|create`, list with `/modes`. The
  mode is enforced in the tools, shown in the header, and told to the model.
- **Command palette**: typing `/` in the chat shows every command, filtered as
  you type. Arrow keys move, tab completes, esc dismisses. The line REPL
  suggests the closest matches for an unknown command.
- `/toolset` lists the tools of the session and how each is gated, `/sources`
  lists the sites and files the session used, `/history` lists its messages.

### Changed

- The OS sandbox is now **off by default**. The agent asks for every tool call
  instead of being silently confined; switch the sandbox on with
  `/sandbox mode workspace-write` when you want the extra layer.

- `/sandbox` in the TUI and the REPL: show the sandbox mode, turn the network
  on or off, and switch between `off`, `read-only`, `workspace-write`, and
  `danger-full-access` without restarting the session.
- Commands that need the network now fail with a message that says how to
  enable it, instead of an opaque DNS error, and the model is told to ask
  the user instead of working around the restriction.
- The sandbox asks for permission instead of dead-ending: when a command is
  blocked, Wombat prompts you to allow it once, for the session, or not at
  all, and the command runs when you allow it. The same applies to writes
  outside the workspace.

## [0.2.5] — 2026-10-20

### Fixed

- The network and dangerous-command prompts now actually reach the user. The
  static checks used to refuse the command before the escalation could ask,
  and a session approval did not persist.
- The dangerous-command list (`sudo`, `rm -rf /`, `mkfs`, `dd of=/dev/`,
  `git push --force`, fork bombs, …) is enforced for the lead agent again;
  it was implemented but never enabled outside the eval harness.
- Writers get their own sandbox settings instead of inheriting the lead's,
  so a read-only lead no longer produces read-only writers.
- `wombat config set permissions.outside allow|deny|ask` is accepted.

- The Homebrew tap update authenticates with an authorization header and
  reports what is wrong when the token cannot reach the tap repository.

## [0.2.4] — 2026-10-20

### Fixed

- The Homebrew tap update now commits the formula with git instead of the
  contents API, and a failed tap update is reported instead of being silently
  ignored.

## [0.2.3] — 2026-10-20

### Added

- A `Homebrew tap` workflow that refreshes the formula on demand, without
  cutting a new release.

### Fixed

- The release workflow now reports a clear error when the tap secret is
  missing instead of silently skipping the update.

## [0.2.2] — 2026-10-20

### Added

- A Homebrew tap at `ramsterr/homebrew-wombat`, refreshed automatically after
  every release. Install with `brew tap ramsterr/wombat && brew install
  wombat`, update with `brew upgrade wombat`.

## [0.2.1] — 2026-10-20

### Fixed

- The sandbox now falls back to `off` on hosts that cannot enforce it, so
  writers keep working on Linux without `bwrap`.
- The release workflow no longer uses the `secrets` context in a step
  condition, which made GitHub reject the workflow file.
- Binaries installed with `go install` now report the module version instead
  of `dev`.

## [0.2.0] — 2026-10-20

Reliability, verification, parallel writers, and the release pipeline.

### Added

- **OS sandbox** — `off`, `read-only`, `workspace-write`, and
  `danger-full-access` modes with `sandbox-exec` (macOS) and `bwrap` (Linux)
  backends. Bash runs sandboxed by default; unsupported platforms fall back
  to `off`.
- **Checkpoints** — scoped and full snapshots taken before mutating bash,
  writes, and edits, with `wombat checkpoint list` and
  `wombat checkpoint restore` to recover a workspace.
- **Retries** — typed HTTP errors with `Retry-After` support and exponential
  backoff for transient provider failures.
- **Turn budgets** — caps on tokens, cost, wall-clock time, and tool calls per
  turn, with a hard timeout that cancels the provider request.
- **Verification** — per-step checks in the task ledger, a `run_checks` tool,
  and a completion gate that blocks a step whose checks are pending or failing.
- **Trace log** — a JSONL event log per session with run, model, and tool
  events.
- **Check-gated parallel writers** — `delegate_write` runs coding tasks in
  isolated git worktrees with disjoint file ownership, per-writer step and
  token budgets, and a serialized merge queue that only applies a patch when
  the checks pass.
- **Context packs** — writers receive a scoped view of the repository instead
  of the whole tree.
- **Eval hardening** — protected test and dependency files, repeat runs,
  Wilson confidence intervals, and failure classes. The suite grew to 20
  Go fixtures.
- **Release pipeline** — goreleaser builds for macOS, Linux, and Windows,
  a tag-triggered GitHub Release workflow, an install script, `wombat upgrade`,
  and an update check in `wombat doctor`.

### Changed

- Bash runs through a shared command runner with a bounded output buffer.
- The version string is stamped at build time instead of being hardcoded.

[Unreleased]: https://github.com/ramsterr/Wombat/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/ramsterr/Wombat/releases/tag/v0.3.0
[0.2.6]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.6
[0.2.5]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.5
[0.2.4]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.4
[0.2.3]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.3
[0.2.2]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.2
[0.2.1]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.1
[0.2.0]: https://github.com/ramsterr/Wombat/releases/tag/v0.2.0
