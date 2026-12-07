import { type Plot, W } from "./draw";
import { RANGE_WORDS, type Range, toneText } from "./format";

export const PlotSvg = ({
  plot,
  height: H,
  title,
  range
}: {
  plot: Plot;
  height: number;
  title: string;
  range: Range;
}) => (
  <svg
    className="block w-full overflow-visible"
    viewBox={`0 0 ${W} ${H}`}
    height={H}
    preserveAspectRatio="none"
    role="img"
    aria-label={`${title}, ${RANGE_WORDS[range]}. ${plot.latest}`}
  >
    <path data-chart="grid" d={plot.grid} />
    {plot.drawn.map(
      (s) =>
        s.area && (
          <path
            key={`area-${s.key}`}
            data-chart="area"
            data-tone={s.tone}
            className={toneText[s.tone]}
            d={s.area}
          />
        )
    )}
    {plot.drawn.map(
      (s) =>
        s.bars && (
          <path
            key={`bars-${s.key}`}
            data-chart="bars"
            className={toneText[s.tone]}
            d={s.bars}
          />
        )
    )}
    {plot.drawn.map(
      (s) =>
        s.line && (
          <path
            key={`line-${s.key}`}
            data-chart="line"
            data-dash={s.dash ? "" : undefined}
            className={toneText[s.tone]}
            d={s.line}
          />
        )
    )}
    {plot.limitD && <path data-chart="limit" d={plot.limitD} />}
    {plot.deployD && <path data-chart="deploy" d={plot.deployD} />}
    <path data-chart="base" d={plot.base} />
  </svg>
);
