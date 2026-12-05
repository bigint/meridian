// contentSecurityPolicy is the policy for one response. Scripts run only from
// this origin or with the request's nonce. In development, React's error
// overlay needs eval and inline styles, so dev adds both; production never
// does.
export const contentSecurityPolicy = (nonce: string, dev: boolean): string => {
  const directives = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${dev ? " 'unsafe-eval'" : ""}`,
    `style-src 'self'${dev ? " 'unsafe-inline'" : ""}`,
    "img-src 'self' data: https://gravatar.com",
    "font-src 'self'",
    "connect-src 'self'",
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "frame-ancestors 'none'"
  ];
  return directives.join("; ");
};
