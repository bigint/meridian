# checked_at: when Meridian last read the project from GitHub, head and CI
# runs both. sync_error: why the latest read failed, nil once one works.
class AddSyncStateToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :checked_at, :datetime
    add_column :projects, :sync_error, :string

    # Nobody knows yet when an existing project was last read. Counting from
    # now gives the first sync after the upgrade time to run before the board
    # says Meridian can't read it.
    up_only { execute "UPDATE projects SET checked_at = CURRENT_TIMESTAMP" }
  end
end
