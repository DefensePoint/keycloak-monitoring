import React, { useEffect, useRef, useState } from "react";
import { Alert, Box, Button, Typography } from "@mui/material";
import { tenantService } from "@/shared/services";
import type { RealmAccess, TenantConnectionTestResult } from "@/shared/types";

// What each monitoring role brings, to say what stops without it.
const ROLE_EFFECTS: Record<string, string> = {
  "view-realm": "realm settings, session counts and AMFA detection",
  "view-users": "user counts, the Users panel and user details",
  "view-clients": "client counts, the Clients panel and the client checks",
  "view-events": "events, login counts and event alerts",
  "view-identity-providers": "the identity provider metadata and secret checks",
};

interface TenantConnectionTestProps {
  serverUrl: string;
  adminRealm: string;
  clientId: string;
  clientSecret: string;
  // A read-only tenant cannot be tested from the form.
  disabled: boolean;
  // On edit the stored secret is never shown, so it must be entered again.
  isEditing: boolean;
}

type TestState =
  | { kind: "idle" }
  | { kind: "testing" }
  | { kind: "done"; result: TenantConnectionTestResult }
  | { kind: "failed" };

/**
 * Tests the tenant's connection fields against Keycloak before they are
 * saved: it signs in with the client, then lists, per realm, the monitoring
 * roles the client lacks. A client that only gets a token monitors nothing,
 * so a missing role is shown here rather than as an empty page later.
 */
export const TenantConnectionTest: React.FC<TenantConnectionTestProps> = ({
  serverUrl,
  adminRealm,
  clientId,
  clientSecret,
  disabled,
  isEditing,
}) => {
  const [state, setState] = useState<TestState>({ kind: "idle" });
  // Counts changes of the fields, so a reply to an earlier set is dropped.
  const generation = useRef(0);

  const fieldsKey = JSON.stringify([
    serverUrl,
    adminRealm,
    clientId,
    clientSecret,
  ]);
  useEffect(() => {
    generation.current += 1;
    setState({ kind: "idle" });
  }, [fieldsKey]);

  const complete =
    serverUrl.trim() !== "" &&
    clientId.trim() !== "" &&
    clientSecret.trim() !== "";

  const runTest = async () => {
    const mine = generation.current;
    setState({ kind: "testing" });
    try {
      const result = await tenantService.testConnection({
        server_url: serverUrl.trim(),
        admin_realm: adminRealm.trim() || "master",
        client_id: clientId.trim(),
        client_secret: clientSecret,
      });
      if (mine === generation.current) {
        setState({ kind: "done", result });
      }
    } catch {
      if (mine === generation.current) {
        setState({ kind: "failed" });
      }
    }
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
        <Button
          variant="outlined"
          size="small"
          onClick={runTest}
          disabled={disabled || !complete || state.kind === "testing"}
        >
          {state.kind === "testing" ? "Testing..." : "Test connection"}
        </Button>
        {!disabled && isEditing && clientSecret.trim() === "" && (
          <Typography variant="caption" color="text.secondary">
            Enter the client secret to test the connection.
          </Typography>
        )}
      </Box>
      {state.kind === "failed" && (
        <Alert severity="error">
          Could not connect or sign in to Keycloak. Check the server URL, admin
          realm, client ID and secret.
        </Alert>
      )}
      {state.kind === "done" && <TestResult result={state.result} />}
    </Box>
  );
};

const TestResult: React.FC<{ result: TenantConnectionTestResult }> = ({
  result,
}) => {
  const access = result.access;
  if (!access || !access.can_list_realms || access.realms.length === 0) {
    const severity =
      result.status === "success"
        ? "success"
        : result.status === "warning"
          ? "warning"
          : "error";
    return <Alert severity={severity}>{result.message}</Alert>;
  }

  const names = access.realms.map((r) => r.realm).join(", ");
  const missing = access.realms.filter((r) => r.missing_roles.length > 0);
  const unchecked = access.realms.filter(
    (r) => (r.unchecked_roles ?? []).length > 0,
  );

  if (missing.length === 0 && unchecked.length === 0) {
    return (
      <Alert severity="success">
        Connected. The client has every monitoring role in the realms it can
        see: {names}.
      </Alert>
    );
  }

  return (
    <Alert severity="warning">
      {missing.length > 0 && (
        <>
          <Typography variant="body2" sx={{ fontWeight: 600 }}>
            Connected, but the client is missing roles. Until they are granted,
            these are not collected:
          </Typography>
          {missing.map((realm) => (
            <MissingRoles key={realm.realm} realm={realm} />
          ))}
        </>
      )}
      {unchecked.length > 0 && (
        <Typography variant="body2" sx={{ mt: missing.length > 0 ? 1 : 0 }}>
          Not checked, because Keycloak did not answer:{" "}
          {unchecked
            .map((r) => `${r.realm}: ${(r.unchecked_roles ?? []).join(", ")}`)
            .join("; ")}
          .
        </Typography>
      )}
      <Typography variant="body2" sx={{ mt: 1 }}>
        Keycloak lists only the realms where the client holds a role. Realms it
        can see: {names}.
      </Typography>
    </Alert>
  );
};

const MissingRoles: React.FC<{ realm: RealmAccess }> = ({ realm }) => (
  <Box sx={{ mt: 0.5 }}>
    <Typography variant="body2" sx={{ fontWeight: 600 }}>
      {realm.realm}
    </Typography>
    <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
      {realm.missing_roles.map((role) => (
        <Typography component="li" variant="body2" key={role}>
          {role}: {ROLE_EFFECTS[role] ?? "part of the monitoring"}
        </Typography>
      ))}
    </Box>
  </Box>
);
