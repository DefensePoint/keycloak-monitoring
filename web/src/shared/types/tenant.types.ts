// TenantAmfa holds a tenant's AMFA integration settings. Only the API endpoint
// is carried: reading AMFA over HTTP needs no database credentials.
export interface TenantAmfa {
  enabled: boolean;
  api_base_url: string;
  events_lookback_days?: number;
  api_timeout_seconds?: number;
}

// Tenant represents a Keycloak instance being monitored
export interface Tenant {
  id: number;
  tenant_id: string;
  name: string;
  description?: string;
  server_url: string;
  admin_realm: string;
  // Note: client_secret is never sent from the backend
  client_id?: string;
  configuration?: string;
  default_realm?: string;
  enabled: boolean;
  last_health_check: string;
  health_status: string;
  health_message?: string;
  last_error?: string;
  last_error_at?: string;
  is_default: boolean;
  // Managed via config.yaml + restart; treat as read-only in the UI.
  is_config_defined: boolean;
  tags?: string[];
  owner?: string;
  infinispan_enabled?: boolean;
  amfa?: TenantAmfa;
  // The Keycloak version an operator entered, used by the update check only
  // while Keycloak does not report its own, and when it was set.
  keycloak_version?: string;
  keycloak_version_set_at?: string;
  created_at: string;
  updated_at: string;
}

// TenantCreate represents the payload for creating a new tenant
export interface TenantCreate {
  tenant_id: string;
  name: string;
  description?: string;
  server_url: string;
  admin_realm: string;
  client_id: string;
  client_secret: string;
  configuration?: string;
  default_realm?: string;
  enabled: boolean;
  is_default?: boolean;
  tags?: string[];
  owner?: string;
  amfa?: TenantAmfa;
  keycloak_version?: string;
}

// TenantUpdate represents the payload for updating a tenant
// All fields are optional to support partial updates
export interface TenantUpdate {
  name?: string;
  description?: string;
  server_url?: string;
  admin_realm?: string;
  client_id?: string;
  client_secret?: string;
  configuration?: string;
  default_realm?: string;
  enabled?: boolean;
  is_default?: boolean;
  tags?: string[];
  owner?: string;
  amfa?: TenantAmfa;
  // An empty string removes an entered version.
  keycloak_version?: string;
}

// TenantsResponse represents the API response for listing tenants
export interface TenantsResponse {
  tenants: Tenant[];
  count: number;
}

// TenantHealth represents the health status of a tenant
export interface TenantHealth {
  tenant_id: string;
  health_status: string;
  health_message?: string;
  last_health_check: string;
  last_error?: string;
  last_error_at?: string;
}

// TenantConnectionTest is the body of a connection test: the connection
// fields of a tenant, before or without saving it.
export interface TenantConnectionTest {
  server_url: string;
  admin_realm: string;
  client_id: string;
  client_secret: string;
}

// RealmAccess is what the tested client can read in one realm: the
// monitoring roles Keycloak refused it, and those it could not check.
export interface RealmAccess {
  realm: string;
  missing_roles: string[];
  unchecked_roles?: string[];
}

// TenantAccessReport lists the realms Keycloak shows the tested client. A
// realm where the client holds no role is not listed.
export interface TenantAccessReport {
  can_list_realms: boolean;
  // Keycloak issued the token but its Admin API answered 401, as Red Hat
  // build of Keycloak 26.6.9 and later do without the kc-admin-api scope.
  token_rejected?: boolean;
  realms: RealmAccess[];
}

// TenantConnectionTestResult is the answer to a connection test. access is
// set once the client has authenticated and its roles were checked.
export interface TenantConnectionTestResult {
  status: "success" | "warning" | "error";
  message: string;
  access?: TenantAccessReport;
}
