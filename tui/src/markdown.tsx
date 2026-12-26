import { For, Show, createMemo } from "solid-js"
import { TextAttributes } from "@opentui/core"
import type { ThemeColors } from "./protocol.js"

type InlineToken = { text: string; kind: "plain" | "code" | "bold" | "italic" | "link" }
type CellLine = InlineToken[]
type StyledChar = { text: string; kind: InlineToken["kind"]; width: number }

const inlinePattern = /(`[^`]+`|\*\*[^*]+\*\*|\*[^*]+\*|\[[^\]]+\]\([^)]+\)|https?:\/\/[^\s)]+)/g

function inlineTokens(value: string): InlineToken[] {
  const out: InlineToken[] = []
  let last = 0
  for (const match of value.matchAll(inlinePattern)) {
    const index = match.index ?? 0
    if (index > last) out.push({ text: value.slice(last, index), kind: "plain" })
    const token = match[0]
    if (token.startsWith("`")) out.push({ text: token.slice(1, -1), kind: "code" })
    else if (token.startsWith("**")) out.push({ text: token.slice(2, -2), kind: "bold" })
    else if (token.startsWith("*")) out.push({ text: token.slice(1, -1), kind: "italic" })
    else if (token.startsWith("http")) out.push({ text: token, kind: "link" })
    else {
      const link = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(token)
      out.push({ text: link?.[1] ?? token, kind: "link" })
    }
    last = index + token.length
  }
  if (last < value.length) out.push({ text: value.slice(last), kind: "plain" })
  return out
}

function inlineNode(token: InlineToken, colors: ThemeColors) {
  switch (token.kind) {
    case "code":
      return <span style={{ fg: colors.code }}>{token.text}</span>
    case "bold":
      return <strong>{token.text}</strong>
    case "italic":
      return <em>{token.text}</em>
    case "link":
      return <u><span style={{ fg: colors.link }}>{token.text}</span></u>
    default:
      return token.text
  }
}

function reconcileTokens(previous: InlineToken[], next: InlineToken[]): InlineToken[] {
  if (previous.length === 0) return next
  let changed = previous.length !== next.length
  const out = next.map((token, index) => {
    const prior = previous[index]
    if (prior && prior.kind === token.kind && prior.text === token.text) return prior
    changed = true
    return token
  })
  return changed ? out : previous
}

function Inline(props: { value: string; colors: ThemeColors }) {
  const tokens = createMemo<InlineToken[]>((previous) => reconcileTokens(previous ?? [], inlineTokens(props.value)))
  return <For each={tokens()}>{(token) => inlineNode(token, props.colors)}</For>
}

function DiffLine(props: { line: string; colors: ThemeColors }) {
  const color = createMemo(() => {
    if (props.line.startsWith("+++") || props.line.startsWith("---")) return props.colors.faint
    if (props.line.startsWith("@@")) return props.colors.accent2
    if (props.line.startsWith("+")) return props.colors.green
    if (props.line.startsWith("-")) return props.colors.red
    return props.colors.dim
  })
  return (
    <text fg={color()} wrapMode="none" truncate selectable selectionBg={props.colors.accent} selectionFg={props.colors.ink}>
      {props.line || " "}
    </text>
  )
}

function CodeBlock(props: { lines: string[]; lang: string; colors: ThemeColors }) {
  const diff = () => ["diff", "patch"].includes(props.lang.toLowerCase())
  return (
    <box
      flexDirection="column"
      backgroundColor={props.colors.panel}
      border={["left"]}
      borderColor={props.colors.border}
      paddingLeft={1}
      paddingRight={1}
      marginTop={1}
      marginBottom={1}
    >
      <text fg={props.colors.accent2} attributes={TextAttributes.BOLD}>
        {props.lang || "code"}
      </text>
      <For each={props.lines}>
        {(line) =>
          diff() ? (
            <DiffLine line={line} colors={props.colors} />
          ) : (
            <text fg={props.colors.code} wrapMode="none" truncate selectable selectionBg={props.colors.accent} selectionFg={props.colors.ink}>
              {line || " "}
            </text>
          )
        }
      </For>
    </box>
  )
}

