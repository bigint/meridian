require "test_helper"

class GitHost::GitHubTest < ActiveSupport::TestCase
  # Links Meridian shows go to the GitHub that GITHUB_API_URL points at.
  {
    nil => "https://github.com",
    "https://api.github.com/" => "https://github.com",
    "https://github.example.com/api/v3/" => "https://github.example.com",
    "https://github.example.com:8443/api/v3" => "https://github.example.com:8443",
    "https://api.acme.ghe.com/" => "https://acme.ghe.com"
  }.each do |api, web|
    test "repository, commit and file links for #{api || "the default API"} go to #{web}" do
      with_env("GITHUB_API_URL" => api) do
        project = projects(:infra)
        assert_equal "#{web}/example/infra", project.repo_url
        assert_equal "#{web}/example/infra/commit/#{"a" * 40}", project.git.commit_url("a" * 40)
        assert_equal "#{web}/acme/shop/commit/#{"a" * 40}", project.git.commit_url("a" * 40, repo: "acme/shop")
        assert_equal "#{web}/example/infra/blob/main/deploy/web.yml", project.git.file_url("deploy/web.yml")
        assert_equal "#{web}/example/infra/blob/#{"b" * 40}/deploy/web.yml#L3", project.git.file_url("deploy/web.yml", ref: "b" * 40, line: 3)
      end
    end
  end

  {
    nil => "https://api.github.com/graphql",
    "https://api.acme.ghe.com/" => "https://api.acme.ghe.com/graphql",
    "https://github.example.com/api/v3/" => "https://github.example.com/api/graphql",
    "https://github.example.com/api/v3" => "https://github.example.com/api/graphql"
  }.each do |api, graphql|
    test "GraphQL for #{api || "the default API"} is at #{graphql}" do
      with_env("GITHUB_API_URL" => api) { assert_equal graphql, GitHost::GitHub.graphql_url }
    end
  end

  test "files are read #{GitHost::GitHub::FILES_PER_QUERY} to a GraphQL request" do
    project = projects(:infra)
    stub_github_repo(project, history: { "deploy/web.version" => [ [ "c" * 40, "v1\n" ] ] })
    pairs = Array.new(GitHost::GitHub::FILES_PER_QUERY + 1) { [ format("%040x", it), "deploy/web.version" ] } << [ "c" * 40, "deploy/web.version" ]

    texts = project.git.files_at(pairs)
    assert_requested :post, "#{GitHubHelper::API}/graphql", times: 2
    assert_equal "v1\n", texts[[ "c" * 40, "deploy/web.version" ]]
    assert_equal pairs.size, texts.size
    assert_equal({}, project.git.files_at([]))
  end

  test "a token stands in for the App: no installation token is requested" do
    with_env("GITHUB_APP_ID" => nil, "GITHUB_APP_PRIVATE_KEY" => nil, "GITHUB_TOKEN" => "ghp_test") do
      project = projects(:infra)
      project.installation_id = nil
      branch = stub_request(:get, "https://api.github.com/repos/example/infra/branches/main")
        .with(headers: { "Authorization" => "token ghp_test" })
        .to_return_json(body: { commit: { sha: "a" * 40 } })

      assert GitHost::GitHub.token_mode?
      assert_equal "a" * 40, project.git.head_sha
      assert_requested branch
      assert_not_requested :post, %r{/access_tokens}
    end
  end

  test "a request GitHub never answers gives up instead of holding a job thread" do
    with_env("GITHUB_APP_ID" => nil, "GITHUB_APP_PRIVATE_KEY" => nil, "GITHUB_TOKEN" => "ghp_test") do
      git = projects(:infra).git
      options = git.send(:client).connection_options
      assert_equal({ open_timeout: 5, timeout: 20 }, options[:request])
      assert_match "Octokit", options.dig(:headers, :user_agent), "Octokit's own headers are kept"

      stub_request(:get, "https://api.github.com/repos/example/infra/branches/main").to_timeout
      assert_raises(GitHost::Error) { git.head_sha }
    end
  end

  test "an App wins when both are set" do
    with_env("GITHUB_TOKEN" => "ghp_test") { assert_not GitHost::GitHub.token_mode? }
  end

  test "a dispatch to a workflow GitHub doesn't have raises instead of answering false, so a redeploy that ran nothing isn't recorded" do
    project = projects(:infra)
    stub_github_repo(project)
    stub_request(:post, %r{/actions/workflows/meridian-deploy.yml/dispatches}).to_return(status: 404, body: "{}", headers: { "Content-Type" => "application/json" })

    error = assert_raises(GitHost::NotFound) { project.git.dispatch_workflow("meridian-deploy.yml", inputs: { config: "deploy/web.yml", version: "v1" }) }
    assert_equal "example/infra has no meridian-deploy.yml workflow on main: add the CI workflow first", error.message

    project.sync
    assert_raises(GitHost::NotFound) { project.apps.find_by!(service: "web", destination: "production").redeploy(actor: users(:ada)) }
    assert_not Event.exists?(action: "app.redeploy")
  end

  test "an App private key Meridian can't read says which setting is wrong" do
    with_env("GITHUB_APP_PRIVATE_KEY" => "not a key") do
      error = assert_raises(GitHost::Error) { projects(:infra).git.head_sha }
      assert_equal "GITHUB_APP_PRIVATE_KEY isn't an RSA private key: use the .pem file GitHub gave for the App", error.message
    end
  end
end
