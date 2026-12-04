"use client";

import { SettingsTab } from "@/components/settings/layout";
import { Field } from "@/components/ui/field";
import { useService, useServiceCrumbs } from "../../frame";
import { Pair, SectionForm } from "../section-form";

// A service's settings · Networking: the port its requests go to.
// Saving stages it for the next deploy.
export const ServiceNetworkingView = () => {
  const service = useService();
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Networking" }
  );
  const s = service.draft ?? service.settings;
  return (
    <SettingsTab title="Networking">
      <SectionForm
        service={service}
        section="networking"
        title="Networking"
        meta="Where the proxy sends its requests"
      >
        {(state) => (
          <Pair>
            <Field
              label="Port"
              hint="Meridian sets PORT to it and sends the domains' requests there."
              name="port"
              errors={state.errors}
            >
              <input
                type="number"
                id="port"
                name="port"
                className="font-mono"
                min={1}
                max={65535}
                required
                defaultValue={s.port}
              />
            </Field>
          </Pair>
        )}
      </SectionForm>
    </SettingsTab>
  );
};
