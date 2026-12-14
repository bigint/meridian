import { field } from "@/lib/api/action";
import { post } from "@/lib/api/client";
import type {
  AcceptLinkRequest,
  FirstRunRequest,
  SignInRequest
} from "@/lib/api/types";

export const signIn = (form: FormData): Promise<void> => {
  return post("/api/session", {
    email_address: field(form, "email_address"),
    password: field(form, "password")
  } satisfies SignInRequest);
};

export const firstRun = (form: FormData): Promise<void> => {
  return post("/api/setup", {
    setup_code: field(form, "setup_code"),
    name: field(form, "name"),
    email_address: field(form, "email_address"),
    password: field(form, "password")
  } satisfies FirstRunRequest);
};

// A reset has no name input: the server keeps the account's own.
export const acceptLink = (token: string, form: FormData): Promise<void> => {
  return post(`/api/links/${encodeURIComponent(token)}`, {
    name: field(form, "name"),
    password: field(form, "password")
  } satisfies AcceptLinkRequest);
};
