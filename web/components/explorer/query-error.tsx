import { Alert } from "@/components/ui/alert";
import { ApiError } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { charIndex } from "./mql";

type QueryError = components["schemas"]["QueryError"];

// The query's error, when the API refused it (422 with {code, message,
// pos}); null for any other failure.
export const queryErrorOf = (error: unknown): QueryError | null => {
  if (!(error instanceof ApiError) || error.status !== 422) return null;
  const body = error.body as Partial<QueryError> | null;
  return body &&
    typeof body.code === "string" &&
    typeof body.message === "string"
    ? (body as QueryError)
    : null;
};

export const QUERY_ERROR_ID = "query-error";

// Why the query didn't run: its code and message, and a caret under the
// character it stopped at. The query field points here (aria-describedby).
export const QueryErrorBox = ({
  query,
  problem
}: {
  query: string;
  problem: QueryError;
}) => {
  // The caret's column: characters, not UTF-16 units.
  const column =
    problem.pos != null
      ? [...query.slice(0, charIndex(query, problem.pos))].length
      : 0;
  return (
    <div id={QUERY_ERROR_ID} className="p-4">
      <Alert tone="bad">
        <span>
          <span className="font-mono text-bad">{problem.code}</span>{" "}
          {problem.message}
        </span>
        {problem.pos != null && (
          <pre className="overflow-x-auto font-mono text-xs/5 text-ink">
            {query}
            {"\n"}
            <span className="text-bad">{" ".repeat(column)}^</span>
            <span className="ms-2 font-sans text-ink-muted">
              character {column + 1}
            </span>
          </pre>
        )}
        {(problem.code === "E_UNKNOWN_SOURCE" ||
          problem.code === "E_NOT_SUPPORTED_YET") && (
          <span className="text-xs text-ink-muted">
            Pick <b>Logs</b>, <b>Build logs</b> or <b>HTTP</b> above.
          </span>
        )}
      </Alert>
    </div>
  );
};
