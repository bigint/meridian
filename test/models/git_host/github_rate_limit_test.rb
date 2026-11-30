require "test_helper"

class GitHost::GitHubRateLimitTest < ActiveSupport::TestCase
  include MemoryCacheHelper

  BRANCH = "#{GitHubHelper::API}/repos/example/infra/branches/main"

  setup do
    @project = projects(:infra)
    stub_github_repo(@project)
  end

  test "once the hour's limit is used up, nothing is sent until it resets" do
    reset = 10.minutes.from_now
    stub_request(:get, BRANCH).to_return(**refused(403, "API rate limit exceeded for installation ID 1.", "x-ratelimit-remaining" => "0", "x-ratelimit-reset" => reset.to_i.to_s))

    error = assert_raises(GitHost::RateLimited) { @project.git.head_sha }
    assert_in_delta reset, error.retry_at, 1.second
    assert_equal "GitHub's API rate limit is used up until #{reset.utc.to_fs(:time)} UTC. Meridian asks again after that.", error.message

    assert_raises(GitHost::RateLimited) { GitHost.for(@project).head_sha }
    assert_requested :get, BRANCH, times: 1

    travel 10.minutes + 1.second
    stub_request(:get, BRANCH).to_return_json(body: { commit: { sha: "b" * 40 } })
    assert_equal "b" * 40, GitHost.for(@project).head_sha
  end

  test "a secondary limit waits as long as retry-after says, or a minute when it says nothing" do
    stub_request(:get, BRANCH).to_return(**refused(429, "You have exceeded a secondary rate limit.", "retry-after" => "120"))
    assert_in_delta 2.minutes.from_now, assert_raises(GitHost::RateLimited) { @project.git.head_sha }.retry_at, 1.second

    travel 2.minutes + 1.second
    # Every answer carries the hourly limit's reset, which isn't the secondary limit's.
    stub_request(:get, BRANCH).to_return(**refused(403, "You have exceeded a secondary rate limit.", "x-ratelimit-remaining" => "4000", "x-ratelimit-reset" => 50.minutes.from_now.to_i.to_s))
    assert_in_delta 1.minute.from_now, assert_raises(GitHost::RateLimited) { GitHost.for(@project).head_sha }.retry_at, 1.second
  end

  test "the request that uses the hour's last one works, and the next waits for the reset" do
    reset = 5.minutes.from_now
    stub_request(:get, BRANCH).to_return(status: 200, body: { commit: { sha: "c" * 40 } }.to_json,
      headers: { "Content-Type" => "application/json", "x-ratelimit-remaining" => "0", "x-ratelimit-reset" => reset.to_i.to_s })

    assert_equal "c" * 40, @project.git.head_sha
    assert_in_delta reset, assert_raises(GitHost::RateLimited) { GitHost.for(@project).head_sha }.retry_at, 1.second
    assert_requested :get, BRANCH, times: 1
  end

  test "every project on the installation waits, and those on another don't" do
    stub_request(:get, BRANCH).to_return(**refused(403, "API rate limit exceeded for installation ID 1.", "x-ratelimit-remaining" => "0", "x-ratelimit-reset" => 10.minutes.from_now.to_i.to_s))
    assert_raises(GitHost::RateLimited) { @project.git.head_sha }

    neighbour = Project.create!(name: "Homelab", repo_full_name: "example/homelab", installation_id: 1, config_globs: [ "deploy/*.yml" ])
    stranger = Project.create!(name: "Lab", repo_full_name: "example/lab", installation_id: 2, config_globs: [ "deploy/*.yml" ])
    [ neighbour, stranger ].each { stub_github_repo(it) }

    assert_raises(GitHost::RateLimited) { neighbour.git.head_sha }
    assert_not_requested :get, "#{GitHubHelper::API}/repos/example/homelab/branches/main"
    assert_equal "a" * 40, stranger.git.head_sha
  end

  test "a sync while rate-limited keeps the reason on the project without asking GitHub" do
    stub_request(:get, BRANCH).to_return(**refused(403, "API rate limit exceeded for installation ID 1.", "x-ratelimit-remaining" => "0", "x-ratelimit-reset" => 10.minutes.from_now.to_i.to_s))
    @project.sync_now
    @project.sync_now

    assert_match "GitHub's API rate limit is used up", @project.reload.sync_error
    assert_requested :get, BRANCH, times: 1
  end

  private
    def refused(status, message, headers)
      { status: status, body: { message: message }.to_json, headers: { "Content-Type" => "application/json" }.merge(headers) }
    end
end
