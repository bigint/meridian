// A <script type="application/ld+json"> for a route's head, so search
// engines read what a page is. "<" is escaped so the JSON can't end the
// script early.
export const jsonLd = (data: object) => ({
  type: "application/ld+json",
  children: JSON.stringify({
    "@context": "https://schema.org",
    ...data
  }).replace(/</g, "\\u003c")
});
