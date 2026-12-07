import { field } from "@/lib/api/action";
import { api, done } from "@/lib/api/client";

export const signIn = (form: FormData): Promise<void> => {
  return done(
    api.POST("/api/session", {
      body: {
        email_address: field(form, "email_address"),
        password: field(form, "password")
      }
    })
  );
};

export const firstRun = (form: FormData): Promise<void> => {
  return done(
    api.POST("/api/setup", {
      body: {
        setup_code: field(form, "setup_code"),
        name: field(form, "name"),
        email_address: field(form, "email_address"),
        password: field(form, "password")
      }
    })
  );
};
