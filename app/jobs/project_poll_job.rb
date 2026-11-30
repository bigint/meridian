# The 30-second look at a repository (ReconcileProjectsJob). While a sync of
# it runs or waits, another look would only repeat it, so it is dropped
# instead of queuing behind: a long first sync no longer leaves a poll
# waiting for every 30 seconds it ran. Syncs someone asked for (Sync now, new
# settings, a deploy that met a change in Git) still wait their turn.
class ProjectPollJob < ProjectSyncJob
  limits_concurrency key: REPOSITORY, group: "github_repository", duration: HOLD, on_conflict: :discard
end
