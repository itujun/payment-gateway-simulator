// @vitest-environment jsdom
import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type { CheckoutPayment, CheckoutResult } from "@/lib/payment-api";
import type { Role } from "@/lib/session";
import { apiErr, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import type { Handler } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const ID = "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f";
const INVOICE = `/api/v1/payments/${ID}`;
const PAY = `/api/v1/payments/${ID}/pay`;
const WALLET = "/api/v1/wallet";
const REFRESH = "/api/v1/auth/refresh";

function invoice(over: Partial<CheckoutPayment> = {}): CheckoutPayment {
  return {
    payment_id: ID,
    merchant_name: "TokoKopi",
    amount: "25000.50",
    currency: "IDR",
    description: "Kopi susu 2 gelas",
    status: "pending",
    expires_at: "2026-12-02T03:15:00Z",
    paid_at: null,
    paid_by_me: false,
    ...over,
  };
}

function loggedInAs(role: Role) {
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, role));
}

beforeEach(() => {
  loggedInAs("user");
});

afterEach(() => {
  cleanup();
});

async function open(path = `/pay/${ID}`) {
  const app = renderApp(path);
  await screen.findByRole("heading", { name: "Bayar Invoice" });
  return app;
}

describe("tautan dari merchant", () => {
  it.each([
    ["ID bukan UUID", "/pay/abc"],
    ["ID terlalu panjang", `/pay/${ID}0`],
  ])("%s: pesan tautan rusak tanpa bertanya ke server", async (_, path) => {
    await open(path);
    expect(
      await screen.findByText("Tautan pembayaran tidak valid"),
    ).toBeDefined();
    expect(
      api.calls.filter((r) =>
        new URL(r.url).pathname.startsWith("/api/v1/payments"),
      ),
    ).toHaveLength(0);
  });

  it("/pay tanpa ID → 404", async () => {
    renderApp("/pay");
    expect(
      await screen.findByRole("heading", { name: "Halaman tidak ditemukan" }),
    ).toBeDefined();
  });

  it("invoice tidak ada: pesan tidak ditemukan", async () => {
    api.routes[INVOICE] = () => apiErr(404, ErrorCode.PaymentNotFound);
    await open();
    expect(await screen.findByText("Invoice tidak ditemukan")).toBeDefined();
  });

  it("server gagal: Coba lagi memuat ulang invoice", async () => {
    let fail = true;
    api.routes[INVOICE] = () =>
      fail ? apiErr(500, ErrorCode.InternalError) : json(200, invoice());
    await open();
    expect(await screen.findByText("Invoice gagal dimuat")).toBeDefined();

    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    expect(await screen.findByText("Menunggu pembayaran")).toBeDefined();
  });
});

describe("keadaan invoice", () => {
  it("pending: merchant, keterangan, nominal, dan batas bayar dalam WIB", async () => {
    api.routes[INVOICE] = () => json(200, invoice());
    await open();

    expect(await screen.findByText("Menunggu pembayaran")).toBeDefined();
    expect(screen.getByText("TokoKopi")).toBeDefined();
    expect(screen.getByText("Kopi susu 2 gelas")).toBeDefined();
    expect(screen.getByText("Rp 25.000,50")).toBeDefined();
    expect(screen.getByText("2 Des 2026, 10.15 WIB")).toBeDefined();
    // Invoice yang masih bisa dibayar tidak diberi jalan pintas keluar.
    expect(
      screen.queryByRole("link", { name: "Kembali ke dashboard" }),
    ).toBeNull();
  });

  it("tanpa keterangan: baris Keterangan tidak tampil", async () => {
    api.routes[INVOICE] = () => json(200, invoice({ description: null }));
    await open();
    await screen.findByText("Menunggu pembayaran");
    expect(screen.queryByText("Keterangan")).toBeNull();
  });

  it.each([
    ["expired", false, "Masa bayar habis"],
    ["paid", true, "Sudah kamu bayar"],
    ["paid", false, "Invoice sudah dibayar"],
    ["refunded", true, "Dana sudah dikembalikan"],
    ["refunded", false, "Invoice sudah ditutup"],
  ] as const)(
    "%s (dibayar saya: %s): %s, tanpa batas bayar",
    async (status, paidByMe, title) => {
      const paidAt = status === "expired" ? null : "2026-12-01T03:20:00Z";
      api.routes[INVOICE] = () =>
        json(200, invoice({ status, paid_by_me: paidByMe, paid_at: paidAt }));
      await open();

      expect(await screen.findByText(title)).toBeDefined();
      expect(screen.queryByText("Bayar sebelum")).toBeNull();
      expect(screen.queryByRole("button", { name: /^Bayar/ })).toBeNull();
      // Waktu bayar hanya untuk pembayarnya sendiri.
      expect(screen.queryByText("Dibayar") !== null).toBe(paidByMe);
      expect(
        screen.getByRole("link", { name: "Kembali ke dashboard" }),
      ).toBeDefined();
    },
  );
});

