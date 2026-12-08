import { afterEach, describe, expect, it } from "vitest";

import { ApiError } from "@/lib/api-error";
import {
  bindSessionToCache,
  createQueryClient,
  isTransientError,
} from "@/lib/query-client";
import { clearSession, startSession } from "@/lib/session";
import { tokenBody } from "@/test/fake-api";

afterEach(() => {
  clearSession();
});

const err = (status: number, retryAfter: number | null = null) =>
  new ApiError(status, "X", "pesan", retryAfter);

describe("isTransientError", () => {
  it.each([0, 429, 502, 503])("%i: sementara", (status) => {
    expect(isTransientError(err(status))).toBe(true);
  });

  it.each([400, 401, 403, 404, 422, 500])("%i: tidak diulang", (status) => {
    expect(isTransientError(err(status))).toBe(false);
  });

  it("error biasa (bukan ApiError): tidak diulang", () => {
    expect(isTransientError(new Error("x"))).toBe(false);
  });
});

describe("createQueryClient", () => {
  const { queries, mutations } = createQueryClient().getDefaultOptions();
  const retry = queries?.retry as (n: number, e: unknown) => boolean;
  const delay = queries?.retryDelay as (n: number, e: unknown) => number;

  it("gagal sementara diulang paling banyak dua kali", () => {
    expect(retry(0, err(503))).toBe(true);
    expect(retry(1, err(503))).toBe(true);
    expect(retry(2, err(503))).toBe(false);
  });

  it("4xx tetap tidak diulang", () => {
    expect(retry(0, err(403))).toBe(false);
  });

  it("Retry-After lebih dari 10 detik tidak ditunggu diam-diam", () => {
    expect(retry(0, err(429, 10))).toBe(true);
    expect(retry(0, err(429, 11))).toBe(false);
  });

  it("jeda mengikuti Retry-After, selain itu 2, 4, lalu maks. 8 detik", () => {
    expect(delay(0, err(429, 3))).toBe(3000);
    expect(delay(0, err(503))).toBe(2000);
    expect(delay(1, err(503))).toBe(4000);
    expect(delay(5, err(503))).toBe(8000);
  });

  it("mutasi tidak pernah diulang otomatis", () => {
    expect(mutations?.retry).toBe(false);
  });
});

describe("bindSessionToCache", () => {
  function setup() {
    const client = createQueryClient();
    const stop = bindSessionToCache(client);
    client.setQueryData(["wallet", "balance"], { balance: "100.00" });
    const cached = () => client.getQueryData(["wallet", "balance"]);
    return { stop, cached };
  }

  const userA = tokenBody("tok-a");
  const userB = {
    ...tokenBody("tok-b"),
    user: { ...userA.user, id: "0193b8a0-0000-7000-8000-0000000000bb" },
  };

  it("refresh token user yang sama: cache tetap", () => {
    startSession(userA);
    const { stop, cached } = setup();
    startSession(tokenBody("tok-a-2"));
    expect(cached()).toBeDefined();
    stop();
  });

  it("sesi berakhir (logout): cache dibuang", () => {
    startSession(userA);
    const { stop, cached } = setup();
    clearSession();
    expect(cached()).toBeUndefined();
    stop();
  });

  it("berganti user tanpa logout dulu: cache dibuang", () => {
    startSession(userA);
    const { stop, cached } = setup();
    startSession(userB);
    expect(cached()).toBeUndefined();
    stop();
  });

  it("setelah berhenti, perubahan sesi tidak menyentuh cache lagi", () => {
    startSession(userA);
    const { stop, cached } = setup();
    stop();
    clearSession();
    expect(cached()).toBeDefined();
  });
});
