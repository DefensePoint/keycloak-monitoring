import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@/test-utils";
import userEvent from "@testing-library/user-event";
import { tenantService } from "@/shared/services";
import type { TenantConnectionTestResult } from "@/shared/types";
import { TenantConnectionTest } from "./TenantConnectionTest";

vi.mock("@/shared/services", () => ({
  tenantService: {
    testConnection: vi.fn(),
  },
}));

const testConnection = vi.mocked(tenantService.testConnection);

const filled = {
  serverUrl: "https://keycloak.example.com",
  adminRealm: "master",
  clientId: "monitoring-service",
  clientSecret: "s3cret",
  disabled: false,
  isEditing: false,
};

async function runTest(result: TenantConnectionTestResult) {
  testConnection.mockResolvedValue(result);
  render(<TenantConnectionTest {...filled} />);
  await userEvent.click(
    screen.getByRole("button", { name: /test connection/i }),
  );
  return screen.findByRole("alert");
}

describe("TenantConnectionTest", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("is disabled until the server URL, client ID and secret are filled", () => {
    const { rerender } = render(
      <TenantConnectionTest {...filled} clientSecret="" />,
    );
    expect(
      screen.getByRole("button", { name: /test connection/i }),
    ).toBeDisabled();

    rerender(<TenantConnectionTest {...filled} serverUrl="" />);
    expect(
      screen.getByRole("button", { name: /test connection/i }),
    ).toBeDisabled();

    rerender(<TenantConnectionTest {...filled} />);
    expect(
      screen.getByRole("button", { name: /test connection/i }),
    ).toBeEnabled();
  });

  it("is disabled for a read-only tenant", () => {
    render(<TenantConnectionTest {...filled} disabled />);

    expect(
      screen.getByRole("button", { name: /test connection/i }),
    ).toBeDisabled();
  });

  it("asks for the secret when editing, since the stored one is never shown", () => {
    render(<TenantConnectionTest {...filled} clientSecret="" isEditing />);

    expect(
      screen.getByText(/enter the client secret to test the connection/i),
    ).toBeInTheDocument();
  });

  it("sends the connection fields, with master as the default admin realm", async () => {
    testConnection.mockResolvedValue({ status: "success", message: "ok" });
    render(<TenantConnectionTest {...filled} adminRealm="" />);

    await userEvent.click(
      screen.getByRole("button", { name: /test connection/i }),
    );

    expect(testConnection).toHaveBeenCalledWith({
      server_url: "https://keycloak.example.com",
      admin_realm: "master",
      client_id: "monitoring-service",
      client_secret: "s3cret",
    });
  });

  it("lists the realms the client can read when it has every role", async () => {
    const alert = await runTest({
      status: "success",
      message: "Connected.",
      access: {
        can_list_realms: true,
        realms: [
          { realm: "demo", missing_roles: [] },
          { realm: "master", missing_roles: [] },
        ],
      },
    });

    expect(alert).toHaveTextContent(/every monitoring role/i);
    expect(alert).toHaveTextContent("demo, master");
  });

  it("names each missing role, its realm and what it stops", async () => {
    const alert = await runTest({
      status: "warning",
      message: "Connected, but the client is missing roles.",
      access: {
        can_list_realms: true,
        realms: [
          { realm: "demo", missing_roles: ["view-events", "view-users"] },
          { realm: "master", missing_roles: [] },
        ],
      },
    });

    expect(alert).toHaveTextContent(/missing roles/i);
    expect(alert).toHaveTextContent(/demo/);
    expect(alert).toHaveTextContent(/view-events: events/i);
    expect(alert).toHaveTextContent(/view-users: user counts/i);
    expect(alert).not.toHaveTextContent(/master:/);
    expect(alert).toHaveTextContent(/realms it can see: demo, master/i);
  });

  it("lists roles that could not be checked", async () => {
    const alert = await runTest({
      status: "warning",
      message: "Connected, but could not check some roles.",
      access: {
        can_list_realms: true,
        realms: [
          {
            realm: "demo",
            missing_roles: [],
            unchecked_roles: ["view-events"],
          },
        ],
      },
    });

    expect(alert).toHaveTextContent(/not checked/i);
    expect(alert).toHaveTextContent(/demo: view-events/);
  });

  it("shows the server's message when the client cannot list any realm", async () => {
    const alert = await runTest({
      status: "warning",
      message:
        "Connected and authenticated with Keycloak, but the client cannot list any realm.",
      access: { can_list_realms: false, realms: [] },
    });

    expect(alert).toHaveTextContent(/cannot list any realm/i);
  });

  it("shows the server's message when the Admin API rejects the token", async () => {
    const alert = await runTest({
      status: "warning",
      message:
        "Connected and authenticated with Keycloak, but the Admin API rejected the client's token (401), so nothing will be monitored. On Red Hat build of Keycloak 26.6.9 and later, add the kc-admin-api client scope to the client.",
      access: { can_list_realms: false, token_rejected: true, realms: [] },
    });

    expect(alert).toHaveTextContent(/rejected the client's token/i);
    expect(alert).toHaveTextContent(/kc-admin-api/);
  });

  it("shows the server's message when authentication fails", async () => {
    const alert = await runTest({
      status: "error",
      message: "Failed to authenticate with Keycloak.",
    });

    expect(alert).toHaveTextContent("Failed to authenticate with Keycloak.");
  });

  it("explains a refused test without echoing the request error", async () => {
    testConnection.mockRejectedValue(
      Object.assign(new Error("HTTP 400"), { status: 400 }),
    );
    render(<TenantConnectionTest {...filled} />);

    await userEvent.click(
      screen.getByRole("button", { name: /test connection/i }),
    );

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/could not connect or sign in/i);
    expect(alert).not.toHaveTextContent("HTTP 400");
  });

  it("clears the result once a connection field changes", async () => {
    testConnection.mockResolvedValue({ status: "success", message: "ok" });
    const { rerender } = render(<TenantConnectionTest {...filled} />);
    await userEvent.click(
      screen.getByRole("button", { name: /test connection/i }),
    );
    await screen.findByRole("alert");

    rerender(<TenantConnectionTest {...filled} clientId="other-client" />);

    await waitFor(() =>
      expect(screen.queryByRole("alert")).not.toBeInTheDocument(),
    );
  });

  it("ignores a result that arrives after a field changed", async () => {
    let resolve: (r: TenantConnectionTestResult) => void = () => {};
    testConnection.mockReturnValue(
      new Promise((r) => {
        resolve = r;
      }),
    );
    const { rerender } = render(<TenantConnectionTest {...filled} />);
    await userEvent.click(
      screen.getByRole("button", { name: /test connection/i }),
    );

    rerender(<TenantConnectionTest {...filled} clientId="other-client" />);
    resolve({ status: "success", message: "ok" });

    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
