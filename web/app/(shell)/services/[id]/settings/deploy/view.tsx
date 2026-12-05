"use client";

import { SettingsTab } from "@/components/settings/layout";
import { Field } from "@/components/ui/field";
import { useService, useServiceCrumbs } from "../../frame";
import { Pair, SectionForm } from "../section-form";

// A service's settings · Deploy: when a new container counts as healthy,
// where its copies run and what each may use, and the volume that keeps
// its data. Saving stages it for the next deploy.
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
        meta="When a new container counts as healthy, where it runs, what it may use"
      >
        {(state) => (
          <>
            <Pair>
              <Field
                label="Health check path"
                hint="A new deploy takes traffic once this answers, asked for the service's domain. Blank waits for the port to open."
                name="health_path"
                errors={state.errors}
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
              <Field
                label="Health check timeout"
                hint="Seconds a new deploy has to pass it, migrations and warm-up included."
                name="health_timeout"
                errors={state.errors}
              >
                <input
                  type="number"
                  id="health_timeout"
                  name="health_timeout"
                  className="font-mono"
                  min={1}
                  max={1200}
                  required
                  defaultValue={s.health_timeout}
                />
              </Field>
            </Pair>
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
              label="Runs on"
              hint="One node suits a worker, a bot or a scheduler that must not run twice; Meridian moves it if its node goes away. A service with a volume runs on one node either way."
              name="one_node"
              className="max-w-160"
            >
              <select
                id="one_node"
                name="one_node"
                defaultValue={s.one_node ? "one" : "every"}
              >
                <option value="every">Every node of its project</option>
                <option value="one">One node</option>
              </select>
            </Field>
            <Field
              label="Volume"
              hint="Where its data is mounted. A service with a volume runs on one node and restarts on deploy."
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
            <Pair>
              <Field
                label="Memory limit"
                hint="MiB each copy may use before it is killed. Blank for no limit."
                name="memory_mib"
                errors={state.errors}
              >
                <input
                  type="number"
                  id="memory_mib"
                  name="memory_mib"
                  className="font-mono"
                  min={6}
                  placeholder="No limit"
                  defaultValue={s.memory_mib || ""}
                />
              </Field>
              <Field
                label="CPU limit"
                hint="Cores each copy may use, such as 0.5. Blank for no limit."
                name="cpu_millicores"
                htmlFor="cpus"
                errors={state.errors}
              >
                <input
                  type="number"
                  id="cpus"
                  name="cpus"
                  className="font-mono"
                  min={0.01}
                  step="any"
                  placeholder="No limit"
                  defaultValue={s.cpu_millicores ? s.cpu_millicores / 1000 : ""}
                />
              </Field>
            </Pair>
          </>
        )}
      </SectionForm>
    </SettingsTab>
  );
};
