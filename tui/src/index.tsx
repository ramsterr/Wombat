import { render } from "@opentui/solid"
import { setRenderLibPath } from "@opentui/core"
import * as fs from "node:fs"
import * as path from "node:path"
import { App } from "./app.js"
import { fallbackTheme } from "./theme.js"

function findNativeLib(): string | undefined {
  if (process.env.WOMBAT_OTUI_LIB) return process.env.WOMBAT_OTUI_LIB
  const name =
    process.platform === "darwin" ? "libopentui.dylib" : process.platform === "win32" ? "opentui.dll" : "libopentui.so"
  const roots = [
    path.resolve(import.meta.dirname, "..", "native"),
    path.resolve(import.meta.dirname, ".."),
    path.resolve(process.cwd(), "tui", "native"),
  ]
  for (const root of roots) {
    const candidate = path.join(root, name)
    if (fs.existsSync(candidate)) return candidate
  }
  return undefined
}

const lib = findNativeLib()
if (lib) setRenderLibPath(lib)

// restoreTerminal puts the tty back the way the shell expects it. Without it an
// unexpected exit leaves the alternate screen and raw mode enabled, so the next
// shell prompt is buried under raw escape bytes.
function restoreTerminal(): void {
  try {
    process.stdin.setRawMode?.(false)
  } catch {}
  try {
    process.stdout.write("\x1b[?2026l\x1b[?1016l\x1b[?2031l\x1b[?1006l\x1b[?1000l\x1b[?2004l\x1b[?25h\x1b[0m\x1b[?1049l")
  } catch {}
}

function fail(label: string, detail: unknown): never {
  restoreTerminal()
  const text = detail instanceof Error ? (detail.stack ?? detail.message) : String(detail)
  process.stderr.write(`\nwombat ui stopped: ${label}\n${text}\n`)
  process.exit(1)
}

process.on("uncaughtException", (error) => fail("uncaught error", error))
process.on("unhandledRejection", (reason) => fail("unhandled rejection", reason))
process.on("SIGTERM", () => fail("terminated", "SIGTERM"))
process.on("SIGHUP", () => fail("terminated", "SIGHUP"))

render(() => <App />, {
  backgroundColor: fallbackTheme.colors.surface,
  exitOnCtrlC: false,
  targetFps: 30,
})
