import type { DNSRecordHint } from "@/lib/api/types";
import { Table, TableWrap } from "./ui/table";

// DNS records to add at a DNS host, as its forms ask for them.
export const DnsRecords = ({
  records,
  label
}: {
  records: DNSRecordHint[];
  label: string;
}) => {
  return (
    <TableWrap>
      <Table aria-label={label} className="w-full">
        <thead>
          <tr>
            <th scope="col">Type</th>
            <th scope="col">Name</th>
            <th scope="col">Value</th>
          </tr>
        </thead>
        <tbody>
          {records.map((record) => (
            <tr key={`${record.type} ${record.name} ${record.value}`}>
              <td className="font-mono">{record.type}</td>
              <td className="font-mono wrap-anywhere">{record.name}</td>
              <td className="font-mono wrap-anywhere">{record.value}</td>
            </tr>
          ))}
        </tbody>
      </Table>
    </TableWrap>
  );
};
