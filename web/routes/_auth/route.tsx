import { createFileRoute, Outlet } from "@tanstack/react-router";

// Signing in and first run: one card in the middle of the page.
const AuthLayout = () => {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full justify-center py-12">
        <Outlet />
      </main>
    </div>
  );
};

export const Route = createFileRoute("/_auth")({ component: AuthLayout });
