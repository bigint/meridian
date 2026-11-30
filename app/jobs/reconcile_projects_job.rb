# Every 30 seconds: how Meridian learns of pushes and CI runs. A repository where nothing changed costs GitHub no rate limit (ETags).
class ReconcileProjectsJob < ApplicationJob
  queue_as :default

  def perform
    Project.find_each(&:poll_later)
    # A project Meridian can't read is on every board until it can. Nothing
    # else redraws them for it, so this shows it, and keeps its "for 4
    # minutes" counting.
    Board.refresh_everywhere_later if Project.unsynced.exists?
  end
end
