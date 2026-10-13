import { Container } from "@cloudflare/containers";
import type { DurableObject } from "cloudflare:workers";

export interface Env {
  KEEPER: DurableObjectNamespace<KeeperContainer>;
  PRIVATE_KEY: string;
  SEPOLIA_RPC_URL: string;
  SEPOLIA_WS_URL: string;
}

export class KeeperContainer extends Container<Env> {
  // The keeper serves its HTTP API on :8080 (EXPOSE in keeper/Dockerfile).
  defaultPort = 8080;
  // Keeper dials Sepolia (WebSocket) and Binance (HTTPS) outbound.
  enableInternet = true;

  constructor(ctx: DurableObject["ctx"], env: Env) {
    super(ctx, env);
    this.envVars = {
      PRIVATE_KEY: env.PRIVATE_KEY,
      SEPOLIA_RPC_URL: env.SEPOLIA_RPC_URL,
      SEPOLIA_WS_URL: env.SEPOLIA_WS_URL,
    };
  }

  // Inbound HTTP resets the inactivity timer, but the keeper's outbound
  // WebSocket loop does not count as activity. Intentionally empty: not
  // calling stop()/destroy() means the container never sleeps.
  override async onActivityExpired(): Promise<void> {}

  override onError(error: unknown): unknown {
    console.error("keeper container error:", error);
    throw error;
  }
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    // Single fixed instance: the keeper must never run twice concurrently.
    return env.KEEPER.getByName("keeper").fetch(request);
  },
} satisfies ExportedHandler<Env>;
