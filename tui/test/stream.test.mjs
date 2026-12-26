import { test } from "node:test"
import assert from "node:assert/strict"
import { StreamBuffer } from "../src/stream.ts"

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

test("clearing the transcript drops buffered deltas instead of resurrecting them", async () => {
  const flushed = []
  const stream = new StreamBuffer((chunk) => flushed.push(chunk), 10)
  stream.push("text", "partial reply from before the clear")
  stream.push("reasoning", "still thinking")
  // /clear runs between the delta and the throttled flush.
  stream.drop()
  await wait(40)
  assert.deepEqual(flushed, [])
})

test("deltas inside one window flush once", async () => {
  const flushed = []
  const stream = new StreamBuffer((chunk) => flushed.push(chunk), 10)
  stream.push("text", "hello ")
  stream.push("reasoning", "weighing options")
  stream.push("text", "world")
  await wait(40)
  assert.deepEqual(flushed, [{ text: "hello world", reasoning: "weighing options" }])
})

test("a cleared buffer keeps working for the next message", async () => {
  const flushed = []
  const stream = new StreamBuffer((chunk) => flushed.push(chunk), 10)
  stream.push("text", "stale")
  stream.drop()
  stream.push("text", "fresh")
  await wait(40)
  assert.deepEqual(flushed, [{ text: "fresh", reasoning: "" }])
})
