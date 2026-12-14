import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { Attention } from "@/components/board/attention";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { useRange } from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import { DeploysCard } from "@/components/overview/deploys-card";
import { stillFailed } from "@/components/overview/figures";
import { useFleetHourRead } from "@/components/overview/fleet-now";
import { OverviewHead } from "@/components/overview/overview-head";
import { Pending, settled } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { can, useRole } from "@/lib/role";
import { FleetHistory, useFleetHistory } from "./fleet-history";
import { GettingStarted, gettingStartedSteps } from "./getting-started";

export const BoardView = () => {
  const admin = can(useRole(), "admin");
  useCrumbs([{ label: "Overview" }]);
  const [range, setRange] = useRange();

  const read = useQuery(queries.board({}));
  const projects = useQuery(queries.projects());
  const servers = useQuery(queries.servers());
  const github = useQuery(queries.github());
  const cloudflare = useQuery(queries.cloudflare());
  const recent = useQuery(queries.recentDeployments({ limit: 100 }));
  const running = useQuery(
    queries.recentDeployments({ status: "queued,building,deploying" })
  );
  const history = useFleetHistory(range);
  const { summary, series, byServer } = history;
  const hour = useFleetHourRead();

  const board = read.data;
  const whole = settled([
    projects,
    servers,
    github,
    cloudflare,
    recent,
    running,
    summary,
    series,
    byServer,
    hour
  ]);
  // The overview's board, with no project, always has both.
  if (!board?.attention || !board.getting_started || !whole) {
    return (
      <div data-wide="" className="flex flex-col gap-6">
        <Pending queries={[read]} />
      </div>
    );
  }

  // Shown once GitHub and Cloudflare are known, so a finished list doesn't flash.
  const steps = gettingStartedSteps({
    github: github.data?.connected,
    cloudflare: cloudflare.data?.token_set,
    started: board.getting_started
  });

  const failed = stillFailed(recent.data?.deployments ?? []).map(
    ({ failed: d, serving }) => ({
      id: d.id,
      service: d.service,
      error: d.error,
      serving: serving?.id
    })
  );
  const fleet = servers.data?.servers;
  const unavailable = historyCode(summary.error);

  return (
    <div data-wide="" className="flex flex-col gap-6">
      <AutoRefresh topics={["fleet", "projects"]} />
      <OverviewHead
        attention={board.attention.length + failed.length}
        services={projects.data?.projects.reduce(
          (sum, p) => sum + p.services_count,
          0
        )}
        projects={projects.data?.projects.length}
        servers={fleet?.length}
        reporting={fleet?.filter((s) => s.reporting && !s.stale).length}
        updatedAt={read.dataUpdatedAt}
      />

      {admin &&
        github.data &&
        cloudflare.data &&
        !steps.every((s) => s.done) && <GettingStarted steps={steps} />}

      {!fleet?.length ? null : unavailable ? (
        <HistoryState query={summary}>{null}</HistoryState>
      ) : (
        <FleetHistory
          range={range}
          setRange={setRange}
          history={history}
          deployments={recent.data?.deployments}
        />
      )}

      <section className="grid grid-cols-auto-lg items-start gap-4">
        <Attention board={board} attention={board.attention} failed={failed} />
        {recent.data && running.data ? (
          <DeploysCard
            running={running.data.deployments}
            recent={recent.data.deployments}
          />
        ) : (
          <Pending queries={[recent, running]} />
        )}
      </section>
    </div>
  );
};
