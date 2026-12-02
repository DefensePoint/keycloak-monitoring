import { describe, it, expect } from "vitest";
import { resolveTimeRange, type TimeRangeValue } from "./timeRange";

describe("resolveTimeRange", () => {
  it("ends a relative range at the given moment", () => {
    const range: TimeRangeValue = { kind: "relative", minutes: 60 };

    expect(resolveTimeRange(range, new Date("2026-11-27T10:00:00Z"))).toEqual({
      startTime: "2026-11-27T09:00:00.000Z",
      endTime: "2026-11-27T10:00:00.000Z",
    });
  });

  it("moves a relative range forward when resolved later", () => {
    const range: TimeRangeValue = { kind: "relative", minutes: 60 };

    expect(resolveTimeRange(range, new Date("2026-11-27T10:00:30Z"))).toEqual({
      startTime: "2026-11-27T09:00:30.000Z",
      endTime: "2026-11-27T10:00:30.000Z",
    });
  });

  it("keeps a custom range where the user put it", () => {
    const range: TimeRangeValue = {
      kind: "absolute",
      start: "2026-11-01T00:00:00.000Z",
      end: "2026-11-02T00:00:00.000Z",
    };

    expect(resolveTimeRange(range, new Date("2026-11-27T10:00:00Z"))).toEqual({
      startTime: "2026-11-01T00:00:00.000Z",
      endTime: "2026-11-02T00:00:00.000Z",
    });
  });

  it("has no bounds for all time", () => {
    expect(resolveTimeRange({ kind: "all" })).toEqual({
      startTime: undefined,
      endTime: undefined,
    });
  });

  it("has no bounds before a range is chosen", () => {
    expect(resolveTimeRange(undefined)).toEqual({
      startTime: undefined,
      endTime: undefined,
    });
  });

  it("uses the current time when no moment is given", () => {
    const before = Date.now();
    const { endTime } = resolveTimeRange({ kind: "relative", minutes: 5 });
    const end = new Date(endTime!).getTime();

    expect(end).toBeGreaterThanOrEqual(before);
    expect(end).toBeLessThanOrEqual(Date.now());
  });
});
