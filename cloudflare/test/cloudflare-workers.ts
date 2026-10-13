// Test-only stub of the "cloudflare:workers" runtime module, which Node
// cannot resolve. Provides the minimal base-class surface that
// @cloudflare/containers' Container class relies on outside workerd.
export class WorkerEntrypoint<Env = unknown, Props = unknown> {
  constructor(
    readonly ctx: unknown,
    readonly env: Env,
  ) {}
}

export class DurableObject<Env = unknown, Props = unknown> extends WorkerEntrypoint<Env, Props> {}
