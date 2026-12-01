export function openLive(
  params: Record<string, string | number>,
  handlers: {
    received: (data: unknown, type: string) => void
    connected?: () => void
    disconnected?: () => void
    rejected?: () => void
  },
): { close(): void }
