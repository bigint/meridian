require "test_helper"
require "turbo/broadcastable/test_helper"

class SilentAgentsJobTest < ActiveJob::TestCase
  include Turbo::Broadcastable::TestHelper, MemoryCacheHelper

  test "redraws the groups of quiet agents, and only theirs" do
    Server.create!(name: "web-1", hostname: "web-1", labels: { "region" => "sgp" }, last_seen_at: 5.minutes.ago)
    Server.create!(name: "web-2", hostname: "web-2", labels: { "region" => "fra" }, last_seen_at: Time.current)
    Server.create!(name: "web-3", hostname: "web-3", labels: { "region" => "nyc" })

    SilentAgentsJob.perform_now
    perform_enqueued_jobs

    assert_turbo_stream_broadcasts [ :board, "sgp" ], count: 1
    assert_no_turbo_stream_broadcasts [ :board, "fra" ]
    # A server whose agent never spoke isn't silent: it was never on.
    assert_no_turbo_stream_broadcasts [ :board, "nyc" ]
  end
end
