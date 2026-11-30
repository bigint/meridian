# GitHub through a GitHub App installation, so Meridian only ever has the
# access the App was granted. For homelabs and local development a token
# (GITHUB_TOKEN, a fine-grained or classic personal access token) can stand
# in for the App; then every call is made as that token's owner.
class GitHost::GitHub
  TOKENS = Concurrent::Map.new

  # GitHub answers a write whose blob SHA is stale with "<path> does not
  # match <sha>", or '"sha" wasn't supplied' when the file appeared since it
  # was read. Other 409s and 422s, such as branch protection or repository
  # rules, are refusals the user has to see, not races to retry.
  STALE = /does not match|"sha" wasn't supplied/

  # How long to send nothing after GitHub says too many requests: what it
  # asks for, but at least the minute GitHub's guide advises when it doesn't
  # say. The hourly limit resets within the hour, so longer is a bad header.
  RATE_LIMIT_WAIT = 1.minute
  RATE_LIMIT_WAIT_MAX = 1.hour

  # Octokit sets no timeouts, so a request GitHub never answers waited on
  # Net::HTTP's 60 seconds, retried twice: three minutes of a job thread for
  # one call. Merged into Octokit's own options, which carry its headers.
  CONNECTION_OPTIONS = Octokit::Default.connection_options.deep_merge(request: { open_timeout: 5, timeout: 20 }).freeze

  # Files read in one GraphQL request (#files_at). Each is one node: a
  # request costs a single point of the GraphQL limit.
  FILES_PER_QUERY = 100

  class << self
    def app_id = setting(:app_id, "GITHUB_APP_ID")
    def private_key = setting(:private_key, "GITHUB_APP_PRIVATE_KEY")&.gsub("\\n", "\n")
    def api_endpoint = ENV.fetch("GITHUB_API_URL", "https://api.github.com/")

    # The GraphQL endpoint beside that API: /graphql on api.github.com and
    # api.<name>.ghe.com, /api/graphql on Enterprise Server (/api/v3).
    def graphql_url
      uri = URI(api_endpoint)
      path = uri.path.delete_suffix("/")
      uri.path = path.end_with?("/v3") ? "#{path.delete_suffix("/v3")}/graphql" : "#{path}/graphql"
      uri.to_s
    end

    # Where people browse that API's repositories: api.github.com and
    # api.<name>.ghe.com drop the "api.", and Enterprise Server drops /api/v3.
    def web_url
      uri = URI(api_endpoint)
      uri.host = uri.host.delete_prefix("api.")
      uri.path, uri.query, uri.fragment = "", nil, nil
      uri.to_s
    end
    def token = ENV["GITHUB_TOKEN"].presence || Rails.application.credentials.dig(:github, :token)
    def token_mode? = token.present? && !(app_id.present? && private_key.present?)
    def configured? = (app_id.present? && private_key.present?) || token.present?

    private
      def setting(name, env)
        ENV[env].presence || Rails.application.credentials.dig(:github, name)
      end
  end

  attr_reader :project

  def initialize(project)
    @project = project
  end

  def head_sha
    conditional("branches/#{project.default_branch}", ->(data) { data.commit.sha }) { client.branch(repo, project.default_branch, headers: it) }
  end

  # The branch's latest workflow runs, newest first, in GitHub's workflow_run shape.
  def workflow_runs
    conditional("runs/#{project.default_branch}", ->(data) { data.workflow_runs.map { it.to_attrs.deep_stringify_keys } }) do
      client.repository_workflow_runs(repo, branch: project.default_branch, per_page: 20, headers: it)
    end
  end

  # Every file at the commit. GitHub cuts a very large tree short and says
  # so; read as whole, it would look as if the missing configs were deleted.
  def tree(sha)
    request do
      tree = client.tree(repo, sha, recursive: true)
      raise GitHost::Error, "GitHub truncated the tree of #{sha.first(7)}: the repository has too many files to read" if tree.truncated

      tree.tree.select { it.type == "blob" }.map { GitHost::Entry.new(path: it.path, sha: it.sha) }
    end
  end

  def blob(sha)
    request { Base64.decode64(client.blob(repo, sha).content).force_encoding(Encoding::UTF_8) }
  end

  def commits(path:, limit:)
    request do
      # The committer date says when a commit landed on the branch, as the
      # API orders them. The author date says when it was written, which a
      # rebased or merged pull request carries over from days before.
      client.commits(repo, project.default_branch, path: path, per_page: limit).map do |commit|
        landed = commit.commit.committer&.date || commit.commit.author.date
        GitHost::Commit.new(sha: commit.sha, author: commit.commit.author.name, committed_at: landed, message: commit.commit.message)
      end
    end
  end

  def file(path, ref: project.default_branch)
    request do
      content = client.contents(repo, path: path, ref: ref)
      GitHost::Content.new(path: path, content: Base64.decode64(content.content).force_encoding(Encoding::UTF_8), sha: content.sha)
    end
  end

  # The text of each path at each commit: { [sha, path] => text }, nil where
  # the path didn't exist at that commit. A sync reads a version file at
  # every commit of its history; through the contents API that was a call
  # each, 4,000 of them for 200 apps. Here it is one request per
  # FILES_PER_QUERY files.
  def files_at(pairs)
    pairs.uniq.each_slice(FILES_PER_QUERY).each_with_object({}) do |batch, texts|
      variables = batch.each_with_index.to_h { |(sha, path), index| [ "e#{index}", "#{sha}:#{path}" ] }
      fields = variables.keys.map { "f#{it.delete_prefix("e")}: object(expression: $#{it}) { ... on Blob { text } }" }
      query = "query($owner: String!, $name: String!, #{variables.keys.map { "$#{it}: String!" }.join(", ")}) " \
        "{ repository(owner: $owner, name: $name) { #{fields.join(" ")} } }"
      owner, name = repo.split("/", 2)

      answer = request { client.post(self.class.graphql_url, JSON.generate(query: query, variables: { owner: owner, name: name, **variables })).to_attrs }
      found = answer.dig(:data, :repository) or
        raise GitHost::Error, Array(answer[:errors]).map { it[:message] }.join("; ").presence || "GitHub's GraphQL API answered without the repository"
      batch.each_with_index { |pair, index| texts[pair] = found.dig(:"f#{index}", :text) }
    end
  end

  def file_or_nil(path, ref: project.default_branch)
    file(path, ref: ref)
  rescue GitHost::NotFound
    nil
  end

  # Writes one file with the contents API. Passing the blob SHA that was read
  # makes a stale write fail instead of overwriting someone else's change.
  def write_file(path, content:, message:, sha: nil, branch: project.default_branch)
    options = { branch: branch, sha: sha }.compact
    request { client.create_contents(repo, path, message, content, **options).commit.sha }
  end

  def parent_sha(sha)
    request { client.commit(repo, sha).parents.first&.sha }
  end

  def create_branch(name, from:)
    request { client.create_ref(repo, "heads/#{name}", from) }
  end

  # Returns [number, url].
  def create_pull_request(head:, title:, body:)
    request do
      pull = client.create_pull_request(repo, project.default_branch, head, title, body)
      [ pull.number, pull.html_url ]
    end
  end

  # Seals the value with the repository's public key and stores it as an
  # Actions secret. The plaintext never leaves this method.
  def put_secret(name, value)
    request do
      key = client.get_actions_public_key(repo)
      sealed = RbNaCl::Boxes::Sealed.from_public_key(Base64.decode64(key.key)).encrypt(value)
      client.create_or_update_actions_secret(repo, name, encrypted_value: Base64.strict_encode64(sealed), key_id: key.key_id)
    end
  end

  # Octokit answers a 404 (no such workflow on that branch yet) with false
  # rather than an error, so nothing would run and nobody would know.
  def dispatch_workflow(workflow, inputs:)
    request do
      client.workflow_dispatch(repo, workflow, project.default_branch, inputs: inputs) or raise GitHost::NotFound, "#{repo} has no #{workflow} workflow on #{project.default_branch}: add the CI workflow first"
    end
  end

  # Another repository on the same host, such as an app's source, can be named.
  def repo_url(name = repo) = "#{self.class.web_url}/#{name}"
  def commit_url(sha, repo: self.repo) = "#{repo_url(repo)}/commit/#{sha}"
  def file_url(path, ref: project.default_branch, line: nil) = "#{repo_url}/blob/#{ref}/#{path}#{"#L#{line}" if line}"

  private
    def repo = project.repo_full_name

    def request
      wait_out_rate_limit
      yield.tap { note_rate_limit(@client&.last_response&.headers) }
    rescue Octokit::Conflict, Octokit::UnprocessableEntity => error
      raise (error.message.match?(STALE) ? GitHost::Conflict : GitHost::Error), error.message
    rescue Octokit::NotFound => error
      raise GitHost::NotFound, error.message
    rescue Octokit::Error => error
      raise rate_limited(back_off(error.response_headers || {})) if rate_limited?(error)
      raise GitHost::Error, error.message
    rescue Faraday::Error => error
      raise GitHost::Error, error.message
    end

    # GitHub may block an integration that keeps asking after it was told to
    # stop. So once it says too many requests, nothing is sent with the same
    # installation or token until the time it gave. Every project on that
    # installation waits, and so do deploys, which would be refused anyway.
    def wait_out_rate_limit
      retry_at = Rails.cache.read(rate_limit_key)
      raise rate_limited(retry_at) if retry_at&.future?
    end

    # The hourly limit answers 403 with x-ratelimit-remaining: 0, a secondary
    # limit 403 or 429 with retry-after. Octokit names neither for a 429.
    def rate_limited?(error)
      headers = error.response_headers || {}
      error.is_a?(Octokit::TooManyRequests) || error.is_a?(Octokit::AbuseDetected) || error.response_status == 429 ||
        (error.response_status == 403 && headers["x-ratelimit-remaining"] == "0")
    end

    # A request that used the hour's last request worked, but the next one
    # would be refused: it waits for the reset instead.
    def note_rate_limit(headers)
      back_off(headers) if headers && headers["x-ratelimit-remaining"] == "0"
    end

    # Remembers when to ask again, for every request, and returns it. Every
    # answer carries x-ratelimit-reset, but it is the hourly limit's: a
    # secondary limit without retry-after waits the minute.
    def back_off(headers)
      wait = if headers["retry-after"].present?
        headers["retry-after"].to_i
      elsif headers["x-ratelimit-remaining"] == "0"
        headers["x-ratelimit-reset"].to_i - Time.current.to_i
      end
      retry_at = (wait || 0).clamp(RATE_LIMIT_WAIT.to_i, RATE_LIMIT_WAIT_MAX.to_i).seconds.from_now
      Rails.cache.write(rate_limit_key, retry_at, expires_in: retry_at - Time.current)
      retry_at
    end

    def rate_limited(retry_at)
      GitHost::RateLimited.new("GitHub's API rate limit is used up until #{retry_at.utc.to_fs(:time)} UTC. Meridian asks again after that.", retry_at: retry_at)
    end

    # GitHub counts requests per App installation, or per token's owner.
    def rate_limit_key
      [ "github-rate-limit", self.class.token_mode? ? "token" : project.installation_id ]
    end

    # Sent with the last answer's ETag, a GET that finds nothing changed gets a
    # 304, which costs no rate limit, and the value comes from the cache.
    def conditional(name, value)
      key = [ "github", repo, name ]
      cached = Rails.cache.read(key)
      data = request { yield(cached ? { "If-None-Match" => cached[:etag] } : {}) }
      return cached[:value] if cached && client.last_response.status == 304

      value.(data).tap do |fresh|
        etag = client.last_response.headers["etag"]
        Rails.cache.write(key, { etag: etag, value: fresh }) if etag
      end
    end

    def client
      @client ||= Octokit::Client.new(access_token: installation_token, api_endpoint: self.class.api_endpoint, auto_paginate: false,
        connection_options: CONNECTION_OPTIONS.deep_dup)
    end

    def installation_token
      return self.class.token if self.class.token_mode?
      raise GitHost::Error, "GitHub isn't connected: set GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY, or GITHUB_TOKEN" unless self.class.configured?

      cached = TOKENS[project.installation_id]
      return cached[:token] if cached && cached[:expires_at] > 5.minutes.from_now

      app = Octokit::Client.new(bearer_token: app_jwt, api_endpoint: self.class.api_endpoint, connection_options: CONNECTION_OPTIONS.deep_dup)
      response = app.create_app_installation_access_token(project.installation_id)
      TOKENS[project.installation_id] = { token: response.token, expires_at: response.expires_at }
      response.token
    end

    def app_jwt
      key = OpenSSL::PKey::RSA.new(self.class.private_key)
      JWT.encode({ iat: Time.now.to_i - 60, exp: Time.now.to_i + 9.minutes.to_i, iss: self.class.app_id }, key, "RS256")
    rescue OpenSSL::PKey::PKeyError
      raise GitHost::Error, "GITHUB_APP_PRIVATE_KEY isn't an RSA private key: use the .pem file GitHub gave for the App"
    end
end
