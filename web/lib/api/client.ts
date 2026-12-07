import createClient from "openapi-fetch";
import type { paths } from "./schema";

// A change sends an Origin header the API checks; redirects are never followed.
export const api = createClient<paths>({
  baseUrl: "",
  headers: { Accept: "application/json" },
  credentials: "same-origin",
  redirect: "error"
});

export class ApiError extends Error {
  readonly said?: string;

  constructor(
    readonly status: number,
    readonly body: unknown
  ) {
    super(messageOf(body) ?? `The API answered ${status}.`);
    this.name = "ApiError";
    this.said = messageOf(body);
  }

  get code(): string | undefined {
    const code = objectOf(this.body)?.code;
    return typeof code === "string" ? code : undefined;
  }

  get fields(): Record<string, string[]> | undefined {
    const errors = objectOf(this.body)?.errors;
    if (this.status !== 422 || !objectOf(errors)) return undefined;
    const fields = errors as Record<string, string[]>;
    return Object.keys(fields).length > 0 ? fields : undefined;
  }
}

export const isStatus = (error: unknown, status: number): boolean => {
  return error instanceof ApiError && error.status === status;
};

const objectOf = (value: unknown): Record<string, unknown> | null => {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
};

// The API's error shapes are in server/src/api/error.rs; a form's {errors} has no sentence.
const messageOf = (body: unknown): string | undefined => {
  const object = objectOf(body);
  for (const key of ["error", "message"]) {
    const said = object?.[key];
    if (typeof said === "string" && said !== "") return said;
  }
  return undefined;
};

type Answer<T> = { data?: T; error?: unknown; response: Response };

export const data = async <T>(call: Promise<Answer<T>>): Promise<T> => {
  const { data, error, response } = await call;
  if (!response.ok || data === undefined) {
    throw new ApiError(response.status, error);
  }
  return data;
};

export const done = async (call: Promise<Answer<unknown>>): Promise<void> => {
  const { error, response } = await call;
  if (!response.ok) throw new ApiError(response.status, error);
};
