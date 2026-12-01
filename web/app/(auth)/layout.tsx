import Link from "next/link"
import { Icon } from "@/components/icon"

export default function AuthLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <div className="auth">
      <main className="auth__column">
        <Link href="/" className="auth__brand">
          <Icon name="logo" className="txt-accent" size={24} /> Meridian
        </Link>
        <div className="auth__card">{children}</div>
      </main>
    </div>
  )
}
