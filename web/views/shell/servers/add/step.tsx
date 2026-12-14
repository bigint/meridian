export const Step = ({
  n,
  title,
  last,
  children
}: {
  n: number;
  title: string;
  last: boolean;
  children: React.ReactNode;
}) => {
  return (
    <div
      className={`flex gap-4 px-5 pt-5 pb-6 ${last ? "" : "border-b border-line"}`}
    >
      <span
        className="grid size-8 shrink-0 place-items-center rounded-full bg-raised text-sm font-semibold"
        aria-hidden="true"
      >
        {n}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        {children}
      </div>
    </div>
  );
};
