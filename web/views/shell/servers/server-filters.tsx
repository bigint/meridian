import { useTypedFilter } from "@/components/board/filters";
import { Button } from "@/components/ui/button";

export const ServerFilters = ({
  query,
  region,
  provider,
  role,
  silentOnly,
  silent,
  regions,
  providers,
  roles,
  setParam
}: {
  query: string;
  region: string;
  provider: string;
  role: string;
  silentOnly: boolean;
  silent: number;
  regions: string[];
  providers: string[];
  roles: string[];
  setParam: (key: string, value: string) => void;
}) => {
  return (
    <form
      onSubmit={(e) => e.preventDefault()}
      data-dense=""
      className="flex flex-wrap items-center gap-3"
    >
      <SearchBox value={query} onChange={(v) => setParam("q", v)} />
      <Pick
        label="Region"
        all="All regions"
        value={region}
        options={regions}
        onChange={(v) => setParam("region", v)}
      />
      {providers.length > 0 && (
        <Pick
          label="Provider"
          all="All providers"
          value={provider}
          options={providers}
          onChange={(v) => setParam("provider", v)}
        />
      )}
      {roles.length > 0 && (
        <Pick
          label="Role"
          all="All roles"
          value={role}
          options={roles}
          onChange={(v) => setParam("role", v)}
        />
      )}
      <Button
        type="button"
        pressed={silentOnly}
        onClick={() => setParam("silent", silentOnly ? "" : "1")}
      >
        Only silent <span className="font-mono">{silent}</span>
      </Button>
    </form>
  );
};

const SearchBox = ({
  value,
  onChange
}: {
  value: string;
  onChange: (value: string) => void;
}) => {
  const [text, setText] = useTypedFilter(value, onChange);
  return (
    <>
      <label htmlFor="q" className="sr-only">
        Search servers
      </label>
      <input
        type="search"
        id="q"
        name="q"
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
        placeholder="Name, hostname or label"
      />
    </>
  );
};

const Pick = ({
  label,
  all,
  value,
  options,
  onChange
}: {
  label: string;
  all: string;
  value: string;
  options: string[];
  onChange: (value: string) => void;
}) => {
  const id = `pick-${label.toLowerCase()}`;
  return (
    <>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{all}</option>
        {options.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
      </select>
    </>
  );
};
