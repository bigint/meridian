module BoardsHelper
  # The first steps on a new install, ticked off as they happen.
  def getting_started
    [
      { title: "Connect your infra repository", detail: "Meridian reads your Kamal configs from it.", href: new_project_path, done: Project.exists? },
      { title: "Put the agent on your servers", detail: "Then the board compares what each server runs with what Git says.", href: agent_tokens_path, done: Server.where.not(last_seen_at: nil).exists? },
      { title: "Deploy something", detail: "Pick an app, type a version and press Deploy. Meridian commits it, and CI runs kamal deploy.", href: apps_path, done: Deploy.exists? }
    ]
  end

  # One thing that needs attention, as a plain sentence.
  def attention_sentence(item)
    app = item.app && tag.strong(item.app.name)
    server = item.server && tag.strong(item.server.short_name, class: "mono", data: { tooltip: item.server.name })

    case item.state
    when "unsynced"
      repo = tag.strong(item.project.repo_full_name, class: "mono")
      if item.project.sync_error then safe_join([ "Meridian can't read ", repo, " from GitHub." ])
      elsif item.project.checked_at then safe_join([ "Meridian hasn't read ", repo, " from GitHub for #{time_ago_in_words(item.project.checked_at)}." ])
      else safe_join([ "Meridian hasn't read ", repo, " from GitHub yet." ])
      end
    when "missing"
      if item.cell.role_states.values.all?("missing")
        safe_join([ app, " isn't running on ", server, ", but Git says it should." ])
      else
        safe_join([ app, "'s ", tag.code(item.cell.roles_in("missing").join(", ")), " role isn't running on ", server, ", but Git says it should." ])
      end
    when "drifted" then safe_join([ app, " on ", server, " runs ", tag.code(item.cell.versions.join(", ")), ", not ", tag.code(item.cell.release), " from Git." ])
    when "stray"
      if item.cell.role_states.values.all?("stray")
        safe_join([ app, " is running on ", server, ", but Git doesn't put it there." ])
      else
        safe_join([ app, " runs its ", tag.code(item.cell.roles_in("stray").compact.join(", ").presence || "unnamed"), " role on ", server, ", but Git doesn't put that role there." ])
      end
    when "stale"
      server ? safe_join([ server, "'s agent stopped reporting." ]) : safe_join([ tag.strong(pluralize(item.count, "agent")), " stopped reporting." ])
    end
  end

  # What it probably means.
  def attention_detail(item)
    case item.state
    when "unsynced"
      read = item.project.checked_at ? "The board compares its apps with Git as of #{time_ago_in_words(item.project.checked_at)} ago." : "Its apps reach the board once it does."
      item.project.sync_error ? "#{read} #{item.project.sync_error.truncate(160)}" : "Its sync job isn't finishing, and the Jobs page says why. #{read}"
    when "missing" then "#{"Role".pluralize(item.cell.roles_in("missing").size)}: #{item.cell.roles_in("missing").join(", ")}. A deploy may have failed, or the container stopped."
    when "drifted" then "A deploy may still be rolling out, or it stopped part-way."
    when "stray" then "Remove it, or add the server to the app's config."
    when "stale"
      if item.server
        "Last heard from #{time_ago_in_words(item.server.last_seen_at)} ago. #{pluralize(item.count, "app")} can't be checked there until it's back."
      else
        "Their servers can't be checked until they report again. The Agents page lists them."
      end
    end
  end

  # Where to go next.
  def attention_action(item)
    if item.project&.sync_error then link_to "Open project", project_path(item.project), class: "btn btn--small"
    elsif item.project then link_to "See jobs", "/jobs", class: "btn btn--small"
    elsif item.app then link_to "Open #{item.app.service}", app_path(item.app), class: "btn btn--small"
    elsif item.server then link_to "Open server", server_path(item.server), class: "btn btn--small"
    else link_to "See agents", agent_tokens_path, class: "btn btn--small"
    end
  end

  # One line that answers "is this app running what Git says?"
  def app_status(app, cells)
    return tag.span("Not assigned to any server yet.", class: "txt-muted") if cells.empty?
    return badge("No version file yet, so Meridian can't compare versions.") unless app.versioned?

    release = app.latest_release
    running = cells.count { it.runs?(release&.version) }
    quiet = cells.count { it.state == "stale" }
    tooltip = { tooltip: release&.version }

    status = if running == cells.size
      badge("✓ Running #{release&.short_version} everywhere", tone: :ok, data: tooltip)
    else
      badge("#{running} of #{pluralize(cells.size, "server")} run #{release&.short_version}", tone: :warn, data: tooltip)
    end
    quiet.zero? ? status : status + tag.span(" · #{pluralize(quiet, "agent")} silent, so their last report may be out of date", class: "txt-small txt-muted")
  end

  # Under a region heading the region part of a name is noise:
  # "aps2-az1-node-01" reads as "az1-01".
  def matrix_server_label(server, grouped)
    parts = server.short_name.split("-")
    grouped && parts.size > 2 ? (parts.drop(1) - [ "node" ]).join("-") : server.short_name
  end

  def matrix_group_title(board, group)
    group.name || (board.group_by ? "No #{board.group_by}" : "All servers")
  end

  def deploy_heading(deploy)
    verb = { "rollback" => "Rollback to", "redeploy" => "Redeploy of" }.fetch(deploy.kind, "Deploy of")
    safe_join([ verb, " ", tag.code(deploy.version.first(12), data: { tooltip: deploy.version }) ])
  end

  def deploy_tone(deploy)
    return :warn if deploy.unclaimed?
    return :info unless deploy.finished?
    deploy.succeeded? ? :ok : :bad
  end
end
