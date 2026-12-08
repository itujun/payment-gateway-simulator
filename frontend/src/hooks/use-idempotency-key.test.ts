// @vitest-environment jsdom
import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { isFinalOutcome, useIdempotencyKey } from "@/hooks/use-idempotency-key";
import { ApiError, ErrorCode } from "@/lib/api-error";

const err = (status: number, code: string) => new ApiError(status, code, "x");

describe("isFinalOutcome", () => {
  it.each([
    [err(400, ErrorCode.ValidationError), true],
    [err(403, ErrorCode.AccountDisabled), true],
    [err(404, ErrorCode.NotFound), true],
    [err(422, ErrorCode.BalanceLimitExceeded), true],
    // Belum pasti: key dipertahankan supaya retry tidak memproses dua kali.
    [err(409, ErrorCode.IdempotencyInProgress), false],
    [err(429, ErrorCode.RateLimited), false],
    [err(500, ErrorCode.InternalError), false],
    [err(503, ErrorCode.ServiceUnavailable), false],
    [err(0, ErrorCode.NetworkError), false],
    [new Error("bukan ApiError"), false],
  ])("%s → %s", (e, want) => {
    expect(isFinalOutcome(e)).toBe(want);
  });
});

describe("useIdempotencyKey", () => {
  const setup = () => renderHook(() => useIdempotencyKey()).result.current;

  it("isi sama → key sama; isi berubah → key baru", () => {
    const k = setup();
    const first = k.keyFor({ amount: "50000" });
    expect(first).toMatch(/^[0-9a-f-]{36}$/);
    expect(k.keyFor({ amount: "50000" })).toBe(first);
    expect(k.keyFor({ amount: "75000" })).not.toBe(first);
  });

  it("reset setelah sukses: isi sama tetap mendapat key baru (niat baru)", () => {
    const k = setup();
    const first = k.keyFor({ amount: "50000" });
    k.reset();
    expect(k.keyFor({ amount: "50000" })).not.toBe(first);
  });

  it("settle: hasil pasti membuang key, hasil belum pasti mempertahankannya", () => {
    const k = setup();
    const first = k.keyFor({ amount: "50000" });
    k.settle(err(503, ErrorCode.ServiceUnavailable));
    expect(k.keyFor({ amount: "50000" })).toBe(first);
    k.settle(err(422, ErrorCode.BalanceLimitExceeded));
    expect(k.keyFor({ amount: "50000" })).not.toBe(first);
  });
});
