// healthz tells the Go supervisor the Next.js server is up.
export const GET = () => {
  return new Response("ok", {
    headers: { "Content-Type": "text/plain; charset=utf-8" }
  });
};
