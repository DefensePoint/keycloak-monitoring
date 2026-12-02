import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/shared/lib/apiClient";
import { resolveTimeRange, type TimeRangeValue } from "@/shared/utils";
import type { AmfaStats } from "@/shared/types";

interface UseAmfaStatsParams {
  tenantId?: string;
  realm?: string;
  /** Resolved when each request is made, so a relative range stays current. */
  range?: TimeRangeValue;
}

/**
 * Error code the backend returns (HTTP 501) when a tenant's AMFA transport
 * can't aggregate stats across all realms (see amfa.ErrAllRealmsUnsupported
 * server-side) - e.g. the HTTP-API repository, whose credentials are scoped
 * to a single realm.
 */
export const AMFA_ALL_REALMS_UNSUPPORTED = "amfa_all_realms_unsupported";

/**
 * Error code the backend returns (HTTP 403) when the caller's realm scope does
 * not cover every realm. A property of the caller's permissions, not of the
 * integration, so it stays distinct from AMFA_ALL_REALMS_UNSUPPORTED.
 */
export const AMFA_REALM_SCOPE_REQUIRES_REALM =
  "amfa_realm_scope_requires_realm";

/**
 * Error code the backend returns (HTTP 403) when the caller's realm scope in
 * the tenant is empty: unlike AMFA_REALM_SCOPE_REQUIRES_REALM there is no
 * realm to select, so selecting one cannot lift it either.
 */
export const AMFA_REALM_SCOPE_NO_REALMS = "amfa_realm_scope_no_realms";

export function isAllRealmsUnsupportedError(error: unknown): boolean {
  return (
    error instanceof Error && error.message === AMFA_ALL_REALMS_UNSUPPORTED
  );
}

export function isRealmScopeRequiresRealmError(error: unknown): boolean {
  return (
    error instanceof Error && error.message === AMFA_REALM_SCOPE_REQUIRES_REALM
  );
}

export function isRealmScopeNoRealmsError(error: unknown): boolean {
  return error instanceof Error && error.message === AMFA_REALM_SCOPE_NO_REALMS;
}

/**
 * None of these refusals changes on its own: the first two only once the user
 * selects a single realm, the last only once an administrator grants one.
 */
function isSettledAllRealmsRefusal(error: unknown): boolean {
  return (
    isAllRealmsUnsupportedError(error) ||
    isRealmScopeRequiresRealmError(error) ||
    isRealmScopeNoRealmsError(error)
  );
}

/**
 * AMFA KPI counters. Gated on tenant only: when `realm` is omitted the backend
 * aggregates across every realm in the tenant's AMFA DB ("all realms"), matching
 * the "All Realms" selection on the Events page. Two things can refuse that -
 * the tenant's AMFA transport being unable to aggregate, and the caller's own
 * realm scope not covering every realm - and neither changes until a specific
 * realm is selected, so both stop the retry and the poll.
 */
export const useAmfaStats = (params: UseAmfaStatsParams) =>
  useQuery({
    queryKey: ["amfa", "stats", params],
    queryFn: () => {
      const query: Record<string, string> = {};
      if (params.realm) query.realm_id = params.realm;
      const { startTime, endTime } = resolveTimeRange(params.range);
      if (startTime) query.start_time = startTime;
      if (endTime) query.end_time = endTime;
      return apiClient.get<AmfaStats>(
        `/tenants/${params.tenantId}/amfa/stats`,
        query,
      );
    },
    enabled: Boolean(params.tenantId),
    retry: (failureCount, error) =>
      !isSettledAllRealmsRefusal(error) && failureCount < 1,
    refetchInterval: (query) =>
      isSettledAllRealmsRefusal(query.state.error) ? false : 30_000,
  });
