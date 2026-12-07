import { FieldErrors } from "@/components/form-errors";

const roles = [
  {
    value: "node",
    name: "Node",
    detail: "Runs your services' containers."
  },
  {
    value: "builder",
    name: "Builder",
    detail: "Builds your repositories into images with Railpack."
  }
] as const;

export const RoleChoices = ({
  errors
}: {
  errors?: Record<string, string[]>;
}) => {
  return (
    <fieldset className="flex flex-col gap-1">
      <legend className="sr-only">Roles</legend>
      <div className="grid grid-cols-auto-sm gap-2.5">
        {roles.map((role) => (
          <label
            key={role.value}
            className="flex cursor-pointer gap-2.5 rounded-card border border-line px-3.5 py-3 has-checked:border-accent/50 has-checked:bg-accent-soft"
          >
            <input
              type="checkbox"
              name="role"
              value={role.value}
              defaultChecked={role.value === "node"}
              className="mt-1"
            />
            <span className="flex flex-col gap-0.5">
              <span className="font-medium">{role.name}</span>
              <span className="text-xs text-ink-muted">{role.detail}</span>
            </span>
          </label>
        ))}
      </div>
      <FieldErrors errors={errors} name="roles" />
    </fieldset>
  );
};
