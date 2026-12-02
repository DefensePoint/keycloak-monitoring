import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement } from "react";
import {
  useEvents,
  useEventStats,
  isEventNotFoundError,
  EVENT_NOT_FOUND,
} from "./useEvents";
import { eventsService } from "@/shared/services";

vi.mock("@/shared/services", () => ({
  eventsService: {
    getEvents: vi.fn(),
    getStats: vi.fn(),
  },
}));

describe("useEvents hooks", () => {
  let queryClient: QueryClient;

  const wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);

  beforeEach(() => {
    vi.clearAllMocks();
    queryClient = new QueryClient({
      defaultOptions: {
        queries: {
          retry: false,
        },
      },
    });
  });

  describe("useEvents", () => {
    it("should not fetch when tenantId is undefined", () => {
      renderHook(() => useEvents({ tenantId: undefined }), { wrapper });

      expect(eventsService.getEvents).not.toHaveBeenCalled();
    });

    it("should fetch events with default parameters", async () => {
      const mockData = { events: [], total: 0 };
      vi.mocked(eventsService.getEvents).mockResolvedValue(mockData);

      const { result } = renderHook(() => useEvents({ tenantId: "tenant-1" }), {
        wrapper,
      });

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      expect(eventsService.getEvents).toHaveBeenCalledWith(
        "tenant-1",
        100, // default limit
        0, // default offset
        undefined, // startTime
        undefined, // endTime
        undefined, // source
        undefined, // realm
        { type: undefined, severity: undefined, minRisk: undefined },
      );
    });

    it("should fetch events with custom parameters", async () => {
      const mockData = { events: [], total: 0 };
      vi.mocked(eventsService.getEvents).mockResolvedValue(mockData);

      const { result } = renderHook(
        () =>
          useEvents({
            tenantId: "tenant-1",
            limit: 50,
            offset: 10,
            range: {
              kind: "absolute",
              start: "2024-01-01T00:00:00.000Z",
              end: "2024-01-31T00:00:00.000Z",
            },
            realm: "master",
          }),
        { wrapper },
      );

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      // A realm reaches the service as a realm, not encoded into `source`.
      expect(eventsService.getEvents).toHaveBeenCalledWith(
        "tenant-1",
        50,
        10,
        "2024-01-01T00:00:00.000Z",
        "2024-01-31T00:00:00.000Z",
        undefined, // source
        "master", // realm
        { type: undefined, severity: undefined, minRisk: undefined },
      );
    });

    it("forwards type, severity and minRisk to the service", async () => {
      vi.mocked(eventsService.getEvents).mockResolvedValue({
        events: [],
        total: 0,
      });

      const { result } = renderHook(
        () =>
          useEvents({
            tenantId: "tenant-1",
            type: "LOGIN_ERROR",
            severity: "error",
            minRisk: 3,
          }),
        { wrapper },
      );

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      expect(eventsService.getEvents).toHaveBeenCalledWith(
        "tenant-1",
        100,
        0,
        undefined,
        undefined,
        undefined,
        undefined,
        { type: "LOGIN_ERROR", severity: "error", minRisk: 3 },
      );
    });

    it("refetches when a filter changes", async () => {
      vi.mocked(eventsService.getEvents).mockResolvedValue({
        events: [],
        total: 0,
      });

      const { result, rerender } = renderHook(
        ({ severity }: { severity?: string }) =>
          useEvents({ tenantId: "tenant-1", severity }),
        { wrapper, initialProps: { severity: undefined } },
      );
      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      rerender({ severity: "critical" });

      await waitFor(() => {
        expect(eventsService.getEvents).toHaveBeenCalledTimes(2);
      });
      expect(vi.mocked(eventsService.getEvents).mock.calls[1][7]).toEqual({
        type: undefined,
        severity: "critical",
        minRisk: undefined,
      });
    });

    describe("time range", () => {
      afterEach(() => {
        vi.useRealTimers();
      });

      it("asks a relative range up to the moment of each request", async () => {
        vi.useFakeTimers({ toFake: ["Date"] });
        vi.setSystemTime(new Date("2026-11-27T10:00:00Z"));
        vi.mocked(eventsService.getEvents).mockResolvedValue({
          events: [],
          total: 0,
        });

        const { result } = renderHook(
          () =>
            useEvents({
              tenantId: "tenant-1",
              range: { kind: "relative", minutes: 60 },
            }),
          { wrapper },
        );
        await waitFor(() => {
          expect(result.current.isSuccess).toBe(true);
        });

        // Auto-refresh and the Refresh button both refetch the same query.
        vi.setSystemTime(new Date("2026-11-27T10:00:30Z"));
        await result.current.refetch();

        const calls = vi.mocked(eventsService.getEvents).mock.calls;
        expect(calls).toHaveLength(2);
        expect([calls[0][3], calls[0][4]]).toEqual([
          "2026-11-27T09:00:00.000Z",
          "2026-11-27T10:00:00.000Z",
        ]);
        expect([calls[1][3], calls[1][4]]).toEqual([
          "2026-11-27T09:00:30.000Z",
          "2026-11-27T10:00:30.000Z",
        ]);
      });

      it("keeps a custom range fixed on refetch", async () => {
        vi.useFakeTimers({ toFake: ["Date"] });
        vi.setSystemTime(new Date("2026-11-27T10:00:00Z"));
        vi.mocked(eventsService.getEvents).mockResolvedValue({
          events: [],
          total: 0,
        });

        const { result } = renderHook(
          () =>
            useEvents({
              tenantId: "tenant-1",
              range: {
                kind: "absolute",
                start: "2026-11-01T00:00:00.000Z",
                end: "2026-11-02T00:00:00.000Z",
              },
            }),
          { wrapper },
        );
        await waitFor(() => {
          expect(result.current.isSuccess).toBe(true);
        });

        vi.setSystemTime(new Date("2026-11-27T10:00:30Z"));
        await result.current.refetch();

        const calls = vi.mocked(eventsService.getEvents).mock.calls;
        expect(calls).toHaveLength(2);
        for (const call of calls) {
          expect([call[3], call[4]]).toEqual([
            "2026-11-01T00:00:00.000Z",
            "2026-11-02T00:00:00.000Z",
          ]);
        }
      });
    });

    it("should return event data", async () => {
      const mockData = {
        events: [
          { event_id: "1", type: "LOGIN", severity: "info" },
          { event_id: "2", type: "LOGOUT", severity: "info" },
        ],
        total: 2,
      };
      vi.mocked(eventsService.getEvents).mockResolvedValue(mockData);

      const { result } = renderHook(() => useEvents({ tenantId: "tenant-1" }), {
        wrapper,
      });

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      expect(result.current.data).toEqual(mockData);
    });
  });

  describe("useEventStats", () => {
    it("should not fetch when tenantId is undefined", () => {
      renderHook(() => useEventStats({ tenantId: undefined }), { wrapper });

      expect(eventsService.getStats).not.toHaveBeenCalled();
    });

    it("should fetch event statistics with default parameters", async () => {
      const mockData = { total_events: 100 };
      vi.mocked(eventsService.getStats).mockResolvedValue(mockData);

      const { result } = renderHook(
        () => useEventStats({ tenantId: "tenant-1" }),
        { wrapper },
      );

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      expect(eventsService.getStats).toHaveBeenCalledWith(
        "tenant-1",
        undefined,
        undefined,
        undefined,
      );
    });

    it("should fetch event statistics with custom parameters", async () => {
      const mockData = { total_events: 50 };
      vi.mocked(eventsService.getStats).mockResolvedValue(mockData);

      const { result } = renderHook(
        () =>
          useEventStats({
            tenantId: "tenant-1",
            range: {
              kind: "absolute",
              start: "2024-01-01T00:00:00.000Z",
              end: "2024-01-31T00:00:00.000Z",
            },
            realm: "master",
          }),
        { wrapper },
      );

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      expect(eventsService.getStats).toHaveBeenCalledWith(
        "tenant-1",
        "2024-01-01T00:00:00.000Z",
        "2024-01-31T00:00:00.000Z",
        "master",
      );
    });

    it("asks a relative range up to the moment of each request", async () => {
      vi.useFakeTimers({ toFake: ["Date"] });
      vi.setSystemTime(new Date("2026-11-27T10:00:00Z"));
      vi.mocked(eventsService.getStats).mockResolvedValue({ total_events: 1 });

      const { result } = renderHook(
        () =>
          useEventStats({
            tenantId: "tenant-1",
            range: { kind: "relative", minutes: 60 },
          }),
        { wrapper },
      );
      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      vi.setSystemTime(new Date("2026-11-27T10:00:30Z"));
      await result.current.refetch();
      vi.useRealTimers();

      const calls = vi.mocked(eventsService.getStats).mock.calls;
      expect(calls).toHaveLength(2);
      expect([calls[1][1], calls[1][2]]).toEqual([
        "2026-11-27T09:00:30.000Z",
        "2026-11-27T10:00:30.000Z",
      ]);
    });

    it("should return statistics data", async () => {
      const mockData = {
        total_events: 1000,
        by_type: { LOGIN: 500, LOGOUT: 300, LOGIN_ERROR: 200 },
      };
      vi.mocked(eventsService.getStats).mockResolvedValue(mockData);

      const { result } = renderHook(
        () => useEventStats({ tenantId: "tenant-1" }),
        { wrapper },
      );

      await waitFor(() => {
        expect(result.current.isSuccess).toBe(true);
      });

      expect(result.current.data).toEqual(mockData);
    });
  });
});

describe("isEventNotFoundError", () => {
  it("matches only the single-event endpoint's 404 message", () => {
    expect(isEventNotFoundError(new Error(EVENT_NOT_FOUND))).toBe(true);
    expect(isEventNotFoundError(new Error("HTTP 500"))).toBe(false);
    expect(isEventNotFoundError(new Error("Session expired"))).toBe(false);
    expect(isEventNotFoundError(EVENT_NOT_FOUND)).toBe(false);
    expect(isEventNotFoundError(undefined)).toBe(false);
  });
});
