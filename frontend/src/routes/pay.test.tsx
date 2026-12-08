// @vitest-environment jsdom
import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type { CheckoutPayment } from "@/lib/payment-api";
import type { Role } from "@/lib/session";
import { apiErr, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const ID = "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f";
const INVOICE = `/api/v1/payments/${ID}`;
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
