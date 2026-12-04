"use client";

import { SettingsTab } from "@/components/settings/layout";
import { Field } from "@/components/ui/field";
import { useService, useServiceCrumbs } from "../../frame";
import { Pair, SectionForm } from "../section-form";

// A service's settings · Deploy: when a new container counts as healthy,
// and the volume that keeps its data. Saving stages it for the next deploy.
export const ServiceDeployView = () => {
  const service = useService();
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Deploy" }
  );
  const s = service.draft ?? service.settings;
  return (
    <SettingsTab title="Deploy">
      <SectionForm
        service={service}
        section="deploy"
        title="Deploy"
        meta="When a new container counts as healthy, and where data lives"
      >
        {(state) => (
          <>
            <Field
              label="Health check path"
              hint="A new deploy takes traffic once this answers. Blank waits for the port to open."
              name="health_path"
              errors={state.errors}
              className="max-w-160"
            >
              <input
                type="text"
                id="health_path"
                name="health_path"
                className="font-mono"
                placeholder="/up"
                defaultValue={s.health_path}
              />
            </Field>
            <Pair>
              <Field label="Restart policy" name="restart_policy">
                <select
                  id="restart_policy"
                  name="restart_policy"
                  defaultValue={s.restart.policy}
                >
                  <option value="on-failure">On failure</option>
                  <option value="always">Always</option>
                  <option value="no">Never</option>
                </select>
              </Field>
              <Field
                label="Max retries"
                hint="For On failure: how often Docker restarts it before giving up."
                name="max_retries"
                errors={state.errors}
              >
                <input
                  type="number"
                  id="max_retries"
                  name="max_retries"
                  className="font-mono"
                  min={0}
                  required
                  defaultValue={s.restart.max_retries}
                />
              </Field>
            </Pair>
            <Field
              label="Volume"
              hint="Where its data is mounted. A service with a volume runs on one node and restarts on deploy; without one it runs on every node of its project."
              name="volume_path"
              errors={state.errors}
              className="max-w-160"
            >
              <input
                type="text"
                id="volume_path"
                name="volume_path"
                className="font-mono"
                placeholder="/data"
                defaultValue={s.volume_path}
              />
            </Field>
          </>
        )}
      </SectionForm>
    </SettingsTab>
  );
};