type Block =
  | { kind: "blank" }
  | { kind: "text"; text: string; heading?: number; bullet?: boolean; number?: string; quote?: boolean; indent?: number }
  | { kind: "rule" }
  | { kind: "code"; lines: string[]; lang: string }
  | { kind: "table"; rows: string[][]; header: boolean }

function blocks(value: string): Block[] {
  const lines = value.replace(/\r\n/g, "\n").split("\n")
  const out: Block[] = []
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i] ?? ""
    const trimmed = raw.trim()
    if (trimmed.startsWith("```")) {
      const lang = trimmed.slice(3).trim()
      const code: string[] = []
      i++
      while (i < lines.length && !(lines[i] ?? "").trim().startsWith("```")) {
        code.push(lines[i] ?? "")
        i++
      }
      out.push({ kind: "code", lines: code, lang })
      continue
    }
    if (!trimmed) {
      out.push({ kind: "blank" })
      continue
    }
    if (/^([-*_])\1\1+$/.test(trimmed)) {
      out.push({ kind: "rule" })
      continue
    }
    if (trimmed.includes("|") && i + 1 < lines.length && /^\s*\|?[\s:-]+\|[\s:|-]*$/.test(lines[i + 1] ?? "")) {
      const rows: string[][] = [splitRow(trimmed)]
      i += 2
      while (i < lines.length && (lines[i] ?? "").trim().includes("|")) {
        rows.push(splitRow(lines[i] ?? ""))
        i++
      }
      i--
      out.push({ kind: "table", rows, header: true })
      continue
    }
    const heading = /^(#{1,6})\s+(.*)$/.exec(trimmed)
    if (heading) {
      out.push({ kind: "text", text: heading[2] ?? "", heading: heading[1]?.length ?? 1 })
      continue
    }
    if (/^[-*+]\s+/.test(trimmed)) {
      out.push({ kind: "text", text: trimmed.replace(/^[-*+]\s+/, ""), bullet: true, indent: listIndent(raw) })
      continue
    }
    const numbered = /^(\d+[.)])\s+(.*)$/.exec(trimmed)
    if (numbered) {
      out.push({ kind: "text", text: numbered[2] ?? "", number: numbered[1], indent: listIndent(raw) })
      continue
    }
    if (trimmed.startsWith("> ")) {
      out.push({ kind: "text", text: trimmed.slice(2), quote: true })
      continue
    }
    out.push({ kind: "text", text: raw.trimEnd() })
  }
  return out
}

function listIndent(raw: string): number {
  return Math.min(6, Math.floor((raw.length - raw.trimStart().length) / 2))
}

function splitRow(line: string): string[] {
  return line
    .trim()
    .replace(/^\|/, "")
    .replace(/\|$/, "")
    .split("|")
    .map((cell) => cell.trim())
}

