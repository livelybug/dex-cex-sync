import { Container } from "@cloudflare/containers";
import type { DurableObject } from "cloudflare:workers";

export interface Env {
  KEEPER: DurableObjectNamespace<KeeperContainer>;
  PRIVATE_KEY: string;
  SEPOLIA_RPC_URL: string;
  SEPOLIA_WS_URL: string;
  ADMIN_TOKEN: string;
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

  // Ops endpoint for deploy/cloudflare-keeper.sh: stop the running instance
  // without deleting the container application, so a later request restarts
  // it without an image rebuild. Authenticated by the ADMIN_TOKEN secret.
  override async fetch(request: Request): Promise<Response> {
    if (new URL(request.url).pathname === "/admin/stop") {
      if (request.method !== "POST") {
        return new Response("method not allowed\n", { status: 405 });
      }
      if (!this.env.ADMIN_TOKEN) {
        return new Response("admin disabled: ADMIN_TOKEN secret not set\n", { status: 501 });
      }
      if (request.headers.get("Authorization") !== `Bearer ${this.env.ADMIN_TOKEN}`) {
        return new Response("unauthorized\n", { status: 401 });
      }
      await this.stop();
      return new Response("stopped\n");
    }
    return super.fetch(request);
  }
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    // Single fixed instance: the keeper must never run twice concurrently.
    return env.KEEPER.getByName("keeper").fetch(request);
  },
} satisfies ExportedHandler<Env>;
