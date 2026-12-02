import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/shared/lib/apiClient";
import { resolveTimeRange, type TimeRangeValue } from "@/shared/utils";
import type { AmfaGeoBucket } from "@/shared/types";

interface UseAmfaGeoParams {
  tenantId?: string;
  realm?: string;
  /** Resolved when each request is made, so a relative range stays current. */
  range?: TimeRangeValue;
}

/**
 * AMFA geo buckets for the login map. Gated on tenant + realm: the backend
 * `/amfa/geo` endpoint is per-realm, so the query stays idle until a specific
 * realm is selected.
 */
export const useAmfaGeo = (params: UseAmfaGeoParams) =>
  useQuery({
    queryKey: ["amfa", "geo", params],
    queryFn: () => {
      const query: Record<string, string> = { realm_id: params.realm! };
      const { startTime, endTime } = resolveTimeRange(params.range);
      if (startTime) query.start_time = startTime;
      if (endTime) query.end_time = endTime;
      return apiClient.get<AmfaGeoBucket[]>(
        `/tenants/${params.tenantId}/amfa/geo`,
        query,
      );
    },
    enabled: Boolean(params.tenantId && params.realm),
    refetchInterval: 60_000,
  });
