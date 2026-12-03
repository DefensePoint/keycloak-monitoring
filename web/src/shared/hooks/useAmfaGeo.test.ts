import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement } from "react";
import { useAmfaGeo } from "./useAmfaGeo";
import { apiClient } from "@/shared/lib/apiClient";

vi.mock("@/shared/lib/apiClient", () => ({
  apiClient: {
    get: vi.fn(),
  },
}));

describe("useAmfaGeo", () => {
  let queryClient: QueryClient;

  const wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);

  beforeEach(() => {
    vi.clearAllMocks();
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
  });

  it("does not fetch until a realm is selected", () => {
    renderHook(() => useAmfaGeo({ tenantId: "tenant-1" }), { wrapper });

    expect(apiClient.get).not.toHaveBeenCalled();
  });

  it("asks a relative range up to the moment of each request", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-11-27T10:00:00Z"));
    vi.mocked(apiClient.get).mockResolvedValue([]);

    const { result } = renderHook(
      () =>
        useAmfaGeo({
          tenantId: "tenant-1",
          realm: "master",
          range: { kind: "relative", minutes: 60 },
        }),
      { wrapper },
    );
    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    vi.setSystemTime(new Date("2026-11-27T10:00:30Z"));
    await result.current.refetch();
    vi.useRealTimers();

    expect(vi.mocked(apiClient.get).mock.calls.map((c) => c[1])).toEqual([
      {
        realm_id: "master",
        start_time: "2026-11-27T09:00:00.000Z",
        end_time: "2026-11-27T10:00:00.000Z",
      },
      {
        realm_id: "master",
        start_time: "2026-11-27T09:00:30.000Z",
        end_time: "2026-11-27T10:00:30.000Z",
      },
    ]);
  });

  it("sends no time bounds for all time", async () => {
    vi.mocked(apiClient.get).mockResolvedValue([]);

    const { result } = renderHook(
      () =>
        useAmfaGeo({
          tenantId: "tenant-1",
          realm: "master",
          range: { kind: "all" },
        }),
      { wrapper },
    );
    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    expect(apiClient.get).toHaveBeenCalledWith("/tenants/tenant-1/amfa/geo", {
      realm_id: "master",
    });
  });
});
