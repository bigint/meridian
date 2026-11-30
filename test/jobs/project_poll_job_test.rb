require "test_helper"

class ProjectPollJobTest < ActiveJob::TestCase
  setup do
    @project = projects(:infra)
    stub_github_repo(@project)
  end

  test "the 30-second reconcile polls every project" do
    ReconcileProjectsJob.perform_now
    repository_jobs = enqueued_jobs.map { it["job_class"] }.select { it.start_with?("Project") }
    assert_equal [ "ProjectPollJob" ] * Project.count, repository_jobs, "polls only: never a sync that would queue behind a running one"
  end

  test "a poll syncs like the sync job" do
    ProjectPollJob.perform_now(@project)
    assert_equal "a" * 40, @project.reload.last_synced_sha
  end

  test "a poll holds the same repository as a sync, and is dropped rather than queued behind one" do
    poll, sync = ProjectPollJob.new(@project), ProjectSyncJob.new(@project, force: true)

    assert_equal sync.concurrency_key, poll.concurrency_key
    assert_equal ProjectSyncJob.new(Project.new(repo_full_name: "Example/Infra")).concurrency_key, sync.concurrency_key, "GitHub names are case-insensitive"
    assert_equal :discard, ProjectPollJob.concurrency_on_conflict
    assert_equal :block, ProjectSyncJob.concurrency_on_conflict, "a sync someone asked for still waits its turn"
  end

  test "a sync holds its repository past Solid Queue's 3 minutes, so a long first sync isn't run twice at once" do
    assert_operator ProjectSyncJob.concurrency_duration, :>=, 30.minutes
    assert_equal ProjectSyncJob.concurrency_duration, ProjectPollJob.concurrency_duration
  end
end
