import type { DurableObject } from "cloudflare:workers";
import { describe, expect, it, vi } from "vitest";
import worker, { KeeperContainer, type Env } from "./index";

const env: Env = {
  KEEPER: {} as Env["KEEPER"],
  PRIVATE_KEY: "0xtest-key",
  SEPOLIA_RPC_URL: "https://sepolia.rpc.example",
  SEPOLIA_WS_URL: "wss://sepolia.ws.example",
  ADMIN_TOKEN: "test-admin-token",
};

function makeDOState(): DurableObject["ctx"] & { container: { running: boolean } } {
  const kv = new Map<string, unknown>();
  return {
    container: { running: false },
    props: {},
    id: {},
    storage: {
      kv: { get: (key: string) => kv.get(key) },
      get: async (key: string) => kv.get(key),
      put: async (key: string, value: unknown) => {
        kv.set(key, value);
      },
      delete: async (key: string) => {
        kv.delete(key);
      },
      getAlarm: async () => null,
      setAlarm: async (_time: number) => {},
      deleteAlarm: async () => {},
      sync: async () => {},
      sql: { exec: () => [] },
    },
    blockConcurrencyWhile: async (fn: () => Promise<unknown>) => {
      await fn();
    },
    waitWhile: async () => {},
  } as unknown as DurableObject["ctx"] & { container: { running: boolean } };
}

describe("KeeperContainer", () => {
  it("passes the worker secrets to the container and allows outbound internet", () => {
    const container = new KeeperContainer(makeDOState(), env);

    expect(container.envVars).toEqual({
      PRIVATE_KEY: "0xtest-key",
      SEPOLIA_RPC_URL: "https://sepolia.rpc.example",
      SEPOLIA_WS_URL: "wss://sepolia.ws.example",
    });
    // The keeper dials Sepolia (WSS) and Binance (HTTPS) outbound.
    expect(container.enableInternet).toBe(true);
    expect(container.defaultPort).toBe(8080);
  });

  it("does not stop the running container when activity expires", async () => {
    const state = makeDOState();
    const container = new KeeperContainer(state, env);
    // Let the constructor's deferred startup settle while the container is
    // still stopped, as the DO input gate guarantees in production.
    await new Promise((resolve) => setTimeout(resolve, 0));
    const stop = vi.spyOn(container, "stop").mockResolvedValue(undefined);

    // The keeper is always running when the inactivity timer fires.
    state.container.running = true;
    await container.onActivityExpired();

    expect(stop).not.toHaveBeenCalled();
  });
});

describe("admin stop endpoint", () => {
  it("stops the container on POST with the admin token", async () => {
    const container = new KeeperContainer(makeDOState(), env);
    const stop = vi.spyOn(container, "stop").mockResolvedValue(undefined);

    const response = await container.fetch(
      new Request("https://dex-keeper.example/admin/stop", {
        method: "POST",
        headers: { Authorization: "Bearer test-admin-token" },
      }),
    );

    expect(stop).toHaveBeenCalledTimes(1);
    expect(response.status).toBe(200);
    expect(await response.text()).toBe("stopped\n");
  });

  it("rejects the stop without or with a wrong token", async () => {
    for (const token of [null, "wrong-token"]) {
      const container = new KeeperContainer(makeDOState(), env);
      const stop = vi.spyOn(container, "stop").mockResolvedValue(undefined);

      const response = await container.fetch(
        new Request("https://dex-keeper.example/admin/stop", {
          method: "POST",
          headers: token === null ? {} : { Authorization: `Bearer ${token}` },
        }),
      );

      expect(response.status).toBe(401);
      expect(stop).not.toHaveBeenCalled();
    }
  });

  it("rejects non-POST requests to the stop endpoint", async () => {
    const container = new KeeperContainer(makeDOState(), env);

    const response = await container.fetch(
      new Request("https://dex-keeper.example/admin/stop", { method: "GET" }),
    );

    expect(response.status).toBe(405);
  });
});

describe("worker fetch handler", () => {
  it("proxies the request to the single keeper instance unchanged", async () => {
    const upstreamResponse = Response.json({ status: "online" });
    const instance = { fetch: vi.fn().mockResolvedValue(upstreamResponse) };
    const getByName = vi.fn().mockReturnValue(instance);
    const proxyEnv = { ...env, KEEPER: { getByName } } as unknown as Env;

    const request = new Request("https://dex-keeper.example/api/keeper-status");
    const response = await worker.fetch!(request, proxyEnv);

    expect(getByName).toHaveBeenCalledWith("keeper");
    expect(instance.fetch).toHaveBeenCalledWith(request);
    expect(response).toBe(upstreamResponse);
  });
});
