import { useState } from "react";
import { SettingsTab } from "@/components/settings/layout";
import { Field } from "@/components/ui/field";
import { useService, useServiceCrumbs } from "../../frame";
import { Pair, SectionForm } from "../section-form";
import { NodesCard } from "./nodes-form";

// A quarter of a GB or vCPU to 8, in quarters; `per` is how many of the field's own unit make one.
const Limit = ({
  label,
  hint,
  name,
  id,
  unit,
  per,
  stored,
  errors
}: {
  label: string;
  hint: string;
  name: string;
  id: string;
  unit: string;
  per: number;
  stored: number;
  errors?: Record<string, string[]>;
}) => {
  const [value, setValue] = useState(stored);
  return (
    <Field
      label={
        <span className="flex justify-between">
          <span>
            {label}:{" "}
            <span className="text-ink">{`${value / per} ${unit}`}</span>
          </span>
          <span className="font-normal">{`Up to 8 ${unit}`}</span>
        </span>
      }
      hint={hint}
      name={name}
      htmlFor={id}
      errors={errors}
    >
      <input
        type="range"
        id={id}
        name={id}
        className="w-full accent-accent"
        min={per / 4}
        max={per * 8}
        step={per / 4}
        defaultValue={stored}
        onChange={(event) => setValue(Number(event.currentTarget.value))}
      />
    </Field>
  );
};

export const ServiceDeployView = () => {
  const service = useService();
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Deploy" }
  );
  const s = service.draft ?? service.settings;
  return (
    <SettingsTab title="Deploy">
      <NodesCard
        id={service.id}
        nodeIds={service.node_ids}
        draftNodeIds={service.draft_node_ids}
        hasVolume={Boolean(service.volume)}
      />
      <SectionForm
        service={service}
        section="deploy"
        title="Deploy"
        meta="When a new container counts as healthy, what it may use"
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
                  max={600}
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
            <Pair>
              <Limit
                label="Memory"
                hint="A copy that uses more is killed."
                name="memory_mib"
                id="memory_mib"
                unit="GB"
                per={1024}
                stored={s.memory_mib}
                errors={state.errors}
              />
              <Limit
                label="CPU"
                hint="The most each copy may use."
                name="cpu_millicores"
                id="cpus"
                unit="vCPU"
                per={1}
                stored={s.cpu_millicores / 1000}
                errors={state.errors}
              />
            </Pair>
          </>
        )}
      </SectionForm>
    </SettingsTab>
  );
};
