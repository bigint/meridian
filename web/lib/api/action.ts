import {
  type QueryClient,
  useMutation,
  useQueryClient
} from "@tanstack/react-query";
import { toast } from "sonner";
import { useRouter } from "@/lib/navigation";
import { truncate } from "@/lib/text";
import { ApiError } from "./client";

const tryAgain = "Something went wrong. Try again.";

// What a form shows after a failed submit: a sentence, or field errors by
// field name.
export type Problems = {
  error?: string;
  errors?: Record<string, string[]>;
};

// Invalid is a form the browser refuses before asking the API, with its
// field errors in the API's shape.
export class Invalid extends Error {
  constructor(readonly fields: Record<string, string[]>) {
    super("Invalid form");
    this.name = "Invalid";
  }
}

// problemsOf turns a failed change into what its form shows: a 422's field
// errors, the sentence the API answered with, or else "try again".
export const problemsOf = (error: unknown): Problems => {
  if (!error) return {};
  if (error instanceof Invalid) return { errors: error.fields };
  if (error instanceof ApiError) {
    const fields = error.fields;
    if (fields) return { errors: fields };
    return { error: error.said ?? tryAgain };
  }
  return { error: tryAgain };
};

// field reads a text field of the form, or "" when it is missing or a file.
export const field = (form: FormData, name: string): string => {
  const value = form.get(name);
  return typeof value === "string" ? value : "";
};

// onSubmit is a form's submit handler: it keeps the browser from sending the
// form, and hands its fields and the form itself to run.
export const onSubmit = (
  run: (fields: FormData, form: HTMLFormElement) => void
) => {
  return (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    run(new FormData(event.currentTarget), event.currentTarget);
  };
};

// clear empties the named inputs of a form: a secret is never left in a
// form after it was sent.
export const clear = (form: HTMLFormElement, ...names: string[]): void => {
  for (const name of names) {
    const input = form.elements.namedItem(name);
    if (input instanceof HTMLInputElement) input.value = "";
  }
};

// Every read but a log view's: those keep their stream (see queries).
const reads = {
  predicate: (query: { meta?: { stream?: boolean } }) => !query.meta?.stream
};

// leave readies the cache for a change that moves to another page: what is
// on screen is marked stale but not asked for again, so the page being left
// never shows a deleted thing's 404, and what isn't on screen is dropped, so
// the next page opens with what the change made.
const leave = (client: QueryClient): void => {
  void client.invalidateQueries({ ...reads, refetchType: "none" });
  client.removeQueries({ ...reads, type: "inactive" });
};

// Where a change goes once it worked, and what it says. With no to, or a to
// that is this page, it stays.
type Outcome = { notice?: string; to?: string } | undefined;

// The longest a toast's words run, in characters.
const toastLength = 500;

// useAction runs a change through the API: on success it toasts its notice
// (components/toaster.tsx) and opens the page it names, or refreshes this
// one; on failure a button (alert: true) toasts why, while a form reads its
// problems from the mutation's error.
export const useAction = <TData = void, TVariables = void>(options: {
  run: (variables: TVariables) => Promise<TData>;
  done?: (data: TData, variables: TVariables) => Outcome;
  alert?: boolean;
  signingIn?: boolean;
}) => {
  const router = useRouter();
  const client = useQueryClient();
  return useMutation({
    mutationFn: options.run,
    // Variables can hold secrets: a finished mutation leaves the cache as
    // soon as nothing shows it (its form is gone), not minutes later.
    gcTime: 0,
    meta: options.signingIn ? { signingIn: true } : undefined,
    onSuccess: async (data, variables) => {
      const { notice, to } = options.done?.(data, variables) ?? {};
      if (notice) toast.success(truncate(notice, toastLength));
      const here = window.location.pathname + window.location.search;
      if (to && to !== here) {
        leave(client);
        router.push(to);
        return;
      }
      await client.invalidateQueries(reads);
    },
    onError: (error) => {
      if (!options.alert) return;
      if (error instanceof ApiError && error.status === 401) return;
      const { error: sentence, errors } = problemsOf(error);
      const why = sentence ?? Object.values(errors ?? {}).flat()[0];
      if (why) toast.error(truncate(why, toastLength));
    }
  });
};
