/**
 * The time range a page shows, as the user chose it.
 *
 * A relative range ("last 7 days") is kept as its length, not as two
 * timestamps, so it can end at the moment of each request: turning it into a
 * fixed start and end when it was chosen made the page stop at that moment,
 * and auto-refresh and Refresh never showed newer events. A custom range the
 * user picked keeps its own start and end.
 */
export type TimeRangeValue =
  | { kind: "relative"; minutes: number }
  | { kind: "absolute"; start: string; end: string }
  | { kind: "all" };

export interface TimeBounds {
  startTime?: string;
  endTime?: string;
}

/**
 * The start and end to request for a range, as ISO timestamps. Call it when
 * the request is made (inside a query function), not when the range is
 * chosen, so that a relative range ends at that moment.
 */
export function resolveTimeRange(
  range: TimeRangeValue | undefined,
  now: Date = new Date(),
): TimeBounds {
  if (!range || range.kind === "all") {
    return { startTime: undefined, endTime: undefined };
  }
  if (range.kind === "absolute") {
    return { startTime: range.start, endTime: range.end };
  }
  return {
    startTime: new Date(now.getTime() - range.minutes * 60_000).toISOString(),
    endTime: now.toISOString(),
  };
}
