import type { Metadata } from "next";
import { cookies } from "next/headers";
import { connection } from "next/server";
import { Announcer } from "@/components/announcer";
import { Providers } from "@/components/providers";
import { Toaster } from "@/components/toaster";
import { Tooltips } from "@/components/tooltips";
import { themeFrom } from "@/lib/theme";
import "./styles/app.css";

export const metadata: Metadata = {
  title: "Meridian",
  icons: { icon: { url: "/icon.svg", type: "image/svg+xml" } }
};

// The document is rendered per request: its scripts need that request's
// nonce, and the theme comes from a cookie so the page never flashes. That
// is all the server renders. Every page reads the API from the browser.
const RootLayout = async ({
  children
}: Readonly<{ children: React.ReactNode }>) => {
  await connection();
  const theme = themeFrom((await cookies()).get("theme")?.value);
  return (
    <html lang="en" data-theme={theme ?? undefined}>
      <head>
        <meta name="color-scheme" content="light dark" />
      </head>
      <body>
        <Providers>{children}</Providers>
        <Announcer />
        <Tooltips />
        <Toaster />
      </body>
    </html>
  );
};

export default RootLayout;
