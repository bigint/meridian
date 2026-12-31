import { expect, test } from "vitest";
import { ApiError } from "@/lib/api/client";
import { deployedStaged } from "./deploy-staged";

const ok = { status: "fulfilled", value: {} } as const;
const refused = (status: number, body: unknown) =>
  ({ status: "rejected", reason: new ApiError(status, body) }) as const;

test("says how many deploy", () => {
  expect(deployedStaged(["api", "web"], [ok, ok])).toEqual({
    notice: "Deploying 2 services."
  });
});

test("names each that failed, and why, beside those that deploy", () => {
  const said = deployedStaged(
    ["api", "web", "worker"],
    [
      refused(409, { error: "A build is running." }),
      ok,
      refused(422, { errors: { branch: ["isn't in the repository"] } })
    ]
  );
  expect(said.notice).toBe("Deploying 1 service.");
  expect(said.problem).toBe(
    "api didn't deploy: A build is running. worker didn't deploy: isn't in the repository"
  );
});

test("claims nothing deploys when all failed", () => {
  const said = deployedStaged(["api"], [refused(500, undefined)]);
  expect(said.notice).toBeUndefined();
  expect(said.problem).toBe(
    "api didn't deploy: Something went wrong. Try again."
  );
});
