export type StreamChunk = { text: string; reasoning: string }

// StreamBuffer coalesces streamed deltas into at most one flush per interval.
// A fast model sends hundreds of deltas a second and each store write used to
// rebuild the whole message, starving the frame loop until the heap ran out.
export class StreamBuffer {
  private text = ""
  private reasoning = ""
  private timer: ReturnType<typeof setTimeout> | undefined
  private readonly onFlush: (chunk: StreamChunk) => void
  private readonly delayMs: number

  constructor(onFlush: (chunk: StreamChunk) => void, delayMs = 33) {
    this.onFlush = onFlush
    this.delayMs = delayMs
  }

  push(kind: "text" | "reasoning", value: string): void {
    if (kind === "text") this.text += value
    else this.reasoning += value
    if (this.timer) return
    this.timer = setTimeout(() => {
      this.timer = undefined
      this.flush()
    }, this.delayMs)
  }

  // flush emits what is buffered and cancels the pending timer.
  flush(): void {
    this.cancel()
    if (!this.text && !this.reasoning) return
    const chunk: StreamChunk = { text: this.text, reasoning: this.reasoning }
    this.text = ""
    this.reasoning = ""
    this.onFlush(chunk)
  }

  // drop discards buffered deltas without emitting them. Clearing the
  // transcript calls it so a pending timer cannot put a cleared partial reply
  // back on screen.
  drop(): void {
    this.cancel()
    this.text = ""
    this.reasoning = ""
  }

  private cancel(): void {
    if (!this.timer) return
    clearTimeout(this.timer)
    this.timer = undefined
  }
}
