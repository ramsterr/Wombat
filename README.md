<img width="2456" height="1192" alt="image" src="https://github.com/user-attachments/assets/66fd322b-62ab-441b-8db8-eaf25a5383c9" />

</p>
 
  <a href="https://github.com/ramsterr/Wombat/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/ramsterr/Wombat/actions/workflows/ci.yml/badge.svg?branch=main&style=flat-square"></a>
  <a href="https://github.com/ramsterr/Wombat/blob/main/go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/ramsterr/Wombat?style=flat-square"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/github/license/ramsterr/Wombat?style=flat-square"></a>
</p>
 https://wombat-site-pi.vercel.app/
 
(wombat's site is made by wombat itself)

  <img width="100%" alt="Wombat terminal interface" src="docs/assets/new-ui.png">



Wombat is a general purpose agent.
Can do anything and beyond than your standard agent harness , that too for lesser tokens at times.

## Install and update

Wombat has one UI and one install path: build current `main` with `update.sh`.
There is no tagged-release installer and no classic fallback.

Requires Go 1.26.3+, Node 26.4+, and git. Check them first:

```sh
git --version
go version    # go1.26.3 or newer
node -v       # v26.4.0 or newer
```

### First install on macOS

A Homebrew copy installed before 0.3.0 is the pre-opentui 0.2.x release, which
opens the removed classic interface and shadows the build from `main`. Refresh
the tap, which now builds `main` with `update.sh`, or remove the copy:

```sh
brew update && brew upgrade wombat        # rebuilds the Homebrew copy from main
brew uninstall wombat 2>/dev/null || true # or drop it and use update.sh below
```

```sh
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
curl -fsSL https://raw.githubusercontent.com/ramsterr/Wombat/main/update.sh | sh
command -v wombat   # must be $HOME/.local/bin/wombat
wombat
```

### First install on Windows: use WSL2 and Ubuntu

Run everything inside **Ubuntu**, not PowerShell or Git Bash:

```powershell
wsl --install
```

Then in the Ubuntu shell:

```sh
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc
source ~/.bashrc
curl -fsSL https://raw.githubusercontent.com/ramsterr/Wombat/main/update.sh | sh
command -v wombat   # must be /home/<you>/.local/bin/wombat
wombat
```

If `command -v wombat` prints `/mnt/c/...` or any other path, an old copy is
shadowing the new build. Remove that copy or put `~/.local/bin` before the
Windows paths, then run `hash -r` and try again. A stray `wombat.exe` in a
repository checkout is another common culprit.

### Update

To build and install the latest `main`, rerun the same command:

```sh
curl -fsSL https://raw.githubusercontent.com/ramsterr/Wombat/main/update.sh | sh
```

On Windows, run it inside Ubuntu WSL.

## First run

```sh
wombat doctor      # check config, permissions, and connectivity
wombat             # open the chat UI
```

On first launch, choose your provider, model, and API key. They are saved in
`~/.wombat/config.json`, which is shared by every project on the device.
`wombat setup` saves the provider, base URL, and key as soon as you enter them,
so interrupting model probing with Ctrl+C does not lose the key. Rerunning
setup keeps an existing key unless you choose to replace it.

Without a terminal UI:

```sh
wombat run "summarize this repository and find the test command"
wombat run --yolo "fix the failing tests and explain the change"
```

`--yolo` auto-approves tool permissions; use it for trusted, non-interactive
runs.

## Common commands

| command | what it does |
|---|---|
| `wombat` | open the chat UI |
| `wombat run "<task>"` | run one task and exit |
| `wombat run -c "<task>"` | continue the latest session |
| `wombat resume [id\|last]` | reopen a session |
| `wombat sessions` | list sessions for this directory |
| `wombat models [provider]` | list available models |
| `wombat doctor` | diagnose config and connectivity |
| `wombat config` | show config, with keys redacted |
| `wombat config set <key> <value>` | change one setting |
| `wombat mcp add/list/test` | add and check MCP servers |
| `wombat mcp login/logout` | sign in to an OAuth MCP server |
| `wombat checkpoint list` | list shadow-git checkpoints |
| `wombat checkpoint restore <id>` | restore a checkpoint |
| `wombat checkpoint prune [--all]` | keep only the newest checkpoints and reclaim space |
| `wombat serve [--lan]` | run the phone web client for this project |

## Use wombat on your phone

`wombat serve` runs a mobile web client. The agent still runs on your computer, in the project directory you start it from. Your phone just gets the chat.

```bash
cd ~/my-project
wombat serve            # this computer only: http://127.0.0.1:8787
wombat serve --lan      # your phone on the same Wi-Fi
```

- Open the printed URL in the phone browser. It includes an access token in the `#token=` part, which browsers never send to the server. The page stores the token on the phone, so you only need to paste it once (menu, "Change token" to replace it).
- Each browser connection runs its own agent process, and permission prompts appear as sheets on the phone. Tool approvals are not automatic.
- Traffic over `--lan` is plain HTTP. Use it only on a network you trust, or reach your computer over an encrypted network such as Tailscale (`http://<tailscale-ip>:8787`) instead of exposing the port on public Wi-Fi.
- Closing the page or losing the connection stops the run in progress. Reconnecting resumes the saved session.
- Options: `--port`, `--token` (fixed token), `--dir` (project directory), `--host`. Bridge errors go to `~/.wombat/serve.log`.
- Not yet supported from the phone: attaching files or photos, and previewing local sites.

## Inside the chat

Type a request and press Enter.

Common slash commands:

```text
/help          every command
/power         max or zen: switch the agent profile
/reference     keep files and links for this project
/sources       browse the sites and files the session used
/preview [n]   open a preview; /previews lists them all
/copy [n|all]  pick a reply to copy, or copy the transcript
/model         switch model
/provider      choose and configure a provider
/providers     list every provider
/reasoning     off, low, medium, high, or max
/mode          chat or create mode
/attach <path> attach a file
/theme         open the live theme picker
/new           new session
/compact [focus]  compact context now; optional focus guides the summary
/status        current provider, model, and directory
/cost          token and cache usage
/exit          quit
```

`/power max` is the default Wombat agent: the full tool set and your current
config. `/power zen` is the lean four-tool loop (`read`, `bash`, `edit`,
`write`) with a short prompt, no plan or todos, no subagents, and no visual
hand-off. The choice is per session and survives resume. Switching mid-chat
rebuilds the agent immediately; `/power` is blocked while a run is streaming.
The footer shows `MAX` or `ZEN`.

Themes ship with the app: `wombat`, `tokyo`, `catppuccin`, `gruvbox`, `nord`,
`rosepine`, `dracula`, `everforest`, `kanagawa`, `solarized`, `monokai`,
`iceberg`, `nightfox`, `onedark`, and `github`. Pick one with `/theme`; the
choice is saved in `~/.wombat/config.json`. The interface uses a high-contrast
dark treatment with a bright accent on the prompt.
The home screen shows the original wombat ASCII at its native character grid
(never stretched). The footer follows Pi's usage style: cumulative input,
output, and cache tokens when present, then context percentage/window with
auto-compaction, followed by the model and mode.

**References** are project-scoped notes you can keep handy for a session.
Use `/reference add <path|url>` to add a path or URL. Remove
them with `/reference rm <n>` or clear the list with `/reference clear`. They are
stored under `~/.wombat/references/`, never in your repository.

**Sources** (`/sources`) lists every site and file the session has used.

Wombat inherits your terminal's font; a terminal UI cannot install a font.
For the intended look and complete glyph set, use a Nerd Font such as JetBrains
Mono, Berkeley Mono, or MesloLGS NF in your terminal profile.

## Benchmarks

Wombat and Pi ran the same model and the same tasks. The 10-task run is the
latest; the 18-task suite is the earlier baseline.

![Summary](eval/benchmarks/pi-vs-wombat/efficienty-10/assets/readme/summary.png)

![Wall time by task](eval/benchmarks/pi-vs-wombat/efficienty-10/assets/readme/per-task-time.png)

![Per-task results](eval/benchmarks/pi-vs-wombat/efficienty-10/assets/readme/per-task-table.png)

![Cumulative wall time](eval/benchmarks/pi-vs-wombat/efficienty-10/assets/readme/cumulative-time.png)

Full report: [`efficienty-10/README.md`](eval/benchmarks/pi-vs-wombat/efficienty-10/README.md).

## Features

See [`features.md`](features.md) for the full feature catalogue.

## Parallel agents

Workers are full-access by default. They can read, write, edit, run commands,
use the network, browse, generate images, and use the coding/research toolset.
Orchestration tools and `question` stay with the lead.

- `delegate_many` runs independent workers in one wave. Tasks can declare `id` and `depends_on` to form a DAG; dependents wait for their upstream reports, which are added to their context.
- `run_plan` executes the ledger as a dependency graph with continuous scheduling. Free slots start newly-ready work instead of waiting for a slow step; writers can review and merge while scouts are still running; long dependency chains are scheduled first; timed-out/transient steps retry once; and slots are shared between scouts and writers. `background=true` returns immediately, `cancel=true` stops the plan, and canceled or interrupted steps stay pending so a later `run_plan` resumes them.
- `delegate_write` gives writers explicit file ownership; writes outside the declared files are refused.
- `resume_worker` answers a worker that reported `needs_input` and continues the same session and worktree.
- Selected custom agents (see below) are first-class workers: `update_plan` steps take an `agent` id, the planner runs them in parallel by dependency, and dependent steps receive the upstream report.
- Workers run in git worktrees when possible; warm worktrees are reused between steps, changes are reviewed and merged, and checks run once before merge.
- Token budgets are unlimited by default. `max_parallel_scouts` and
  `max_parallel_writers` limit concurrency.
- `check_policy` controls where checks run (`auto`, `worktree`, `merge`, `both`) and `review_policy` controls writer review (`always`, `auto`, `never`).

Use workers for independent files, categories, pages, or audits. Do not use
them for a single shell command or for several agents reading the same data.

```text
Use update_plan to make a scout step and two write steps with disjoint files,
then call run_plan.
```

Set `worker_full_access false` for read-only research workers.

## Custom agents

Custom agents are specialists you define once and select per session. Each
one has its own system prompt, skills, tool allowlist, permissions, MCP
servers, and optional model/provider. The planner coordinates every selected
specialist with the default agent, running independent steps in parallel and
handing each dependent step its upstream report.

Create a definition:

```sh
wombat agent new math-research
wombat agent list
```

This writes `~/.wombat/agents/math-research.json` (or
`.wombat/agents/<name>.json` inside a project that already has `.wombat`).
Edit it:

```json
{
  "name": "math-research",
  "description": "Verifies mathematical claims and writes clear proofs",
  "prompt": "You are a rigorous mathematician. Justify each step and cite sources.",
  "model": "",
  "tools": ["read", "grep", "websearch", "webfetch"],
  "mcp_servers": [],
  "permissions": { "write": "deny" },
  "skills": ["careful-proofs"],
  "readonly": true
}
```

Definitions can also be markdown with a flat frontmatter block, and skills are
markdown files in `~/.wombat/skills/<name>.md` or `.wombat/skills/<name>.md`
(project wins on conflicts). Every definition may set:

| Field | Meaning |
| --- | --- |
| `description` | When the planner and picker should use this agent. |
| `prompt`, `prompt_file` | The agent's system prompt, inline or from a file. |
| `provider`, `model` | Run this agent on a different provider/model. |
| `tools` | Allowlist of names, globs (`web*`), classes (`class:read`), or `mcp:<server>`. Empty means every worker-eligible tool. |
| `exclude_tools` | Remove tools that would otherwise be included. |
| `mcp_servers` | Restrict the agent to the named MCP servers. |
| `permissions` | `allow` or `deny` for `bash`, `write`, `edit`, `network`, `dangerous`, `sensitive-read`, `outside`, `mcp`, `mcp:<server>`. Custom agents never prompt, so `ask` is rejected; credentials reads and dangerous commands stay denied unless explicitly allowed. |
| `skills` | Skill names whose instructions are appended to the prompt. |
| `max_steps` | Per-run step budget (0 uses the session default). |
| `readonly` | Blocks writes, edits, and mutating commands. |

Select agents with `/agents`. The picker is a multi-select list
with a **Create a new agent…** row. Create opens a sectioned
builder for basics, system prompt, tools, MCP servers, permissions, skills,
and options, then writes the definition file and returns to the picker.
You can also use `/agents math-research,design`, `/agents
clear`, or `/agents list`. Selections are saved on the session and restored
by `wombat resume`. Headless runs take the same selection:

```sh
wombat run --agents math-research,design "research MCTS and design a deck"
```

With no agents selected the default agent plans and works exactly as before.
Chat mode forces every selected agent read-only. `max_parallel_agents`
(default 5) caps how many custom agents run at once.

Skills are reusable instruction files. `/skill` (or `/skills`) opens the
skills browser, `/skill <name>` prints it in full, and `/skill list` prints
every installed skill with its source and the agents that enable it. Enable
skills per agent with the builder's Skills section or the `skills` field.

A planning example: the default agent plans `research` (agent: math-research)
→ `design` (agent: design, depends_on: research) → assembles the deck itself.
Research and any independent step run in the first wave; design starts as
soon as research completes and receives its findings automatically.

## Configuration

Show the current configuration:

```sh
wombat config
```

### Claude Code as a provider

When Claude Code is installed and logged in (`claude`), Wombat can drive it as
a provider. `wombat setup` lists `claude-code`, and it needs no API key.

```sh
wombat setup                      # choose claude-code, then a model alias
wombat config set provider claude-code
```

On each turn Wombat renders the conversation, starts a loopback MCP endpoint
that exposes its tools, and runs
`claude -p --output-format stream-json --no-session-persistence` with Claude
Code's built-in tools disabled. Claude plans and chooses calls, but every
`mcp__wombat__*` call comes back into Wombat: the normal permission gate,
checkpoints, hooks, output redaction, and `mcp_servers` tools all run exactly
as they do with a hosted model. Claude Code's user/project settings, skills,
and extra MCP servers are disabled for the run, so Wombat remains the only
harness and the only permission system.

The provider is turn-level: Wombat does not reuse Claude Code's own session,
and it sends its history on every turn. Sampling options such as temperature
are not forwarded, and image attachments produced by a tool are not sent to
Claude Code yet (text results are).

Optional settings live on the provider in `~/.wombat/config.json`:

```json
{
  "providers": {
    "claude-code": {
      "kind": "claude-code",
      "command": "/path/to/claude",
      "permission_mode": ""
    }
  }
}
```

- `command` points at the CLI. `WOMBAT_CLAUDE_BIN` overrides it, then `claude`
  is looked up on `PATH`.
- `permission_mode` is passed to `--permission-mode` when set. Leave it empty
  to let Wombat's permissions be the only gate: the CLI runs with
  `bypassPermissions`, but it can only see the loopback `wombat` MCP server,
  whose tools enforce Wombat's own `permissions`. Set `default` or
  `acceptEdits` to add Claude Code's gate on top.
- `model` is a Claude Code alias (`sonnet`, `opus`, `haiku`, `fable`) or a full
  model ID. Wombat requires a model to be selected.

If the first run reports `Claude Code is not logged in`, run `claude` once and
use `/login`.

This mode depends on Anthropic's Claude Code runtime rather than the API.
Anthropic has not publicly approved third-party products using subscription
logins this way (OpenCode ships a similar integration), so it can change or
stop working. The API-key providers remain the supported route.

Disable the provider without removing it:

```sh
wombat config set providers.claude-code.disabled true
```

It then disappears from `wombat setup` and `/provider`, and runs that still
point at it fail with a clear message. Set it to `false` to restore it.
`wombat doctor` shows whether the binary, the required flags, and the CLI login
are ready.

### Web search and fetch

`websearch` runs the available backends in parallel — Brave, Serper, Exa, and
Tavily when configured, plus Bing RSS, DuckDuckGo HTML, and Mojeek RSS — then
merges, cross-checks, and ranks their results. It accepts 2–4 query variants,
`freshness`, `language`, `region`, and pagination; searches retry transient
failures and allow up to 15 seconds, with a 5-second grace window after the
first backend replies. By default it also fetches the top three pages and adds
a relevant excerpt plus any date and author it can find; `depth=deep` fetches
up to six pages and `depth=fast` skips page fetching. Official docs, GitHub,
and trusted domains are boosted, engine position and Exa results carry extra
weight, tracking parameters are removed, adult and SEO-spam hits are filtered,
and a domain can contribute at most three results. Backend failures are
reported instead of hidden. Scraped backends use strict safe search. Results
are cached for ten minutes. Set `EXA_API_KEY`, `TAVILY_API_KEY`,
`BRAVE_API_KEY`, or `SERPER_API_KEY` before starting Wombat to use your own
search account:

```sh
export EXA_API_KEY=...
export TAVILY_API_KEY=...
export BRAVE_API_KEY=...
export SERPER_API_KEY=...
```

### Research budget

`research_mode` (or `--research` on `run`) controls how much searching Wombat
may do. `auto` picks `quick`, `standard`, or `deep` from the request text;
`off` disables search and fetch. `quick` starts with 2 searches / 1 fetch and
90 seconds, `standard` with 5/3 and 180 seconds, and `deep` with 10/6, 360
seconds, and deeper page fetching. Their hard limits are 4/2, 8/4, and 15/8.

When the soft count or time allowance runs out, `request_more_research` adds
60 seconds and one soft search/fetch. Extensions are capped at 2/3/4 per
`quick`/`standard`/`deep` turn, cannot exceed the hard time ceiling, and are
rejected before the current allowance is actually exhausted. Each user turn
gets a fresh budget, so a long session does not carry one timer forever.

`webfetch` extracts the main article text with its title and description,
pretty-prints JSON, returns text/XML, and gives a clear note for PDFs and
binary payloads. It caches responses for repeated reads, retries transient
connection failures, and shares a 15-second HTTP client with search.

`imagesearch` returns direct image URLs from Google Images (through Serper),
Brave Images, DuckDuckGo Images, and Openverse, and can download the selected
images into the workspace. Set `SERPER_API_KEY` for Google Images or
`BRAVE_API_KEY` for Brave Images; DuckDuckGo and Openverse work without a key.

### MCP servers
example:
<img width="2276" height="788" alt="image" src="https://github.com/user-attachments/assets/7142dd92-eaf4-4668-a4a3-cb3ae5d5b21f" />


Wombat is an MCP client. Add local stdio servers or remote Streamable HTTP/SSE
servers; their tools appear to the agent as `mcp__<server>__<tool>`.

**Commands**

```sh
# local stdio
wombat mcp add playwright -- npx -y @playwright/mcp@latest
wombat mcp add github --env GITHUB_TOKEN=... -- \
  npx -y @modelcontextprotocol/server-github

# remote HTTP with a static token
wombat mcp add context7 --url https://mcp.context7.com/mcp
wombat mcp add github --url https://api.githubcopilot.com/mcp/ \
  --header 'Authorization=Bearer ${GITHUB_TOKEN}'

# manage and inspect
wombat mcp list
wombat mcp test [name...]
wombat mcp enable <name>
wombat mcp disable <name>
wombat mcp remove <name>
wombat mcp import .mcp.json
```

`wombat mcp test` connects, lists the server's tools, and shows errors and
server stderr. Startup defaults to 15 seconds; use `--timeout 60` for a slow
first `npx` download and `--call-timeout 600` for slow tools. `import` accepts
the Claude Code/Cursor `mcpServers` format and the OpenCode `mcp.servers` format.

**Interactive OAuth**

```sh
wombat mcp add notion --url https://mcp.notion.com/mcp
wombat mcp login notion
wombat mcp test notion
wombat mcp logout notion
```

`mcp login` opens the browser, completes a loopback OAuth callback with PKCE
and state checks, and stores access and refresh tokens in
`~/.wombat/mcp-auth/` with `0600` permissions. Tokens refresh automatically.
Agent startup uses cached tokens only and reports
`run wombat mcp login <server>` when a login is missing. `logout`, updating, or
removing a server clears the saved login.

Use `"oauth": false` for API-key servers, or set `oauth_client_id`,
`oauth_client_secret`, `oauth_scopes`, and `oauth_redirect_url` for a
pre-registered client. Remote MCP endpoints must use HTTPS unless they are
loopback. Some providers restrict OAuth registration to approved clients; use a
PAT-based or local server variant instead.

**In chat**

`/mcp` shows each attached server, its tools, status, and this session's call
counts.

**Config and permissions**

Servers live under `mcp_servers` in `~/.wombat/config.json`:

```json
{
  "mcp_servers": {
    "filesystem": {
      "type": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."],
      "class": "read"
    },
    "context7": {
      "type": "http",
      "url": "https://mcp.context7.com/mcp",
      "headers": {"Authorization": "Bearer ${CONTEXT7_API_KEY}"}
    }
  }
}
```

`${VAR}`, `${VAR:-default}`, and `{env:VAR}` expand when the server starts, so
secrets can stay in the environment. MCP calls are gated by
`mcp:<server>`, falling back to `mcp`, which defaults to `ask`:

```sh
wombat config set permissions.mcp allow
wombat config set permissions.mcp:github ask
```

Use `--class read` to let delegated scouts use a read-only server; other servers
stay lead-only unless you pass `--workers`. Local servers run as your user with
your environment, so only add servers you trust.

### Context and cost control

Wombat compacts in two stages: it masks old tool outputs with re-runnable
stubs, then summarizes the older history when that is not enough. By default
the trigger is the model window minus 33k tokens, which is too late for a
cost-sensitive 1M-token model. Set an explicit ceiling:

```sh
wombat config set compact_at 150000          # start compacting at 150k
wombat config set compact_auto false         # manual /compact only
wombat config set compact_policy adaptive    # bounded adaptive threshold
wombat config set compact_summary_tokens 8192
wombat config set compact_background true    # precompute at ~80% of compact_at
# compact_model is unset by default: summaries use your current model.
# Set it only to route summaries elsewhere: wombat config set compact_model <model>
```

`compact_at` defaults to 150000; set it to `0` to use the model-window trigger.
`compact_native true` asks a provider that implements native compaction (none
do yet) to compact instead of the local summarizer. `/compact <focus>` passes guidance such as
`/compact focus on the audio pace`.

`compact_policy fixed` is the default. `adaptive` moves `compact_at` inside a
bounded band (`[base/2, base*1.5]`) using the measured input, cache hit rate,
growth per step, and remaining token budget. It never goes below 16k or above
the model trigger, and hysteresis stops it from oscillating.

Compaction counts reasoning, tool-call arguments, and attachments when
choosing the retained tail, not just message content. If a summary reclaims
less than 5% (minimum 1000 tokens), Wombat treats it as ineffective and does
not retry until the history grows.

The lead also has general run budgets:

```sh
wombat config set max_steps 40               # 0 = unlimited
wombat config set token_budget 500000        # cumulative in+out tokens
wombat config set max_attempts 3             # per generated media artifact
wombat config set max_verify_calls 2         # checks after the last real change
wombat config set max_inspect_calls 8        # read-only checks of an artifact
wombat config set max_tool_calls.bash 40     # per tool name
```

`max_attempts` is the general convergence guard: after three attempts at the
same media output path, the next attempt is refused and the model is told to
keep the best result. Set it to 0 to disable. `max_tool_calls.<tool>` covers
tools that regenerate under different paths.

For repeated generation, prefer one script and one run over one tool call per
asset. Wombat's create-mode note now says this; it is the largest call-count
saving for long creative pipelines.

### Tool profiles

`solo` is the lean four-tool loop: read, bash, edit, and write. It removes
todos, capability loading, job tools, the question tool, apply_patch, MCP
tools, and the visual hand-off. It uses a short system prompt and trims stale
reasoning by default, so the model carries much less state between turns.
`edit` accepts several disjoint replacements in one call through `edits[]`.

```sh
wombat run --profile solo "fix the failing test"
wombat config set tool_profile solo
```

Use it for short, well-scoped work where you want economy close to a minimal
harness. Use `minimal` or a richer profile when you need planning, delegation,
verification, or the visual review gate.

The default is `minimal`: read, write, edit, apply_patch, bash, glob, grep,
job output/kill, todowrite, tool search, and capability loading. It does not
load verification, browser/web, LSP, image search, or orchestration tools.

When the model needs an optional tool, it calls `tool_search` and then
`request_capability`; the loaded tool is available on the next turn. Loadable
capabilities are `web`, `semantic`, `verify`, and `media`. Orchestration is not
loadable: use `tool_profile auto` or `tool_profile orchestrator`, or turn
`orchestrator` on explicitly.

The verification guard allows `max_verify_calls` checks after the last real
change. Once a check passes, further checks are refused until a write, edit,
apply-patch, or mutating bash command changes the workspace. A check that
reports no project checks also stops the loop.

`max_inspect_calls` is the broader artifact guard: after a PDF/image/video
artifact is produced, read-only bash/read inspections are capped. A real
mutation resets the count, so fixing the artifact is still allowed.

### Common settings

```sh
wombat config set provider openai
wombat config set model gpt-5
wombat config set mode create
wombat config set tool_profile minimal
wombat config set research_mode auto
wombat config set capabilities.semantic off
wombat config set fallback_models gpt-5-mini
wombat config set scout_model gpt-5-mini
wombat config set worker_full_access false
wombat config set review_writers false
wombat config set check_policy auto
wombat config set review_policy always
wombat config set max_parallel_scouts 5
wombat config set permissions.bash ask
```

The file lives at `~/.wombat/config.json`. API keys can also come from provider
environment variables (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`,
and so on); setup offers to save a discovered environment key so it survives a
new terminal or a different working directory.

## Troubleshooting

**`wombat: command not found`**

Add `~/.local/bin` to `PATH`, or run the binary by its full path.

**No provider or model**

Start `wombat` and choose a provider and model in the first-run prompt. Run
`wombat doctor` if the prompt does not appear.

**Wombat says the UI is missing or Node is too old**

The new UI is required. Install Node 26.4+ and Go 1.26.3+, then rerun:

```sh
curl -fsSL https://raw.githubusercontent.com/ramsterr/Wombat/main/update.sh | sh
hash -r
```

**Wombat opens the old interface**

That binary is an old release or a copy earlier on `PATH`, most often a
Homebrew install from before 0.3.0. Check it:

```sh
command -v wombat   # must be ~/.local/bin/wombat
wombat version      # a main build reports <version>-dev (commit, date)
brew update && brew upgrade wombat   # rebuilds the tap formula from main
brew uninstall wombat 2>/dev/null || true
```

Remove the old copy or put `~/.local/bin` first in `PATH`, run `hash -r`, and
rerun the installer. In WSL, `/mnt/c/...` copies and `wombat.exe` are common
culprits.

**Writers fail with “main workspace has tracked changes”**

Commit or stash tracked changes first. Workers use git worktrees and need a
clean tracked tree.

**Connection reset by peer**

Wombat retries transient connection errors automatically, including after part
of a response has streamed. It clears the partial output, retries with backoff,
and asks the model to continue if the provider retries are exhausted. If it
still fails, check your network, proxy, or VPN and retry.

**No preview bar appears**

The preview bar only appears after a tool reports a local URL such as
`http://localhost:5173`.

## Uninstall

Delete the binary and, if you want to remove settings and sessions too:

```sh
rm -f ~/.local/bin/wombat
rm -rf ~/.wombat
```

## Development

```sh
gofmt -w .
go vet ./...
go test ./...
go build -o /tmp/wombat ./cmd/wombat
```

CI runs on the default branch and on pull requests. Issues and pull requests
are welcome.
