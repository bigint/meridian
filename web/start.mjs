// Runs the standalone server. The Go server writes the internal token as the
// first line of this process's stdin, so it is in no command line or
// environment another user could read. Then it holds stdin open and closes it
// to stop us: it can't signal a process that runs as another user.
process.stdin.setEncoding("utf8")
process.stdin.on("error", () => process.exit(0))

const token = await new Promise((resolve) => {
  let buffered = ""
  const onData = (chunk) => {
    buffered += chunk
    const end = buffered.indexOf("\n")
    if (end < 0) return
    process.stdin.off("data", onData)
    process.stdin.off("end", onEnd)
    resolve(buffered.slice(0, end))
  }
  const onEnd = () => {
    console.error("start.mjs: stdin ended before the internal token")
    process.exit(1)
  }
  process.stdin.on("data", onData)
  process.stdin.on("end", onEnd)
})

process.env.MERIDIAN_INTERNAL_TOKEN = token
process.stdin.on("end", () => process.exit(0))
process.stdin.resume()
await import("./server.js")
