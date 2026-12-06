# Meridian rules

- Never release unless the user explicitly asks for a release in their own words. Releasing means pushing a `v*` tag (which starts `.github/workflows/release.yml`), making a GitHub release, or upgrading the production servers with `install.sh --version`. Committing and pushing to `main` is not a release; it only runs CI.
- Never commit unless the user explicitly asks for a commit in their own words. When a change is finished, leave it uncommitted and say so.
