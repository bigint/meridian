# Reads Git, then the repository's CI runs. One job per repository at a time,
# so one repository's deploys have one writer.
class ProjectSyncJob < ApplicationJob
  # The repository a job holds, shared with ProjectPollJob.
  REPOSITORY = ->(project, **) { project.repo_full_name.downcase }
  # How long a sync may hold its repository. A first sync of a large
  # repository runs for minutes; past Solid Queue's default 3, the lock
  # lapsed and a second full sync of the same repository started beside it.
  # A worker that dies gives the lock back when Solid Queue prunes it.
  HOLD = 30.minutes

  queue_as :default
  limits_concurrency key: REPOSITORY, group: "github_repository", duration: HOLD

  def perform(project, force: false)
    project.sync_now(force: force)
  end
end
