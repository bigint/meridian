import { api, data, done } from "./client";
import type { components } from "./schema";

export type Retention = components["schemas"]["ObservabilityRetention"];
export type ClickHouseConnection =
  components["schemas"]["ClickHouseConnectionInput"];

// connectObservability connects ClickHouse, or changes the connection; an
// empty password keeps the saved one. It answers the new state. A refusal
// is a 422 whose errors are under "connection" (ClickHouse's own message)
// or "url": a form shows them with problemsOf, as for any field.
export function connectObservability(body: ClickHouseConnection) {
  return data(api.PUT("/api/observability/connection", { body }));
}

// disconnectObservability forgets the connection. What ClickHouse holds
// stays there.
export function disconnectObservability(): Promise<void> {
  return done(api.DELETE("/api/observability/connection"));
}

// putRetention saves how many days events and metrics are kept (1-365).
export function putRetention(body: Retention): Promise<void> {
  return done(api.PUT("/api/observability", { body }));
}

// deleteStoredData empties Meridian's tables in ClickHouse. confirm must be
// "meridian". Answers 409 E_HISTORY_OFF or 503 E_HISTORY_UNAVAILABLE as the
// history reads do.
export function deleteStoredData(confirm: string): Promise<void> {
  return done(api.DELETE("/api/observability/data", { body: { confirm } }));
}

// deleteSession signs out one of the user's other sessions.
export function deleteSession(id: number): Promise<void> {
  return done(api.DELETE("/api/sessions/{id}", { params: { path: { id } } }));
}