function plainCell(value: string): string {
  return value
    .replace(/`([^`]*)`/g, "$1")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/\*([^*]+)\*/g, "$1")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
}

const minColumnWidth = 4
const minReadableColumnWidth = 6
const maxColumnWidth = 64

// charWidth treats East Asian and emoji code points as two cells and combining
// marks as zero, so borders stay aligned with what the terminal actually draws.
function charWidth(ch: string): number {
  const code = ch.codePointAt(0) ?? 0
  if (code === 0 || code < 32 || (code >= 0x7f && code < 0xa0)) return 0
  if (code >= 0x0300 && code <= 0x036f) return 0
  if (
    (code >= 0x1100 && code <= 0x115f) ||
    (code >= 0x2e80 && code <= 0xa4cf) ||
    (code >= 0xac00 && code <= 0xd7a3) ||
    (code >= 0xf900 && code <= 0xfaff) ||
    (code >= 0xfe10 && code <= 0xfe19) ||
    (code >= 0xfe30 && code <= 0xfe6f) ||
    (code >= 0xff00 && code <= 0xff60) ||
    (code >= 0xffe0 && code <= 0xffe6) ||
    (code >= 0x1f300 && code <= 0x1f64f) ||
    (code >= 0x1f900 && code <= 0x1f9ff) ||
    (code >= 0x20000 && code <= 0x3fffd)
  ) {
    return 2
  }
  return 1
}

function textWidth(value: string): number {
  let width = 0
  for (const ch of value) width += charWidth(ch)
  return width
}

function tokensWidth(tokens: CellLine): number {
  let width = 0
  for (const token of tokens) width += textWidth(token.text)
  return width
}

// tableWidth covers the left border, one space of padding per side of every
// column, the separators between columns, and the right border.
function tableWidth(widths: number[]): number {
  return widths.reduce((sum, width) => sum + width, 0) + widths.length * 3 + 1
}

// fitColumns shares the available content budget proportionally to how much
// each column wants, never dropping below minColumnWidth. It returns null when
// even that would be too cramped to read, which triggers the stacked layout.
function fitColumns(natural: number[], available: number): number[] | null {
  const count = natural.length
  const budget = available - (count * 3 + 1)
  if (budget < count * minReadableColumnWidth) return null
  const extra = budget - count * minColumnWidth
  const weights = natural.map((width) => Math.max(0, width - minColumnWidth))
  const weightSum = weights.reduce((sum, weight) => sum + weight, 0)
  if (weightSum === 0) return natural.map(() => minColumnWidth)
  const widths = weights.map((weight) => minColumnWidth + Math.floor((extra * weight) / weightSum))
  const remainders = weights
    .map((weight, index) => {
      const exact = (extra * weight) / weightSum
      return { index, remainder: exact - Math.floor(exact) }
    })
    .sort((a, b) => b.remainder - a.remainder)
  let left = budget - widths.reduce((sum, width) => sum + width, 0)
  while (left > 0) {
    let added = false
    for (const { index } of remainders) {
      if (left <= 0) break
      if ((widths[index] ?? 0) < (natural[index] ?? 0)) {
        widths[index] = (widths[index] ?? 0) + 1
        left--
        added = true
      }
    }
    if (!added) break
  }
  return widths
}

function styledChars(tokens: InlineToken[]): StyledChar[] {
  const out: StyledChar[] = []
  for (const token of tokens) {
    for (const ch of token.text) out.push({ text: ch, kind: token.kind, width: charWidth(ch) })
  }
  return out
}

function charsToTokens(chars: StyledChar[]): CellLine {
  const out: CellLine = []
  for (const char of chars) {
    const last = out[out.length - 1]
    if (last && last.kind === char.kind) last.text += char.text
    else out.push({ text: char.text, kind: char.kind })
  }
  return out
}

function trimChars(chars: StyledChar[]): StyledChar[] {
  let start = 0
  let end = chars.length
  while (start < end && ((chars[start]?.text ?? "") === " " || (chars[start]?.text ?? "") === "\t")) start++
  while (end > start && ((chars[end - 1]?.text ?? "") === " " || (chars[end - 1]?.text ?? "") === "\t")) end--
  return chars.slice(start, end)
}

// wrapCell word-wraps a cell into styled lines, hard-breaking words that are
// longer than the column so inline formatting survives wrapping.
function wrapCell(value: string, width: number): CellLine[] {
  const chars = styledChars(inlineTokens(value))
  const limit = Math.max(1, width)
  const lines: CellLine[] = []
  let line: StyledChar[] = []
  let lineWidth = 0
  let lastBreak = -1
  // breakLine closes the current line at cut and carries the overflow onto a
  // fresh line. Only the part before cut is emitted, so no word is drawn twice.
  const breakLine = (cut: number) => {
    const rest = line.slice(cut)
    lines.push(charsToTokens(trimChars(line.slice(0, cut))))
    line = []
    lineWidth = 0
    lastBreak = -1
    for (const carried of rest) {
      line.push(carried)
      lineWidth += carried.width
      if (carried.text === " ") lastBreak = line.length
    }
  }
  for (const char of chars) {
    if (char.text === "\n") {
      breakLine(line.length)
      continue
    }
    while (lineWidth + char.width > limit && line.length > 0) {
      breakLine(lastBreak > 0 ? lastBreak : line.length)
    }
    line.push(char)
    lineWidth += char.width
    if (char.text === " ") lastBreak = line.length
  }
  lines.push(charsToTokens(trimChars(line)))
  return lines
}

type FittedTableLayout = {
  widths: number[]
  cells: CellLine[][][]
  heights: number[]
}

function FittedTable(props: { layout: FittedTableLayout; colors: ThemeColors }) {
  const borderLine = (left: string, middle: string, right: string) => (
    <text fg={props.colors.border} wrapMode="none">
      {left + props.layout.widths.map((width) => "─".repeat(width + 2)).join(middle) + right}
    </text>
  )
  return (
    <box flexDirection="column" marginTop={1} marginBottom={1}>
      {borderLine("┌", "┬", "┐")}
      <For each={props.layout.cells}>
        {(cells, row) => (
          <>
            <For each={Array.from({ length: props.layout.heights[row()] ?? 1 }, (_, line) => line)}>
              {(line) => (
                <text
                  wrapMode="none"
                  fg={props.colors.text}
                  attributes={row() === 0 ? TextAttributes.BOLD : undefined}
                  selectable
                  selectionBg={props.colors.accent}
                  selectionFg={props.colors.ink}
                >
                  <span style={{ fg: props.colors.border }}>│</span>
                  <For each={props.layout.widths}>
                    {(width, column) => {
                      const tokens = () => cells[column()]?.[line] ?? []
                      return (
                        <>
                          <span> </span>
                          <For each={tokens()}>{(token) => inlineNode(token, props.colors)}</For>
                          <span style={{ fg: props.colors.border }}>
                            {" ".repeat(Math.max(0, width - tokensWidth(tokens())) + 1)}
                          </span>
                          <span style={{ fg: props.colors.border }}>│</span>
                        </>
                      )
                    }}
                  </For>
                </text>
              )}
            </For>
            <Show when={row() === 0}>{borderLine("├", "┼", "┤")}</Show>
          </>
        )}
      </For>
      {borderLine("└", "┴", "┘")}
    </box>
  )
}

// StackedTable is the fallback for tables that cannot keep readable columns:
// each field becomes "Header: value" and wraps like ordinary prose.
function StackedTable(props: { rows: string[][]; colors: ThemeColors }) {
  const header = () => props.rows[0] ?? []
  const hasHeader = () => props.rows.length > 1
  const body = () => (hasHeader() ? props.rows.slice(1) : props.rows)
  return (
    <box
      flexDirection="column"
      marginTop={1}
      marginBottom={1}
      border={["left"]}
      borderColor={props.colors.border}
      paddingLeft={1}
      paddingRight={1}
    >
      <For each={body()}>
        {(cells, row) => (
          <box flexDirection="column" marginTop={row() > 0 ? 1 : 0}>
            <For each={cells}>
              {(cell, column) => (
                <Show when={cell.trim().length > 0}>
                  <text
                    wrapMode="word"
                    fg={props.colors.text}
                    selectable
                    selectionBg={props.colors.accent}
                    selectionFg={props.colors.ink}
                  >
                    <Show when={hasHeader() && (header()[column()] ?? "").trim().length > 0}>
                      <strong>{header()[column()]}</strong>
                      <span style={{ fg: props.colors.dim }}>: </span>
                    </Show>
                    <Inline value={cell} colors={props.colors} />
                  </text>
                </Show>
              )}
            </For>
          </box>
        )}
      </For>
    </box>
  )
}

function Table(props: { rows: string[][]; colors: ThemeColors; width: number }) {
  const cols = createMemo(() => Math.max(...props.rows.map((row) => row.length), 1))
  const layout = createMemo((): FittedTableLayout | null => {
    const count = cols()
    const natural = Array.from({ length: count }, () => 1)
    for (const row of props.rows) {
      for (let i = 0; i < count; i++) {
        natural[i] = Math.max(natural[i] ?? 1, Math.min(textWidth(plainCell(row[i] ?? "")), maxColumnWidth))
      }
    }
    const available = Math.max(8, Math.floor(props.width))
    let widths = natural
    if (tableWidth(natural) > available) {
      const fitted = fitColumns(natural, available)
      if (!fitted) return null
      widths = fitted
    }
    const cells = props.rows.map((row) => widths.map((width, column) => wrapCell(row[column] ?? "", width)))
    const heights = cells.map((row) => Math.max(1, ...row.map((cell) => cell.length)))
    return { widths, cells, heights }
  })
  return (
    <Show when={layout()} fallback={<StackedTable rows={props.rows} colors={props.colors} />}>
      <FittedTable layout={layout()!} colors={props.colors} />
    </Show>
  )
}

// sameBlock compares two parsed blocks by value so a streaming delta that only
// changes the tail keeps every earlier block identical.
function sameBlock(a: Block, b: Block): boolean {
  if (a.kind !== b.kind) return false
  if (a.kind === "blank" || a.kind === "rule") return true
  if (a.kind === "text" && b.kind === "text") {
    return (
      a.text === b.text &&
      a.heading === b.heading &&
      a.bullet === b.bullet &&
      a.number === b.number &&
      a.quote === b.quote &&
      a.indent === b.indent
    )
  }
  if (a.kind === "code" && b.kind === "code") {
    return a.lang === b.lang && a.lines.length === b.lines.length && a.lines.every((line, index) => line === b.lines[index])
  }
  if (a.kind === "table" && b.kind === "table") {
    return (
      a.header === b.header &&
      a.rows.length === b.rows.length &&
      a.rows.every(
        (row, index) => row.length === b.rows[index]?.length && row.every((cell, column) => cell === b.rows[index]?.[column]),
      )
    )
  }
  return false
}

// reconcileBlocks keeps the identity of blocks that did not change. Without it
// <For> treats every delta as a whole new message, tears down and rebuilds the
// renderable tree, and opentui 0.8 leaks the discarded nodes until the heap
// limit aborts the process.
function reconcileBlocks(previous: Block[], next: Block[]): Block[] {
  if (previous.length === 0) return next
  let changed = previous.length !== next.length
  const out = next.map((block, index) => {
    const prior = previous[index]
    if (prior && sameBlock(prior, block)) return prior
    changed = true
    return block
  })
  return changed ? out : previous
}

export function Markdown(props: { text: string; colors: ThemeColors; streaming?: boolean; width?: number }) {
  const parsed = createMemo<Block[]>((previous) => reconcileBlocks(previous ?? [], blocks(props.text)))
  const width = () => Math.max(12, Math.floor(props.width ?? 100))
  return (
    <box flexDirection="column">
      <For each={parsed()}>
        {(block, index) => {
          switch (block.kind) {
            case "blank":
              return <text> </text>
            case "rule":
              return <text fg={props.colors.border}>{"─".repeat(Math.max(4, Math.min(width(), 48)))}</text>
            case "code":
              return <CodeBlock lines={block.lines} lang={block.lang} colors={props.colors} />
            case "table":
              return <Table rows={block.rows} colors={props.colors} width={width()} />
            case "text": {
              const last = () => index() === parsed().length - 1
              const heading = block.heading ?? 0
              return (
                <text
                  wrapMode="word"
                  selectable
                  selectionBg={props.colors.accent}
                  selectionFg={props.colors.ink}
                  fg={
                    heading
                      ? props.colors.warn
                      : block.quote
                        ? props.colors.dim
                        : props.colors.text
                  }
                  attributes={heading ? TextAttributes.BOLD : block.quote ? TextAttributes.ITALIC : undefined}
                  paddingLeft={(block.quote ? 1 : 0) + (block.indent ?? 0) * 2}
                >
                  <Show when={heading > 0}>
                    <span style={{ fg: props.colors.faint }}>{"#".repeat(heading)}{" "}</span>
                  </Show>
                  <Show when={block.bullet}>
                    <span style={{ fg: props.colors.accent }}>• </span>
                  </Show>
                  <Show when={block.number}>
                    <span style={{ fg: props.colors.accent }}>{block.number} </span>
                  </Show>
                  <Show when={block.quote}>
                    <span style={{ fg: props.colors.accent2 }}>│ </span>
                  </Show>
                  <Inline value={block.text} colors={props.colors} />
                  <Show when={props.streaming && last()}>
                    <span style={{ fg: props.colors.accent }}>▍</span>
                  </Show>
                </text>
              )
            }
          }
        }}
      </For>
    </box>
  )
}
