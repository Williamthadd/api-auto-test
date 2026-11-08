import {
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import type { MetricSample } from '../../api/types';
import { formatDuration } from '../../lib/format';

export interface Series {
  key: keyof MetricSample;
  label: string;
  color: string;
  /** Right-hand axis (for a second unit). */
  right?: boolean;
}

/**
 * One time-series chart of per-second samples. Animation is off so the live
 * view does not re-animate every second.
 */
export function MetricChart({
  title,
  samples,
  series,
  format = (v) => String(Math.round(v * 100) / 100),
  formatRight,
  leftMax,
  rightMax,
}: {
  title: string;
  samples: readonly MetricSample[];
  series: Series[];
  format?: (v: number) => string;
  formatRight?: (v: number) => string;
  /** Smallest upper bound of the axis, so an all-zero series is not stretched to a huge scale. */
  leftMax?: number;
  rightMax?: number;
}) {
  const hasRight = series.some((s) => s.right);
  return (
    <figure className="flex min-w-0 flex-col gap-2 rounded-lg border border-zinc-200 bg-white p-3 dark:border-zinc-800 dark:bg-zinc-900">
      <figcaption className="text-sm font-medium">{title}</figcaption>
      <div
        className="h-48 text-zinc-500"
        role="img"
        aria-label={`${title} chart over ${formatDuration(samples.length)}`}
      >
        {samples.length === 0 ? (
          <p className="flex h-full items-center justify-center text-sm">
            Waiting for the first samples…
          </p>
        ) : (
          <ResponsiveContainer width="100%" height="100%">
            <LineChart data={samples} margin={{ top: 4, right: 8, bottom: 0, left: 0 }}>
              <CartesianGrid stroke="currentColor" strokeOpacity={0.15} vertical={false} />
              <XAxis
                dataKey="t"
                type="number"
                domain={['dataMin', 'dataMax']}
                tickFormatter={(t: number) => formatDuration(t)}
                tick={{ fill: 'currentColor', fontSize: 11 }}
                stroke="currentColor"
                strokeOpacity={0.3}
              />
              <YAxis
                yAxisId="left"
                domain={[0, (dataMax: number) => Math.max(dataMax, leftMax ?? 0)]}
                tickFormatter={format}
                tick={{ fill: 'currentColor', fontSize: 11 }}
                stroke="currentColor"
                strokeOpacity={0.3}
                width={56}
              />
              {hasRight && (
                <YAxis
                  yAxisId="right"
                  orientation="right"
                  domain={[0, (dataMax: number) => Math.max(dataMax, rightMax ?? 0)]}
                  tickFormatter={formatRight ?? format}
                  tick={{ fill: 'currentColor', fontSize: 11 }}
                  stroke="currentColor"
                  strokeOpacity={0.3}
                  width={56}
                />
              )}
              <Tooltip
                labelFormatter={(t) => `t = ${formatDuration(Number(t))}`}
                formatter={(v, name) => {
                  const s = series.find((x) => x.label === name);
                  const f = s?.right ? (formatRight ?? format) : format;
                  return [f(Number(v)), name];
                }}
                contentStyle={{ fontSize: 12 }}
              />
              <Legend wrapperStyle={{ fontSize: 12 }} />
              {series.map((s) => (
                <Line
                  key={s.key}
                  yAxisId={s.right ? 'right' : 'left'}
                  type="monotone"
                  dataKey={s.key}
                  name={s.label}
                  stroke={s.color}
                  strokeWidth={2}
                  dot={false}
                  isAnimationActive={false}
                />
              ))}
            </LineChart>
          </ResponsiveContainer>
        )}
      </div>
    </figure>
  );
}
