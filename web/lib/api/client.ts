import createClient from "openapi-fetch";
import type { paths } from "./schema";

// api is the browser's client for the Rust API, on this same origin. The
// session cookie rides along on its own, and a change sends an Origin header
// the API checks. It never follows a redirect.
export const api = createClient<paths>({
  baseUrl: "",
  headers: { Accept: "application/json" },
  credentials: "same-origin",
  redirect: "error"
});

// ApiError is an API call that answered with anything but success: its
// status and the body it sent, which is JSON when the API wrote it.
export class ApiError extends Error {
  // said is the sentence the API answered with, worded for people, if any.
  readonly said?: string;

  constructor(
    readonly status: number,
    readonly body: unknown
  ) {
    super(messageOf(body) ?? `The API answered ${status}.`);
    this.name = "ApiError";
    this.said = messageOf(body);
  }

  // code is the machine-readable code history and the explorer answer
  // with ("E_HISTORY_UNAVAILABLE"), or undefined.
  get code(): string | undefined {
    const code = objectOf(this.body)?.code;
    return typeof code === "string" ? code : undefined;
  }

  // fields are a 422's field errors, by field name, or undefined.
  get fields(): Record<string, string[]> | undefined {
    const errors = objectOf(this.body)?.errors;
    if (this.status !== 422 || !objectOf(errors)) return undefined;
    const fields = errors as Record<string, string[]>;
    return Object.keys(fields).length > 0 ? fields : undefined;
  }
}

// isStatus reports whether error is an API answer with that status.
export const isStatus = (error: unknown, status: number): boolean => {
  return error instanceof ApiError && error.status === status;
};

const objectOf = (value: unknown): Record<string, unknown> | null => {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
};

// messageOf is the sentence an error body carries, if any. The API answers
// one of four shapes (server/src/api/error.rs): {error}, {errors} for a
// form, and {code, message} or {code, message, pos} for history and the
// explorer. Only a form's has no sentence: its fields carry the messages.
const messageOf = (body: unknown): string | undefined => {
  const object = objectOf(body);
  for (const key of ["error", "message"]) {
    const said = object?.[key];
    if (typeof said === "string" && said !== "") return said;
  }
  return undefined;
};

type Answer<T> = { data?: T; error?: unknown; response: Response };

// data returns what a call answered, or throws an ApiError for anything but
// success.
export const data = async <T>(call: Promise<Answer<T>>): Promise<T> => {
  const { data, error, response } = await call;
  if (!response.ok || data === undefined) {
    throw new ApiError(response.status, error);
  }
  return data;
};

// done waits for a call that answers with no body, and throws an ApiError
// for anything but success.
export const done = async (call: Promise<Answer<unknown>>): Promise<void> => {
  const { error, response } = await call;
  if (!response.ok) throw new ApiError(response.status, error);
};
