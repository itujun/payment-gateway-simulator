import { describe, expect, it } from "vitest";

import { api as callApi, request } from "@/lib/api-client";
import { ApiError, ErrorCode } from "@/lib/api-error";
import { clearSession, getSession, startSession } from "@/lib/session";
import {
  apiErr,
  bearer,
  gate,
  json,
  setupFakeApi,
  tokenBody,
} from "@/test/fake-api";
import type { Handler } from "@/test/fake-api";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const WALLET = "/api/v1/wallet";

/** Route ber-login yang hanya menerima access token tertentu; token lain → 401 seperti `Auth`. */
function protectedRoute(validToken: string, body: unknown): Handler {
  return (req) =>
    bearer(req) === `Bearer ${validToken}`
      ? json(200, body)
      : apiErr(401, ErrorCode.Unauthorized);
}

describe("request dasar", () => {
  it("menambah prefix /api/v1, Bearer, Accept, lalu mengembalikan body JSON", async () => {
    startSession(tokenBody("valid"));
    api.routes[WALLET] = protectedRoute("valid", { balance: "150000.05" });

    await expect(callApi("/wallet")).resolves.toEqual({ balance: "150000.05" });
    const [call] = api.calls;
    expect(bearer(call!)).toBe("Bearer valid");
    expect(call!.headers.get("Accept")).toBe("application/json");
  });

  it("auth: false tidak mengirim Authorization walau ada sesi", async () => {
    startSession(tokenBody("valid"));
    api.routes["/api/v1/auth/login"] = () => json(200, tokenBody("x"));

    await callApi("/auth/login", { method: "POST", body: {}, auth: false });

    expect(bearer(api.calls[0]!)).toBeNull();
  });

  it("body dikirim sebagai JSON; 204 menghasilkan undefined", async () => {
    api.routes["/api/v1/auth/logout"] = () =>
      new Response(null, { status: 204 });

    const result = await callApi("/auth/logout", {
      method: "POST",
      body: { a: 1 },
      auth: false,
    });

    expect(result).toBeUndefined();
    const [call] = api.calls;
    expect(call!.headers.get("Content-Type")).toBe("application/json");
    await expect(call!.json()).resolves.toEqual({ a: 1 });
  });
});

describe("error", () => {
  it("format error backend → ApiError dengan code, message, dan Retry-After", async () => {
    api.routes["/api/v1/auth/login"] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "6" });

    const err = await callApi("/auth/login", { auth: false }).catch(
      (e: unknown) => e,
    );

    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      status: 429,
      code: ErrorCode.RateLimited,
      message: "pesan RATE_LIMITED",
      retryAfter: 6,
    });
  });

  it("respons bukan format backend (502 dari proxy) tetap jadi ApiError", async () => {
    api.routes["/api/v1/health"] = () =>
      new Response("Bad Gateway", { status: 502 });

    await expect(callApi("/health", { auth: false })).rejects.toMatchObject({
      status: 502,
      code: ErrorCode.UnexpectedResponse,
      retryAfter: null,
    });
  });

  it("jaringan putus → status 0 NETWORK_ERROR", async () => {
    api.routes["/api/v1/health"] = () => {
      throw new TypeError("fetch failed");
    };

    await expect(callApi("/health", { auth: false })).rejects.toMatchObject({
      status: 0,
      code: ErrorCode.NetworkError,
    });
  });

  it("dibatalkan pemanggil → error abort diteruskan apa adanya", async () => {
    const controller = new AbortController();
    api.routes["/api/v1/health"] = () => {
      controller.abort();
      throw new DOMException("aborted", "AbortError");
    };

    const err = await callApi("/health", {
      auth: false,
      signal: controller.signal,
    }).catch((e: unknown) => e);

    expect(err).not.toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ name: "AbortError" });
  });

  it("2xx dengan body bukan JSON → UNEXPECTED_RESPONSE", async () => {
    api.routes["/api/v1/health"] = () => new Response("ok", { status: 200 });

    await expect(callApi("/health", { auth: false })).rejects.toMatchObject({
      code: ErrorCode.UnexpectedResponse,
    });
  });
});

