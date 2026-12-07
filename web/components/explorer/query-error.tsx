import { Alert } from "@/components/ui/alert";
import { ApiError } from "@/lib/api/client";
import type { QueryError } from "@/lib/api/types";

export const queryErrorOf = (error: unknown): QueryError | null => {
  if (!(error instanceof ApiError) || error.status !== 422) return null;
  const body = error.body as Partial<QueryError> | null;
  return body &&
    typeof body.code === "string" &&
    typeof body.message === "string"
    ? (body as QueryError)
    : null;
};

export const QueryErrorBox = ({ problem }: { problem: QueryError }) => {
  return (
    <div className="p-4">
      <Alert tone="bad">
        <span>
          <span className="font-mono text-bad">{problem.code}</span>{" "}
          {problem.message}
        </span>
      </Alert>
    </div>
  );
};