describe("akses", () => {
  it("belum login: diminta login lalu kembali ke invoice yang sama", async () => {
    api.routes[REFRESH] = () => apiErr(401, ErrorCode.InvalidRefreshToken);
    api.routes["/api/v1/auth/login"] = () => json(200, tokenBody("tok"));
    api.routes[INVOICE] = () => json(200, invoice());
    const { router } = renderApp(`/pay/${ID}`);

    fireEvent.change(await screen.findByLabelText("Email"), {
      target: { value: "budi@example.com" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "rahasia123" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Masuk" }));

    expect(await screen.findByText("Menunggu pembayaran")).toBeDefined();
    expect(router.state.location.pathname).toBe(`/pay/${ID}`);
  });

  it("login sebagai merchant: Akses ditolak tanpa bertanya ke server", async () => {
    loggedInAs("merchant");
    renderApp(`/pay/${ID}`);
    expect(
      await screen.findByRole("heading", { name: "Akses ditolak" }),
    ).toBeDefined();
    expect(api.callsTo(INVOICE)).toHaveLength(0);
  });
});

describe("bayar", () => {
  const receipt: CheckoutResult = {
    payment_id: ID,
    status: "paid",
    amount: "25000.50",
    currency: "IDR",
    paid_at: "2026-12-01T03:20:00Z",
    reference_id: "0196b3f2-0000-5000-8000-000000000009",
    wallet_id: "0196b3f2-0000-7000-8000-000000000002",
    balance_after: "74999.50",
  };

  /** Server menjawab `answers` berurutan untuk POST bayar; jawaban terakhir diulang. */
  function payAnswers(...answers: Handler[]) {
    api.routes[PAY] = (req) => {
      const n = api.callsTo(PAY).length;
      return answers[Math.min(n, answers.length) - 1](req);
    };
  }
  const keys = () =>
    api.callsTo(PAY).map((r) => r.headers.get("Idempotency-Key"));

  beforeEach(() => {
    api.routes[INVOICE] = () => json(200, invoice());
    api.routes[WALLET] = () =>
      json(200, {
        id: receipt.wallet_id,
        balance: "100000.00",
        currency: "IDR",
      });
  });

  async function clickPay() {
    fireEvent.click(await screen.findByRole("button", { name: /^Bayar/ }));
  }

  it("berhasil: POST tanpa body ber-Idempotency-Key, struk, saldo dan invoice dibaca ulang", async () => {
    payAnswers(() => json(201, receipt));
    await open();
    expect(await screen.findByText("Rp 100.000")).toBeDefined();

    await clickPay();

    expect(await screen.findByText("Pembayaran berhasil")).toBeDefined();
    expect(screen.getByText("Rp 74.999,50")).toBeDefined();
    expect(screen.getByText(receipt.reference_id)).toBeDefined();
    expect(
      screen.getByText(/merchant sudah menerima pembayaranmu/),
    ).toBeDefined();
    const [call] = api.callsTo(PAY);
    expect(call!.method).toBe("POST");
    expect(call!.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
    expect(call!.headers.get("Content-Type")).toBeNull();
    await expect(call!.text()).resolves.toBe("");
    // Saldo dan status invoice tidak dihitung di browser: keduanya diminta ulang.
    await vi.waitFor(() => {
      expect(api.callsTo(WALLET)).toHaveLength(2);
      expect(api.callsTo(INVOICE)).toHaveLength(2);
    });
  });

  it("jawaban diputar ulang: struk memberi tahu saldo tidak dipotong dua kali", async () => {
    payAnswers(() => json(201, receipt, { "Idempotent-Replayed": "true" }));
    await open();
    await clickPay();
    expect(
      await screen.findByText(/saldo tidak dipotong dua kali/),
    ).toBeDefined();
  });

  it("hasil belum pasti (503): aman dibayar ulang dengan key yang sama", async () => {
    payAnswers(
      () => apiErr(503, ErrorCode.ServiceUnavailable),
      () => json(201, receipt),
    );
    await open();
    await clickPay();

    expect(await screen.findByText("pesan SERVICE_UNAVAILABLE")).toBeDefined();
    expect(screen.getByText(/Aman dibayar ulang/)).toBeDefined();

    await clickPay();
    expect(await screen.findByText("Pembayaran berhasil")).toBeDefined();
    const [first, second] = keys();
    expect(second).toBe(first);
  });

  it("saldo kurang: pesan + tautan top-up, saldo dibaca ulang, bayar berikutnya memakai key baru", async () => {
    payAnswers(
      () => apiErr(422, ErrorCode.InsufficientBalance),
      () => json(201, receipt),
    );
    await open();
    await clickPay();

    expect(await screen.findByText("pesan INSUFFICIENT_BALANCE")).toBeDefined();
    expect(
      screen.getByRole("link", { name: "Top-up saldo" }).getAttribute("href"),
    ).toBe("/user/topup");
    expect(screen.queryByText(/Aman dibayar ulang/)).toBeNull();
    await vi.waitFor(() => {
      expect(api.callsTo(WALLET)).toHaveLength(2);
    });

    await clickPay();
    await screen.findByText("Pembayaran berhasil");
    const [first, second] = keys();
    expect(second).not.toBe(first);
  });

  it.each([
    [
      ErrorCode.PaymentExpired,
      422,
      invoice({ status: "expired" }),
      "Masa bayar habis",
    ],
    [
      ErrorCode.PaymentAlreadyPaid,
      409,
      invoice({ status: "paid", paid_at: "2026-12-01T03:20:00Z" }),
      "Invoice sudah dibayar",
    ],
  ] as const)(
    "%s: invoice dimuat ulang dan tampil keadaan barunya tanpa tombol bayar",
    async (code, status, changed, title) => {
      payAnswers(() => {
        api.routes[INVOICE] = () => json(200, changed);
        return apiErr(status, code);
      });
      await open();
      await clickPay();

      expect(await screen.findByText(title)).toBeDefined();
      expect(screen.queryByRole("button", { name: /^Bayar/ })).toBeNull();
    },
  );

  it("akun lain menolak (403): pesan server, tidak ada catatan aman dibayar ulang", async () => {
    payAnswers(() => apiErr(403, ErrorCode.AccountDisabled));
    await open();
    await clickPay();
    expect(await screen.findByText("pesan ACCOUNT_DISABLED")).toBeDefined();
    expect(screen.queryByText(/Aman dibayar ulang/)).toBeNull();
  });

  it("terlalu sering (429): tombol bayar ditahan selama Retry-After", async () => {
    payAnswers(() =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "30" }),
    );
    await open();
    await clickPay();

    expect(await screen.findByText("Coba lagi dalam 30 detik.")).toBeDefined();
    expect(
      screen.getByRole("button", { name: /^Bayar/ }).hasAttribute("disabled"),
    ).toBe(true);
  });
});
