# Reads the project's Kamal configs from Git and records what should run where.
#
# Only blobs whose SHA changed are fetched; everything else comes from cache.
# Parsing is done by Kamal itself (see KamalConfig).
module Project::Syncable
  extend ActiveSupport::Concern

  DESTINATION_FILE = /\.([^.\/]+)\.yml\z/
  # A head the parser failed on is tried again after 1, 2, 4… minutes, at most hourly.
  PARSE_RETRY = 1.minute
  PARSE_RETRY_MAX = 1.hour
  # Settings that change what a sync reads, though the head hasn't moved.
  SYNC_SETTINGS = %w[ repo_full_name default_branch installation_id config_globs ].freeze
  # Past this without reading GitHub, the Git side of the board may be out of
  # date. It is four of ReconcileProjectsJob's rounds, so one failed read, or
  # a long first sync, isn't news.
  UNSYNCED_AFTER = 2.minutes

  included do
    scope :unsynced, -> { where("COALESCE(checked_at, created_at) < ?", UNSYNCED_AFTER.ago) }
  end

  # What ProjectSyncJob runs: Git, then the deploy workflow's runs. When
  # GitHub fails, the project keeps why, and its page and the board say so.
  # The job itself succeeds: the next try is 30 seconds away, and a failed
  # job every 30 seconds would bury the ones worth reading in /jobs.
  def sync_now(force: false)
    sync(force: force)
    poll_workflow_runs
    reached_git_host
  rescue GitHost::Error => error
    missed_git_host(error)
  end

  # Meridian hasn't read the repository lately, because the host fails or
  # because the sync job doesn't finish: what the board shows as Git's may be
  # out of date. A project on its first sync gets the same grace.
  def unsynced?
    (checked_at || created_at || Time.current) < UNSYNCED_AFTER.ago
  end

  def sync(force: false)
    sha = git.head_sha
    return false if sha == last_synced_sha && !force
    return false if parse_retry_pending?(sha) && !force

    tree = git.tree(sha).index_by(&:path)
    configs = config_paths(tree.keys)
    entries = configs.flat_map { |path, destinations| destinations.map { |destination| { "path" => path, "destination" => destination } } }
    files = (configs.keys + configs.flat_map { |path, destinations| destinations.compact.map { destination_path(path, it) } })
      .index_with { |path| read_blob(tree.fetch(path)) }

    results = begin
      entries.any? ? KamalConfig.parse(files, entries) : []
    rescue KamalConfig::Error => error
      # One config that hangs or kills the parser stops them all. Nothing
      # parsed, so no app can be told apart from a removed one: keep them
      # all, and say why on the project. The head isn't marked synced, since
      # a timeout may pass, but it is tried again only with backoff.
      update!(parse_failed_sha: sha, parse_failures: parse_failed_sha == sha ? parse_failures + 1 : 1, synced_at: Time.current,
        config_errors: [ { "class" => error.class.name, "message" => error.message, "file" => nil, "line" => nil } ])
      return true
    end

    # Everything that reads GitHub happens before the transaction: SQLite has
    # one writer, and a write lock held across hundreds of API calls would
    # stall every snapshot and sign-in until they were done.
    found = results.map { |result| [ result, app_for(result) ] }
    parsed = found.reject { |result, _| result["error"] }.map { |result, app| app.assign_config(result, tree) }
    commits = parsed.select(&:releases_due?).index_with(&:new_release_commits)
    texts = git.files_at(commits.flat_map { |app, list| app.version_reads(list) })
    releases = parsed.index_with { it.release_rows(commits.fetch(it, []), texts) }
    # A config that fails to parse keeps its app, with its deploys and
    # releases, until it parses again; only a config gone from Git goes.
    gone = apps.where.not(id: found.filter_map { |_, app| app.id }).to_a

    transaction do
      parsed.each { it.record_config(releases[it]) }
      gone.each(&:destroy)
      SecretName.record(self)
      update!(last_synced_sha: sha, synced_at: Time.current, config_errors: results.filter_map { it["error"] }, parse_failed_sha: nil, parse_failures: 0)
    end
    true
  end

  def sync_settings_changed?
    saved_changes.keys.intersect?(SYNC_SETTINGS)
  end

  def sync_later(force: false)
    ProjectSyncJob.perform_later(self, force: force)
  end

  # The 30-second poll, dropped while a sync of the repository runs or waits.
  def poll_later
    ProjectPollJob.perform_later(self)
  end

  # { "deploy/web.yml" => ["production", "staging"], "deploy/blog.yml" => [nil] }
  def config_paths(paths)
    matched = paths.select { |path| config_globs.any? { |glob| File.fnmatch?(glob, path, File::FNM_PATHNAME | File::FNM_EXTGLOB) } }
    matched = matched.select { it.end_with?(".yml", ".yaml") }

    bases = matched.reject { |path| base_for(path, matched) }
    bases.sort.index_with do |base|
      destinations = matched.filter_map { |path| destination_of(path) if base_for(path, matched) == base }
      destinations.sort.presence || [ nil ]
    end
  end

  def destination_path(path, destination)
    path.sub(/\.ya?ml\z/, ".#{destination}.yml")
  end

  def version_path(path, destination)
    path.sub(/\.ya?ml\z/, [ destination, "version" ].compact.map { ".#{it}" }.join)
  end

  private
    # Column writes: these run every 30 seconds, and a save would query the
    # database each time to check the repository is still unique.
    def reached_git_host
      was_unsynced = unsynced?
      update_columns(checked_at: Time.current, sync_error: nil)
      Board.refresh_everywhere_later if was_unsynced
    end

    # Reported once per new message, not every 30 seconds while it lasts.
    def missed_git_host(error)
      message = error.message.truncate(500)
      return if message == sync_error

      Rails.error.report(error, handled: true, severity: :warning, context: { project: repo_full_name })
      update_columns(sync_error: message)
    end

    def parse_retry_pending?(sha)
      return false unless sha == parse_failed_sha && synced_at

      synced_at > [ PARSE_RETRY * 2**(parse_failures - 1).clamp(0, 6), PARSE_RETRY_MAX ].min.ago
    end

    # Not built through `apps`: an unsaved app there would be validated, and
    # fail, when the project is saved.
    def app_for(result)
      attributes = { config_path: result["path"], destination: result["destination"].to_s }
      apps.find_by(attributes) || App.new(project: self, **attributes)
    end

    # "deploy/web.staging.yml" is a destination file when "deploy/web.yml"
    # (or .yaml) exists. Kamal only ever looks for <base>.<destination>.yml.
    def base_for(path, matched)
      return unless path.match?(DESTINATION_FILE)
      %w[ .yml .yaml ].map { path.sub(DESTINATION_FILE, it) }.find { matched.include?(it) }
    end

    def destination_of(path)
      path[DESTINATION_FILE, 1]
    end

    def read_blob(entry)
      Rails.cache.fetch([ "git-blob", entry.sha ]) { git.blob(entry.sha) }
    end
end
