// healthz tells the Rust server's supervisor the Next.js server is up.
export const GET = () => {
  return new Response("ok", {
    headers: { "Content-Type": "text/plain; charset=utf-8" }
  });
};
