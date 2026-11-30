class ApplicationController < ActionController::Base
  include Authentication

  allow_browser versions: :modern
  stale_when_importmap_changes

  private
    # A rate limit is Meridian holding back, not GitHub refusing this change.
    def github_refused(error)
      error.is_a?(GitHost::RateLimited) ? error.message : "GitHub refused: #{error.message.truncate(200)}"
    end
end
