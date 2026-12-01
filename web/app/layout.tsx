import type { Metadata } from "next"
import { cookies } from "next/headers"
import { connection } from "next/server"
import { Tooltips } from "@/components/tooltips"
import { themeFrom } from "@/lib/theme"
import "./styles/application.css"
import "./styles/badges.css"
import "./styles/base.css"
import "./styles/blocks.css"
import "./styles/board.css"
import "./styles/buttons.css"
import "./styles/colors.css"
import "./styles/layout.css"
import "./styles/live.css"
import "./styles/logs.css"
import "./styles/map.css"
import "./styles/utilities.css"

export const metadata: Metadata = {
  title: "Meridian",
  icons: { icon: { url: "/icon.svg", type: "image/svg+xml" } },
}

// Every page renders per request: its scripts need that request's nonce.
export default async function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  await connection()
  const theme = themeFrom((await cookies()).get("theme")?.value)
  return (
    <html lang="en" data-theme={theme ?? undefined}>
      <head>
        <meta name="color-scheme" content="light dark" />
      </head>
      <body>
        {children}
        <Tooltips />
      </body>
    </html>
  )
}
