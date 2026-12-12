import type { BaseLayoutProps } from "fumadocs-ui/layouts/shared";

export const repoUrl = "https://github.com/bigint/meridian";

// The globe from the app's icon, drawn in the text colour.
const Logo = () => (
  <svg aria-hidden="true" className="size-5" viewBox="0 0 32 32">
    <g fill="none" stroke="currentColor" strokeWidth="2.5">
      <circle cx="16" cy="16" r="13" />
      <ellipse cx="16" cy="16" rx="5.5" ry="13" />
    </g>
  </svg>
);

export const baseOptions = (): BaseLayoutProps => ({
  nav: {
    title: (
      <>
        <Logo />
        <span className="font-medium">Meridian</span>
      </>
    )
  },
  githubUrl: repoUrl
});
