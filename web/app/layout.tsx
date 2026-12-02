import type { Metadata } from "next"
import { cookies } from "next/headers"
import { connection } from "next/server"
import { Tooltips } from "@/components/tooltips"
import { themeFrom } from "@/lib/theme"
import "./styles/app.css"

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
