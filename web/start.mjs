// Runs the standalone server. Meridian's server holds this process's stdin
// open and closes it to stop us: it can't signal a process that runs as
// another user.
process.stdin.on("error", () => process.exit(0));
process.stdin.on("end", () => process.exit(0));
process.stdin.resume();
await import("./server.js");
