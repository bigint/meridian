import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";

export const VariablesToolbar = ({
  query,
  onQuery,
  onAdd,
  blocked,
  writes
}: {
  query: string;
  onQuery: (query: string) => void;
  onAdd: () => void;
  blocked: boolean;
  writes: boolean;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="relative max-w-80 flex-[1_1_220px]">
        <label htmlFor="var-search" className="sr-only">
          Filter by name
        </label>
        <Icon
          name="search"
          className="pointer-events-none absolute top-2 left-2.5 text-ink-muted"
        />
        <input
          id="var-search"
          type="search"
          placeholder="Filter by name"
          autoComplete="off"
          className="ps-8"
          value={query}
          onChange={(e) => onQuery(e.target.value)}
        />
      </div>
      {writes && (
        <span className="ms-auto inline-flex gap-2">
          <Button type="button" onClick={onAdd}>
            <Icon name="plus" />
            Add variable
          </Button>
          <Button type="submit" variant="primary" disabled={blocked}>
            Save variables
          </Button>
        </span>
      )}
    </div>
  );
};
