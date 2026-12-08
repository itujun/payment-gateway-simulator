// @vitest-environment jsdom
import { QueryClient } from "@tanstack/react-query";
import { act, cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { walletKeys } from "@/lib/wallet-api";
import type { TopupStatus } from "@/lib/wallet-api";
import { POLL_INTERVAL_MS, POLL_WINDOW_MS } from "@/routes/user/topup-finish";
import { apiErr, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const ID = "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f";
const STATUS = `/api/v1/wallet/topups/${ID}`;
const FINISH = `/user/topups/finish?order_id=${ID}`;

function topup(
  status: TopupStatus["status"],
  paidAt: string | null = null,
): TopupStatus {
  return {
    topup_id: ID,
    order_id: ID,
    amount: "50000.00",
    currency: "IDR",
    status,
    expires_at: "2026-12-01T04:15:00Z",
    paid_at: paidAt,
    created_at: "2026-12-01T03:15:00Z",
  };
}

/** Server menjawab `answers` berurutan; jawaban terakhir diulang. */
function serve(...answers: (() => Response)[]) {
  api.routes[STATUS] = () => {
    const n = api.callsTo(STATUS).length;
    return answers[Math.min(n, answers.length) - 1]();
  };
}
const ok = (t: TopupStatus) => () => json(200, t);
const checks = () => api.callsTo(STATUS).length;

/** Memajukan jam palsu dan menunggu fetch/render yang dipicunya. */
async function wait(ms: number) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
}

// Dipasang sebelum render: data pertama bisa tiba sebelum heading ditemukan.
const invalidate = vi.spyOn(QueryClient.prototype, "invalidateQueries");

beforeEach(() => {
  invalidate.mockClear();
  // shouldAdvanceTime: jam palsu tetap ikut berjalan, jadi `findBy` dan lazy import tetap jalan.
  vi.useFakeTimers({ shouldAdvanceTime: true });
  api.routes["/api/v1/auth/refresh"] = () => json(200, tokenBody("tok"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

async function open(path = FINISH) {
  const app = renderApp(path);
  await screen.findByRole("heading", { name: "Status Top-up" });
  return app;
}

describe("tautan dari Midtrans", () => {
  it.each([
    ["tanpa order_id", "/user/topups/finish"],
    ["order_id bukan UUID", "/user/topups/finish?order_id=abc"],
    ["order_id kosong", "/user/topups/finish?order_id="],
  ])("%s: pesan tautan rusak tanpa bertanya ke server", async (_, path) => {
    await open(path);
    expect(
      await screen.findByText("Tautan status tidak lengkap"),
    ).toBeDefined();
    expect(
      screen.getByRole("link", { name: "Ke halaman top-up" }),
    ).toBeDefined();
    expect(checks()).toBe(0);
  });

  it("status dari server, bukan dari transaction_status di URL", async () => {
    serve(ok(topup("pending")));
    await open(`${FINISH}&status_code=200&transaction_status=settlement`);
    expect(await screen.findByText("Menunggu pembayaran")).toBeDefined();
    expect(screen.queryByText("Top-up berhasil")).toBeNull();
  });

  it("order_id dipakai apa adanya sebagai ID top-up", async () => {
    serve(ok(topup("pending")));
    await open();
    await screen.findByText("Menunggu pembayaran");
    expect(new URL(api.callsTo(STATUS)[0].url).pathname).toBe(STATUS);
  });
});

describe("polling", () => {
  it("pending → paid: berhenti memeriksa dan saldo dibaca ulang", async () => {
    serve(
      ok(topup("pending")),
      ok(topup("pending")),
      ok(topup("paid", "2026-12-01T03:20:00Z")),
    );
    await open();
    await screen.findByText("Menunggu pembayaran");
    expect(
      screen.getByText("Status diperiksa otomatis setiap 3 detik."),
    ).toBeDefined();
    expect(screen.getByText("Bayar sebelum")).toBeDefined();

    await wait(POLL_INTERVAL_MS);
    expect(checks()).toBe(2);
    expect(invalidate).not.toHaveBeenCalled();

    await wait(POLL_INTERVAL_MS);
    expect(await screen.findByText("Top-up berhasil")).toBeDefined();
    expect(screen.getByText("Dibayar")).toBeDefined();
    expect(screen.getByText("1 Des 2026, 10.20 WIB")).toBeDefined();
    expect(screen.queryByText("Bayar sebelum")).toBeNull();
    expect(invalidate).toHaveBeenCalledWith({ queryKey: walletKeys.all });

    await wait(POLL_INTERVAL_MS * 5);
    expect(checks()).toBe(3);
  });

  it.each([
    ["expired", "Masa bayar habis"],
    ["failed", "Top-up gagal"],
  ] as const)(
    "%s sudah final: tidak diperiksa lagi, saldo tidak dibaca ulang",
    async (status, title) => {
      serve(ok(topup(status)));
      await open();
      expect(await screen.findByText(title)).toBeDefined();
      expect(screen.getByRole("link", { name: "Top-up lagi" })).toBeDefined();

      await wait(POLL_INTERVAL_MS * 3);
      expect(checks()).toBe(1);
      expect(invalidate).not.toHaveBeenCalled();
    },
  );

  it("berhenti setelah 2 menit; Cek lagi membuka jendela baru", async () => {
    serve(ok(topup("pending")));
    await open();
    await screen.findByText("Menunggu pembayaran");

    await wait(POLL_WINDOW_MS);
    const stopped = checks();
    // Satu pemeriksaan per 3 detik selama 2 menit (+1 saat halaman dibuka).
    expect(stopped).toBe(POLL_WINDOW_MS / POLL_INTERVAL_MS + 1);
    expect(
      await screen.findByText(/Pemeriksaan otomatis berhenti/),
    ).toBeDefined();

    await wait(POLL_INTERVAL_MS * 5);
    expect(checks()).toBe(stopped);

    fireEvent.click(screen.getByRole("button", { name: "Cek lagi" }));
    await wait(0);
    expect(checks()).toBe(stopped + 1);
    expect(
      await screen.findByText("Status diperiksa otomatis setiap 3 detik."),
    ).toBeDefined();

    await wait(POLL_INTERVAL_MS);
    expect(checks()).toBe(stopped + 2);
  });

  it("pemeriksaan gagal di tengah: status lama tetap tampil, polling lanjut", async () => {
    serve(
      ok(topup("pending")),
      () => apiErr(503, ErrorCode.ServiceUnavailable),
      ok(topup("paid", "2026-12-01T03:20:00Z")),
    );
    await open();
    await screen.findByText("Menunggu pembayaran");

    await wait(POLL_INTERVAL_MS);
    expect(await screen.findByText(/Pemeriksaan terakhir gagal/)).toBeDefined();
    expect(screen.getByText("Menunggu pembayaran")).toBeDefined();

    await wait(POLL_INTERVAL_MS);
    expect(await screen.findByText("Top-up berhasil")).toBeDefined();
  });
});

describe("gagal dimuat", () => {
  it.each([ErrorCode.TopupNotFound, ErrorCode.NotFound])(
    "404 %s: top-up tidak ditemukan, tanpa polling",
    async (code) => {
      serve(() => apiErr(404, code));
      await open();
      expect(await screen.findByText("Top-up tidak ditemukan")).toBeDefined();
      await wait(POLL_INTERVAL_MS * 3);
      expect(checks()).toBe(1);
    },
  );

  it("500: pesan server + coba lagi", async () => {
    serve(() => apiErr(500, ErrorCode.InternalError), ok(topup("pending")));
    await open();
    expect(await screen.findByText("Status top-up gagal dimuat")).toBeDefined();
    expect(screen.getByText(`pesan ${ErrorCode.InternalError}`)).toBeDefined();

    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    expect(await screen.findByText("Menunggu pembayaran")).toBeDefined();
  });
});
