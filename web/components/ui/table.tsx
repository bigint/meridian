import { cx } from "@/lib/cx";

// A table scrolls sideways inside its own box, so a wide one never makes the
// page scroll. relative keeps screen-reader-only text inside the box.
// flush drops the box's own border and corners, for a table that runs edge to
// edge inside a card, the card's border framing it. At the card's top or
// bottom edge it takes the card's inner corners, so the header's fill and a
// hovered row stay inside them.
export const TableWrap = ({
  flush = false,
  children
}: {
  flush?: boolean;
  children: React.ReactNode;
}) => {
  return (
    <div
      className={cx(
        "relative overflow-x-auto",
        flush
          ? "first:rounded-t-[calc(var(--radius-card)-1px)] last:rounded-b-[calc(var(--radius-card)-1px)]"
          : "rounded-card border border-line"
      )}
    >
      {children}
    </div>
  );
};

// A data table: ruled rows, a quiet header, a row that lights up under the
// pointer. Put it in a TableWrap. Right-align a number column with text-end.
// A cell marked data-tight (a fixed-width number) has tighter side padding.
export const Table = ({
  className,
  ...props
}: {
  // Layout only: margin.
  className?: string;
} & React.ComponentProps<"table">) => {
  return (
    <table
      className={cx(
        "text-sm cells:border-t cells:border-line cells:px-3 cells:py-2 cells:align-middle body-cells:text-ink-muted head-cells:border-t-0 head-cells:bg-surface head-cells:text-xs head-cells:font-semibold head-cells:tracking-wider head-cells:whitespace-nowrap head-cells:text-ink-muted head-cells:uppercase row-heads:font-medium row-heads:text-ink body-rows:hover:bg-surface tight-cells:px-2",
        className
      )}
      {...props}
    />
  );
};

// What a table shows in place of rows: one cell across all columns.
export const EmptyRow = ({
  columns,
  children
}: {
  columns: number;
  children: React.ReactNode;
}) => {
  return (
    <tr>
      <td colSpan={columns}>
        <div className="py-4 text-center text-ink-muted">{children}</div>
      </td>
    </tr>
  );
};
