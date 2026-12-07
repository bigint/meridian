import { field } from "@/lib/api/action";
import { post } from "@/lib/api/client";
import type { FirstRunRequest, SignInRequest } from "@/lib/api/types";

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
