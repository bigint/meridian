// The browser's end of /live: one WebSocket per stream, reconnecting with
// backoff, saying "renew" every RENEW_EVERY so the agents keep streaming
// while the page is open. A stream the server turns down (signed out, or a
// grant that lapsed) is "rejected": only a reload can tell, so it stops.
const RENEW_EVERY = 10_000
const RETRY_FIRST = 1_000
const RETRY_MAX = 30_000

export function openLive(
  params,
  { received, connected, disconnected, rejected },
) {
  const query = new URLSearchParams(params).toString()
  const scheme = location.protocol === "https:" ? "wss:" : "ws:"
  const url = `${scheme}//${location.host}/live?${query}`
  let socket = null
  let closed = false
  let retry = RETRY_FIRST
  let timer = null
  let renewer = null

  function open() {
    if (closed) return
    socket = new WebSocket(url)
    let confirmed = false
    socket.onmessage = (event) => {
      let message
      try {
        message = JSON.parse(event.data)
      } catch {
        return
      }
      if (message.type === "confirm") {
        confirmed = true
        retry = RETRY_FIRST
        connected?.()
      } else if (message.data) {
        received(message.data, message.type)
      }
    }
    socket.onclose = async () => {
      clearInterval(renewer)
      if (closed) return
      disconnected?.()
      if (!confirmed && (await refused())) {
        rejected?.()
        return
      }
      timer = setTimeout(open, retry)
      retry = Math.min(retry * 2, RETRY_MAX)
    }
    renewer = setInterval(() => {
      if (socket.readyState === WebSocket.OPEN) socket.send("renew")
    }, RENEW_EVERY)
  }

  // A plain request to the same address says why an upgrade failed: the
  // server answers 401, 403 or 404 before it would upgrade.
  async function refused() {
    try {
      const response = await fetch(`/live?${query}`, {
        credentials: "same-origin",
      })
      return [401, 403, 404].includes(response.status)
    } catch {
      return false
    }
  }

  open()
  return {
    close() {
      closed = true
      clearTimeout(timer)
      clearInterval(renewer)
      socket?.close()
    },
  }
}
