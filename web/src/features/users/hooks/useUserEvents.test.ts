import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement } from "react";
import { useUserEvents, USER_EVENTS_LIMIT } from "./useUserEvents";
import { eventService } from "../services";

vi.mock("../services", () => ({
  eventService: {
    getEvents: vi.fn(),
  },
}));

describe("useUserEvents", () => {
  let queryClient: QueryClient;

  const wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);

  beforeEach(() => {
    vi.clearAllMocks();
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
  });

  it("asks a relative range up to the moment of each request", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-11-27T10:00:00Z"));
    vi.mocked(eventService.getEvents).mockResolvedValue({
      events: [],
      total: 0,
    } as never);

    const { result } = renderHook(
      () =>
        useUserEvents({
          tenantId: "tenant-1",
          realmName: "master",
          userId: "user-1",
          range: { kind: "relative", minutes: 60 },
        }),
      { wrapper },
    );
    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    vi.setSystemTime(new Date("2026-11-27T10:00:30Z"));
    await result.current.refetch();
    vi.useRealTimers();

    expect(vi.mocked(eventService.getEvents).mock.calls[1]).toEqual([
      "tenant-1",
      USER_EVENTS_LIMIT,
      0,
      "2026-11-27T09:00:30.000Z",
      "2026-11-27T10:00:30.000Z",
      { severity: undefined, userId: "user-1", realm: "master" },
    ]);
  });
});
