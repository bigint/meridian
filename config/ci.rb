# Run using bin/ci. Every check that must pass before a change lands.

CI.run do
  step "Setup", "bin/setup --skip-server"

  step "Style: Ruby", "bin/rubocop"

  step "Security: Gem audit", "bin/bundler-audit"
  step "Security: Brakeman code analysis", "bin/brakeman --quiet --no-pager --exit-on-warn --exit-on-error"

  step "Tests: Rails", "bin/rails test"

  step "Agent: vet", "cd agent && go vet ./..."
  step "Agent: staticcheck", "cd agent && $(go env GOPATH)/bin/staticcheck ./..."
  step "Agent: test", "cd agent && go test -race ./..."

  step "Parser: same script as Rails", "cmp bin/kamal-parse parser/kamal-parse && test \"$(grep -m1 '^    kamal (' Gemfile.lock)\" = \"$(grep -m1 '^    kamal (' parser/Gemfile.lock)\""
  step "Parser: same Ruby as the image", %(test "$(sed 's/^ruby-//' .ruby-version)" = "$(sed -n 's/^ARG RUBY_VERSION=//p' Dockerfile.next)")
  # The parser's gems are installed before bin/ci, outside any Bundler (see
  # .github/workflows/ci.yml). This runs under the Rails app's, whose RUBYOPT,
  # BUNDLE_GEMFILE, BUNDLE_LOCKFILE and GEM_HOME point at the Rails bundle, so
  # check from the environment as it was before it.
  Bundler.with_unbundled_env do
    step "Parser: gems installed", "cd parser && bundle check"
  end

  step "Server: vet", "cd server && go vet ./..."
  step "Server: staticcheck", "cd server && $(go env GOPATH)/bin/staticcheck ./..."
  step "Server: govulncheck", "cd server && $(go env GOPATH)/bin/govulncheck ./..."
  step "Server: generated code is current", "cd server && go generate ./... && git diff --exit-code -- ."
  step "Server: test", "cd server && go test -race ./..."
  step "Web: install", "cd web && pnpm install --frozen-lockfile"
  step "Web: audit", "cd web && pnpm audit --prod --audit-level high"
  step "Web: generated types are current", "cd web && pnpm generate && git diff --exit-code -- lib/api"
  step "Web: lint", "cd web && pnpm lint"
  step "Web: types", "cd web && pnpm typecheck"
  step "Web: test", "cd web && pnpm test"
  step "Web: end to end", "cd web && pnpm exec playwright install --with-deps chromium && pnpm e2e"
end
