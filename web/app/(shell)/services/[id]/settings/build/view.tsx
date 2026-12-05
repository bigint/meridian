"use client";

import { SettingsTab } from "@/components/settings/layout";
import { Field, Hint } from "@/components/ui/field";
import { useService, useServiceCrumbs } from "../../frame";
import { SectionForm } from "../section-form";

// A service's settings · Build: how its image is made and started.
// Saving stages it for the next deploy.
export const ServiceBuildView = () => {
  const service = useService();
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Build" }
  );
  const s = service.draft ?? service.settings;
  const repo = s.source.kind === "repo";
  return (
    <SettingsTab title="Build">
      <SectionForm
        service={service}
        section="build"
        title="Build"
        meta="How the image is made and started"
      >
        {(state) => (
          <>
            {repo && (
              <>
                <Hint>
                  Meridian builds with the Dockerfile in the root directory, or
                  with Railpack when there is none. The root directory is what
                  the build sees. The build gets the service&apos;s variables,
                  and MERIDIAN_GIT_COMMIT_SHA with the commit: Railpack in every
                  step, a Dockerfile as a build argument for each one it
                  declares with ARG, and as a secret.
                </Hint>
                <Field
                  label="Dockerfile path"
                  hint="From the root directory. Blank uses its Dockerfile."
                  name="dockerfile_path"
                  errors={state.errors}
                >
                  <input
                    type="text"
                    id="dockerfile_path"
                    name="dockerfile_path"
                    className="font-mono"
                    placeholder="apps/web/Dockerfile"
                    maxLength={255}
                    defaultValue={s.source.dockerfile_path}
                  />
                </Field>
                <Field
                  label="Build command"
                  hint="Blank lets Railpack pick one. A Dockerfile ignores it."
                  name="build_command"
                >
                  <input
                    type="text"
                    id="build_command"
                    name="build_command"
                    className="font-mono"
                    defaultValue={s.build_command}
                  />
                </Field>
              </>
            )}
            <Field
              label="Start command"
              hint="Blank runs the image's own command."
              name="start_command"
            >
              <input
                type="text"
                id="start_command"
                name="start_command"
                className="font-mono"
                defaultValue={s.start_command}
              />
            </Field>
          </>
        )}
      </SectionForm>
    </SettingsTab>
  );
};
