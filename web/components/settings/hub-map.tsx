// HubMap draws where Meridian runs on a flat world: a 360 by 180 grid, one
// unit a degree, with the hub's dot at its longitude and latitude. Nothing
// is drawn without both.
export const HubMap = ({
  latitude,
  longitude
}: {
  latitude: number | null;
  longitude: number | null;
}) => {
  const placed =
    latitude !== null &&
    longitude !== null &&
    Math.abs(latitude) <= 90 &&
    Math.abs(longitude) <= 180;
  const label = placed
    ? `Hub at ${Math.abs(latitude).toFixed(2)} ${latitude < 0 ? "S" : "N"}, ${Math.abs(longitude).toFixed(2)} ${longitude < 0 ? "W" : "E"}`
    : "No hub placed yet";
  return (
    <svg
      viewBox="0 0 360 180"
      role="img"
      aria-label={label}
      className="block h-37.5 max-w-75 flex-[1_1_220px] rounded-lg border border-line bg-surface"
    >
      <path
        d="M0 45H360M0 90H360M0 135H360M60 0V180M120 0V180M180 0V180M240 0V180M300 0V180"
        className="fill-none stroke-line"
        strokeWidth={1}
      />
      {placed && (
        <>
          <circle
            cx={longitude + 180}
            cy={90 - latitude}
            r={12}
            className="fill-accent-soft"
          />
          <circle
            cx={longitude + 180}
            cy={90 - latitude}
            r={5}
            className="fill-accent"
          />
        </>
      )}
    </svg>
  );
};
