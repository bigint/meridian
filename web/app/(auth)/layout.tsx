import Link from "next/link";
import { Icon } from "@/components/icon";

export default function AuthLayout({
  children
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full max-w-sm flex-col gap-6 py-12">
        <Link
          href="/"
          className="flex items-center justify-center gap-2 text-lg font-semibold"
        >
          <Icon name="logo" className="text-accent" size={24} /> Meridian
        </Link>
        <div className="flex flex-col gap-5 rounded-lg border border-line bg-canvas p-6">
          {children}
        </div>
      </main>
    </div>
  );
}
