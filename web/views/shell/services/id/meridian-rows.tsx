import { useState } from "react";
import { IconButton } from "@/components/ui/icon-button";
import type { ServiceDetail } from "@/lib/api/types";
import { cx } from "@/lib/cx";

type Service = ServiceDetail;

// As the server sets them in service/variables.rs; they win over the user's.
export const meridianVars = (service: Service): [string, string][] => {
  const commit = service.active?.commit_sha;
  const domain = service.domains[0];
  return [
    ["PORT", String(service.settings.port)],
    ["MERIDIAN_SERVICE_NAME", service.name],
    ["MERIDIAN_PRIVATE_DOMAIN", `${service.name}.meridian.internal`],
    ["MERIDIAN_NODE_NAME", service.nodes.map((n) => n.name).join(", ")],
    ["MERIDIAN_REGION", service.regions.map((r) => r.region).join(", ")],
    ["MERIDIAN_REPLICA_ID", "One for each copy"],
    ...(commit
      ? ([["MERIDIAN_GIT_COMMIT_SHA", commit]] as [string, string][])
      : []),
    ...(domain
      ? ([["MERIDIAN_PUBLIC_DOMAIN", domain]] as [string, string][])
      : [])
  ];
};

export const MeridianRows = ({
  service,
  matches
}: {
  service: Service;
  matches: (name: string) => boolean;
}) => {
  const [shown, setShown] = useState<ReadonlySet<string>>(() => new Set());
  const toggle = (name: string) => {
    const next = new Set(shown);
    if (next.has(name)) next.delete(name);
    else next.add(name);
    setShown(next);
  };
  const vars = meridianVars(service);
  return (
    <>
      <tr className={cx(!vars.some(([name]) => matches(name)) && "hidden")}>
        <th
          scope="colgroup"
          colSpan={3}
          className="bg-surface text-xs font-medium text-ink-muted"
        >
          Set by Meridian
        </th>
      </tr>
      {vars.map(([name, value]) => {
        const open = shown.has(name);
        return (
          <tr key={name} className={cx(!matches(name) && "hidden")}>
            <td>
              <input
                type="text"
                aria-label="Name"
                className="min-w-60 font-mono"
                disabled
                value={name}
              />
            </td>
            <td>
              <input
                type={open ? "text" : "password"}
                aria-label={`Value of ${name}`}
                className="w-full max-w-none min-w-0 font-mono"
                disabled
                value={value}
              />
            </td>
            <td>
              <span className="flex justify-end gap-1">
                <IconButton
                  icon={open ? "hide" : "show"}
                  label={`${open ? "Hide" : "Show"} ${name}`}
                  onClick={() => toggle(name)}
                />
                <span className="size-8 shrink-0" />
              </span>
            </td>
          </tr>
        );
      })}
    </>
  );
};
