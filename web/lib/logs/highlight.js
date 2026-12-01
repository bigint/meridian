// The filter's matches in a line, marked over its runs of text.

const MAX_MARKS = 200 // highlights drawn in one line

// Lower case that never changes a text's length, so match offsets from the
// lower-cased copy still point into the original.
export function lowerOf(text) {
  const lower = text.toLowerCase()
  if (lower.length === text.length) return lower
  return Array.from(text, (character) => {
    const small = character.toLowerCase()
    return small.length === character.length ? small : character
  }).join("")
}

// [from, to) offsets of each match of an already lower-cased query.
export function matchRanges(lower, query) {
  const ranges = []
  for (
    let from = lower.indexOf(query);
    from !== -1 && ranges.length < MAX_MARKS;
    from = lower.indexOf(query, from + query.length)
  ) {
    ranges.push([from, from + query.length])
  }
  return ranges
}

// The segments split at the ranges (offsets into the segments' joined
// text): each run keeps its classes, and its parts say which are marked.
// Ranges past the end of the text mark nothing.
export function markRuns(segments, ranges) {
  const runs = []
  let offset = 0

  for (const { text, classes } of segments) {
    const parts = []
    let cursor = 0

    for (const [from, to] of ranges) {
      const start = Math.max(from - offset, cursor),
        stop = Math.min(to - offset, text.length)
      if (stop <= start) continue
      if (start > cursor)
        parts.push({ text: text.slice(cursor, start), mark: false })
      parts.push({ text: text.slice(start, stop), mark: true })
      cursor = stop
    }
    if (cursor < text.length)
      parts.push({ text: text.slice(cursor), mark: false })
    runs.push({ classes, parts })
    offset += text.length
  }
  return runs
}