describe("401 dan refresh", () => {
  it("401 → refresh sekali → request diulang dengan token baru", async () => {
    startSession(tokenBody("lama"));
    api.routes[WALLET] = protectedRoute("baru", { balance: "1.00" });
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    await expect(callApi("/wallet")).resolves.toEqual({ balance: "1.00" });
    expect(api.callsTo(REFRESH)).toHaveLength(1);
    expect(api.callsTo(WALLET).map(bearer)).toEqual([
      "Bearer lama",
      "Bearer baru",
    ]);
  });

  it("body dan header ikut terkirim lagi saat diulang (mis. Idempotency-Key)", async () => {
    startSession(tokenBody("lama"));
    api.routes["/api/v1/wallet/transfer"] = protectedRoute("baru", {});
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    await callApi("/wallet/transfer", {
      method: "POST",
      body: { amount: "10.00" },
      headers: { "Idempotency-Key": "k1" },
    });

    const retry = api.callsTo("/api/v1/wallet/transfer")[1]!;
    expect(retry.headers.get("Idempotency-Key")).toBe("k1");
    await expect(retry.json()).resolves.toEqual({ amount: "10.00" });
  });

  it("masih 401 setelah refresh → sesi dihapus, tidak diulang lagi", async () => {
    startSession(tokenBody("lama"));
    api.routes[WALLET] = () => apiErr(401, ErrorCode.Unauthorized);
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    await expect(callApi("/wallet")).rejects.toMatchObject({ status: 401 });
    expect(api.callsTo(WALLET)).toHaveLength(2);
    expect(getSession()).toBeNull();
  });

  it("refresh ditolak → error refresh diteruskan, sesi dihapus", async () => {
    startSession(tokenBody("lama"));
    api.routes[WALLET] = () => apiErr(401, ErrorCode.Unauthorized);
    api.routes[REFRESH] = () => apiErr(401, ErrorCode.InvalidRefreshToken);

    await expect(callApi("/wallet")).rejects.toMatchObject({
      code: ErrorCode.InvalidRefreshToken,
    });
    expect(api.callsTo(WALLET)).toHaveLength(1);
    expect(getSession()).toBeNull();
  });

  it("401 tanpa token (belum login) → langsung dilempar tanpa refresh", async () => {
    api.routes[WALLET] = () => apiErr(401, ErrorCode.Unauthorized);

    await expect(request("/wallet")).rejects.toMatchObject({ status: 401 });
    expect(api.callsTo(REFRESH)).toHaveLength(0);
  });

  it("request lain sudah refresh selama request ini berjalan → pakai token itu, tanpa refresh lagi", async () => {
    startSession(tokenBody("lama"));
    api.routes[WALLET] = (req) => {
      if (bearer(req) === "Bearer lama") {
        // Saat request ini di jalan, request lain selesai refresh.
        startSession(tokenBody("baru"));
        return apiErr(401, ErrorCode.Unauthorized);
      }
      return json(200, { ok: true });
    };

    await expect(callApi("/wallet")).resolves.toEqual({ ok: true });
    expect(api.callsTo(REFRESH)).toHaveLength(0);
    expect(api.callsTo(WALLET).map(bearer)).toEqual([
      "Bearer lama",
      "Bearer baru",
    ]);
  });

  it("sesi dihapus (logout) selama request berjalan → 401 dilempar, sesi tidak dihidupkan lagi", async () => {
    startSession(tokenBody("lama"));
    api.routes[WALLET] = () => {
      clearSession();
      return apiErr(401, ErrorCode.Unauthorized);
    };
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    await expect(callApi("/wallet")).rejects.toMatchObject({ status: 401 });
    expect(api.callsTo(REFRESH)).toHaveLength(0);
    expect(getSession()).toBeNull();
  });

  it("tiga request 401 bersamaan → hanya satu refresh", async () => {
    startSession(tokenBody("lama"));
    const hold = gate();
    api.routes[WALLET] = protectedRoute("baru", { ok: true });
    api.routes[REFRESH] = async () => {
      await hold.opened;
      return json(200, tokenBody("baru"));
    };

    const all = Promise.all([
      callApi("/wallet"),
      callApi("/wallet"),
      callApi("/wallet"),
    ]);
    await new Promise((resolve) => setTimeout(resolve, 20));
    hold.release();

    await expect(all).resolves.toEqual([
      { ok: true },
      { ok: true },
      { ok: true },
    ]);
    expect(api.callsTo(REFRESH)).toHaveLength(1);
  });
});
