import { Icon, type IconName } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";

type Domain = components["schemas"]["IntegrationDomain"];

const dnsLook: Record<
  NonNullable<Domain["dns"]>,
  { label: string; tone: Tone; icon: IconName }
> = {
  ok: { label: "Live", tone: "ok", icon: "in_sync" },
  pending: { label: "Pending", tone: "warn", icon: "stale" },
  problem: { label: "Problem", tone: "bad", icon: "bad" },
  outside: { label: "No record", tone: "info", icon: "globe" }
};

// The CNAME's content, cut in the middle so a long tunnel id fits; the whole
// is its tooltip, which the keyboard reaches too.
const shortTarget = (target: string): string => {
  const [id, ...rest] = target.split(".");
  return id && id.length > 12 ? `${id.slice(0, 8)}…${rest.join(".")}` : target;
};

// Every domain on every service, with the CNAME Meridian keeps for it. A DNS
// state Meridian can't tell (no Cloudflare token) is a dash, never a guess. A
// domain in no zone the token sees gets no record: its content is where to
// send it, such as a Cloudflare for SaaS hostname's fallback origin.
export const DomainsCard = ({ domains }: { domains: Domain[] }) => {
  return (
    <Card as="section" aria-labelledby="dns-records">
      <CardHeader id="dns-records" title="DNS records">
        <span className="text-xs font-normal text-ink-muted">
          CNAMEs to the meridian tunnel, kept by Meridian
        </span>
      </CardHeader>
      <TableWrap flush>
        <Table className="w-full">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Type</th>
              <th scope="col">Content</th>
              <th scope="col">Service</th>
              <th scope="col">Status</th>
            </tr>
          </thead>
          <tbody>
            {domains.length === 0 && (
              <EmptyRow columns={5}>No service has a domain yet.</EmptyRow>
            )}
            {domains.map((d) => {
              const look = d.dns ? dnsLook[d.dns] : null;
              return (
                <tr key={`${d.service_id}-${d.name}`}>
                  <td className="font-mono text-sm">{d.name}</td>
                  <td>
                    {d.dns === "outside" ? (
                      <NoValue label="None" />
                    ) : (
                      <Badge mono>CNAME</Badge>
                    )}
                  </td>
                  <td className="font-mono">
                    {d.target ? (
                      shortTarget(d.target) === d.target ? (
                        d.target
                      ) : (
                        <span
                          data-tooltip={d.target}
                          // biome-ignore lint/a11y/noNoninteractiveTabindex: the full target is its tooltip, which the keyboard reaches here
                          tabIndex={0}
                        >
                          {shortTarget(d.target)}
                        </span>
                      )
                    ) : (
                      <NoValue />
                    )}
                  </td>
                  <td>
                    <Link
                      href={`/services/${d.service_id}`}
                      className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
                    >
                      {d.service_name}
                    </Link>{" "}
                    <Link
                      href={`/projects/${d.project_id}`}
                      className="text-xs text-ink-muted hover:underline"
                    >
                      {d.project_name}
                    </Link>
                  </td>
                  <td>
                    {look ? (
                      <span className="inline-flex flex-col gap-0.5">
                        <Badge tone={look.tone}>
                          <Icon name={look.icon} />
                          {look.label}
                        </Badge>
                        {d.dns_error && (
                          <span className="text-xs text-bad">
                            {d.dns_error}
                          </span>
                        )}
                        {d.dns === "outside" && (
                          <span className="text-xs text-ink-muted">
                            Not in your zones: send it to the tunnel yourself
                          </span>
                        )}
                      </span>
                    ) : (
                      <NoValue label="Unknown" />
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      </TableWrap>
      <CardFooter>
        Add or remove domains from a service&apos;s settings; the record
        follows.
      </CardFooter>
    </Card>
  );
};
