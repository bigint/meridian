# Releases come from Git history. With a version file next to the config,
# each commit that changed it is a release of the version it wrote. Without
# one, each commit to the config is a release named by its short SHA.
module App::Releases
  extend ActiveSupport::Concern

  HISTORY = 20

  def versioned?
    version_path.present?
  end

  # The commits to the release source that Meridian doesn't know yet, newest
  # first as GitHub lists them. Nothing is written, so sync can call this
  # outside its transaction.
  def new_release_commits
    known = releases.pluck(:commit_sha).to_set
    project.git.commits(path: release_source_path, limit: HISTORY).reject { known.include?(it.sha) }
  end

  # The version file at each of these commits, as [sha, path] for
  # GitHost#files_at, which sync reads for every app at once.
  def version_reads(commits)
    versioned? ? commits.map { [ it.sha, version_path ] } : []
  end

  # Release rows for these commits, with what files_at read: the version
  # file's text, or the short SHA where it is empty, gone or not versioned.
  def release_rows(commits, texts)
    commits.map do |commit|
      version = (texts[[ commit.sha, version_path ]].to_s.strip.presence if versioned?) || commit.sha.first(7)
      { version: version, commit_sha: commit.sha, author: commit.author, committed_at: commit.committed_at, message: commit.message.lines.first.to_s.strip }
    end
  end

  def record_releases(fetched)
    # Oldest first, so the newest of commits in the same second has the highest id.
    releases.create!(fetched.reverse)
  end

  def release_source_path
    if versioned? then version_path
    elsif destination.present? then project.destination_path(config_path, destination)
    else config_path
    end
  end
end
