"use client";

import Link from "next/link";
import { StateBadge, VersionCell } from "@/components/board";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { useServer, useServerCrumbs } from "../frame";

// A server's apps: every app assigned here, what it runs and its state.
export const ServerAppsView = () => {
  const server = useServer();
  useServerCrumbs({ label: "Apps" });
  const apps = new Map(server.board.apps.map((a) => [a.id, a]));
  const boardServer = server.board.servers.find((s) => s.id === server.id);
  // Every app here, not one board page of them.
  const cells = server.board.groups
    .flatMap((g) => g.cells)
    .sort((a, b) =>
      (apps.get(a.app_id)?.name ?? "").localeCompare(
        apps.get(b.app_id)?.name ?? ""
      )
    );
  return (
    <>
      <h2 className="sr-only">Apps</h2>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Running</th>
              <th scope="col">App</th>
              <th scope="col">State</th>
              <th scope="col">Roles</th>
            </tr>
          </thead>
          <tbody>
            {cells.map((cell) => (
              <tr key={cell.app_id}>
                <td>
                  <VersionCell
                    cell={cell}
                    app={apps.get(cell.app_id)}
                    server={boardServer}
                  />
                </td>
                <th scope="row">
                  <Link href={`/services/${cell.app_id}`}>
                    {apps.get(cell.app_id)?.name}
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
