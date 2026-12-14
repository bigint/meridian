import { useQuery } from "@tanstack/react-query";
import { formatValue } from "@/components/charts/format";
import { Pending } from "@/components/pending";
import { DangerCard } from "@/components/settings/danger-card";
import { ClickHouseCard, PostgresCard } from "@/components/settings/database";
import { SettingsTab } from "@/components/settings/layout";
import { StorageCard, totalOf } from "@/components/settings/storage";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { deleteHistory } from "../changes";

export const DatabaseView = () => {
  const read = useQuery(queries.database());
  const remove = useAction({
    run: deleteHistory,
    done: () => ({ notice: "Stored data deleted. Collection goes on." }),
    alert: true
  });
  if (!read.data) {
    return (
      <SettingsTab title="Database">
        <Pending queries={[read]} />
      </SettingsTab>
    );
  }
  const { postgres, clickhouse } = read.data;
  const size = clickhouse.ready
    ? `${formatValue(totalOf(clickhouse), "bytes")} of `
    : "";
  return (
    <SettingsTab title="Database">
      <div className="grid grid-cols-auto-md items-start gap-4">
        <PostgresCard pg={postgres} />
        <ClickHouseCard ch={clickhouse} />
      </div>
      <StorageCard ch={clickhouse} />
      <DangerCard
        id="danger"
        title="Danger"
        what="Delete stored data"
        detail="Empties Meridian's tables in ClickHouse: metrics, runtime logs and HTTP requests. Collection goes on. Build logs stay: they are in Meridian's own database."
        confirm={`Delete ${size}metrics, logs and requests?`}
        confirmDetail="This can't be undone."
        typeToConfirm="meridian"
        button="Delete stored data"
        pending={remove.isPending}
        onConfirm={() => remove.mutate()}
      />
    </SettingsTab>
  );
};
