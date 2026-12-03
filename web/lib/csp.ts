// contentSecurityPolicy is the policy for one response. Scripts run only from
// this origin or with the request's nonce. In development, React's error
// overlay needs eval and inline styles, so dev adds both; production never
// does.
export function contentSecurityPolicy(nonce: string, dev: boolean): string {
  const directives = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${dev ? " 'unsafe-eval'" : ""}`,
    `style-src 'self'${dev ? " 'unsafe-inline'" : ""}`,
    "img-src 'self' data:",
    "font-src 'self'",
    "connect-src 'self'",
    "object-src 'none'",
    "base-uri 'self'",
    // The Create GitHub App form posts its manifest to github.com.
    "form-action 'self' https://github.com",
    "frame-ancestors 'none'"
  ];
  return directives.join("; ");
}
