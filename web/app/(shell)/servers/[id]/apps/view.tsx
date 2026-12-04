"use client";

import Link from "next/link";
import { StateBadge, VersionCell } from "@/components/board/state";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { useServer, useServerCrumbs } from "../frame";

// A server's services: every service placed here, what it runs and its
// state.
export const ServerAppsView = () => {
  const server = useServer();
  useServerCrumbs({ label: "Services" });
  const services = new Map(server.board.services.map((a) => [a.id, a]));
  const boardServer = server.board.servers.find((s) => s.id === server.id);
  // Every service here, not one board page of them.
  const cells = server.board.groups
    .flatMap((g) => g.cells)
    .sort((a, b) =>
      (services.get(a.service_id)?.name ?? "").localeCompare(
        services.get(b.service_id)?.name ?? ""
      )
    );
  return (
    <>
      <h2 className="sr-only">Services</h2>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Running</th>
              <th scope="col">Service</th>
              <th scope="col">State</th>
              <th scope="col">Roles</th>
            </tr>
          </thead>
          <tbody>
            {cells.map((cell) => (
              <tr key={cell.service_id}>
                <td>
                  <VersionCell
                    cell={cell}
                    service={services.get(cell.service_id)}
                    server={boardServer}
                  />
                </td>
                <th scope="row">
                  <Link href={`/services/${cell.service_id}`}>
                    {services.get(cell.service_id)?.name}
                  </Link>
                </th>
                <td>
                  <StateBadge state={cell.state} />
                </td>
                <td>{Object.keys(cell.role_states).join(", ")}</td>
              </tr>
            ))}
            {cells.length === 0 && (
              <EmptyRow columns={4}>Nothing assigned here.</EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </>
  );
};
