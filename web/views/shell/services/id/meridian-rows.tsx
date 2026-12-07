import { useState } from "react";
import { Button } from "@/components/ui/button";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";

type Service = components["schemas"]["ServiceDetail"];

// As the server sets them in service/variables.rs; they win over the user's.
export const meridianVars = (service: Service): [string, string][] => {
  const commit = service.active?.commit_sha;
  return [
    ["PORT", String(service.settings.port)],
    ["MERIDIAN_SERVICE_NAME", service.name],
    ["MERIDIAN_PRIVATE_DOMAIN", `${service.name}.meridian.internal`],
    ["MERIDIAN_NODE_NAME", service.nodes.map((n) => n.name).join(", ")],
    ...(commit
      ? ([["MERIDIAN_GIT_COMMIT_SHA", commit]] as [string, string][])
      : []),
    ...(service.domain
      ? ([["MERIDIAN_PUBLIC_DOMAIN", service.domain]] as [string, string][])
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
                className="min-w-48 font-mono font-semibold"
                disabled
                value={name}
              />
            </td>
            <td>
              <div className="flex items-center gap-1.5">
                <Button
                  type="button"
                  variant="plain"
                  size="small"
                  aria-label={`${open ? "Hide" : "Show"} ${name}`}
                  pressed={open}
                  onClick={() => toggle(name)}
                >
                  {open ? "Hide" : "Show"}
                </Button>
                <input
                  type={open ? "text" : "password"}
                  aria-label={`Value of ${name}`}
                  className="max-w-none min-w-0 flex-1 font-mono"
                  disabled
                  value={value}
                />
              </div>
            </td>
            <td />
          </tr>
        );
      })}
    </>
  );
};
