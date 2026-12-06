import { afterEach, beforeEach, vi } from "vitest";

import { clearSession } from "@/lib/session";
import type { Role, TokenResponse } from "@/lib/session";

/** Penjawab satu path. Boleh async (untuk menahan jawaban) dan boleh melempar (jaringan putus). */
export type Handler = (req: Request) => Response | Promise<Response>;

export function json(
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

/** Respons error dengan format backend: `{ error: { code, message } }`. */
export function apiErr(
  status: number,
  code: string,
  headers: Record<string, string> = {},
): Response {
  return json(status, { error: { code, message: `pesan ${code}` } }, headers);
}

const emails: Record<Role, string> = {
  user: "budi@example.com",
  merchant: "toko@example.com",
  admin: "admin@paywaysim.id",
};

export function tokenBody(
  accessToken: string,
  expiresIn = 900,
  role: Role = "user",
): TokenResponse {
  return {
    access_token: accessToken,
    token_type: "Bearer",
    expires_in: expiresIn,
    user: {
      id: "0193b8a0-0000-7000-8000-000000000001",
      email: emails[role],
      role,
      created_at: "2026-12-01T00:00:00Z",
    },
  };
}

export function bearer(req: Request): string | null {
  return req.headers.get("Authorization");
}

/**
 * Mengganti `fetch` global dengan backend palsu untuk satu file test. `routes` memetakan
 * pathname ke penjawab; path tanpa penjawab dijawab 404. Semua request dicatat di `calls`.
 * Sesi dikosongkan setelah setiap test supaya tidak bocor ke test berikutnya.
 */
export function setupFakeApi() {
  const api = {
    routes: {} as Record<string, Handler>,
    calls: [] as Request[],
    callsTo(pathname: string): Request[] {
      return api.calls.filter((r) => new URL(r.url).pathname === pathname);
    },
  };

  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      async (input: string, init?: RequestInit): Promise<Response> => {
        const req = new Request(new URL(input, "http://localhost"), init);
        api.calls.push(req);
        const handler = api.routes[new URL(req.url).pathname];
        return handler ? handler(req) : apiErr(404, "NOT_FOUND");
      },
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    clearSession();
    api.routes = {};
    api.calls = [];
  });

  return api;
}

/** Promise yang baru selesai saat `release` dipanggil: untuk menahan jawaban server. */
export function gate() {
  let release!: () => void;
  const opened = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { opened, release };
}
