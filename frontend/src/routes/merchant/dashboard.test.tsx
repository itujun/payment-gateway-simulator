// @vitest-environment jsdom
import { focusManager } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type { MerchantPayment } from "@/lib/merchant-api";
import { merchantKeys } from "@/lib/merchant-api";
import { apiErr, bearer, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const PROFILE = "/api/v1/merchant/profile";
const PAYMENTS = "/api/v1/merchant/payments";

function profile(balance: string) {
  return json(200, {
    merchant_id: "0193b8a0-0000-7000-8000-00000000bbbb",
    business_name: "Toko Kopi",
    callback_url: null,
    api_key_prefix: "pws_sk_AbCdEfGh",
    balance,
    currency: "IDR",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  });
}

let seq = 0;
function payment(overrides: Partial<MerchantPayment> = {}): MerchantPayment {
  seq += 1;
  return {
    payment_id: `0193b8a0-0000-7000-8000-${String(seq).padStart(12, "0")}`,
    amount: "25000.00",
    currency: "IDR",
    description: "Kopi susu 2 gelas",
    callback_url: "https://toko.example/webhook",
    status: "pending",
    // 1 Des 2026 03:15 UTC = 10.15 WIB.
    expires_at: "2026-12-01T03:15:00Z",
    paid_at: null,
    created_at: "2026-12-01T02:15:00Z",
    checkout_url: "https://paywaysim.example/pay/x",
    latest_webhook: null,
    ...overrides,
  };
}

function page(data: MerchantPayment[], nextCursor: string | null = null) {
  return json(200, { data, next_cursor: nextCursor });
}

beforeEach(() => {
  // Cookie sah milik merchant: sesi pulih saat halaman dimuat.
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "merchant"));
  api.routes[PROFILE] = () => profile("125000.50");
  api.routes[PAYMENTS] = () => page([]);
});

afterEach(() => {
  cleanup();
  focusManager.setFocused(undefined);
});

async function openDashboard() {
  const app = renderApp("/merchant");
  await screen.findByRole("heading", { name: "Dashboard Merchant" });
  return app;
}

// Testing-library menormalkan U+00A0 dari Intl menjadi spasi biasa.
const balanceText = () => screen.findByText("Rp 125.000,50");

async function items() {
  const list = await screen.findByRole("list", {
    name: "Daftar payment request",
  });
  return within(list).getAllByRole("listitem");
}

describe("kartu saldo merchant", () => {
  it("menampilkan nama bisnis dan saldo, diminta dengan access token", async () => {
    await openDashboard();

    expect(await balanceText()).toBeTruthy();
    expect(screen.getByText("Toko Kopi")).toBeTruthy();
    expect(bearer(api.callsTo(PROFILE)[0])).toBe("Bearer tok");
  });

  it("gagal dimuat: pesan server + Coba lagi memuat ulang", async () => {
    let fail = true;
    api.routes[PROFILE] = () =>
      fail ? apiErr(403, ErrorCode.AccountDisabled) : profile("125000.50");
    await openDashboard();

    expect(
      await screen.findByText("Profil merchant gagal dimuat"),
    ).toBeTruthy();
    expect(screen.getByText(`pesan ${ErrorCode.AccountDisabled}`)).toBeTruthy();

    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    expect(await balanceText()).toBeTruthy();
  });

  it("dibaca ulang saat tab kembali difokus", async () => {
    await openDashboard();
    await balanceText();

    api.routes[PROFILE] = () => profile("150000.00");
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });

    expect(await screen.findByText("Rp 150.000")).toBeTruthy();
  });

  it("dibaca ulang setelah invalidate merchantKeys.all (dipakai T3.8/T3.9)", async () => {
    const { queryClient } = await openDashboard();
    await balanceText();

    api.routes[PROFILE] = () => profile("100000.00");
    await act(() =>
      queryClient.invalidateQueries({ queryKey: merchantKeys.all }),
    );

    expect(await screen.findByText("Rp 100.000")).toBeTruthy();
  });
});

describe("daftar payment request", () => {
  it("kosong: pesan belum ada payment request", async () => {
    await openDashboard();

    expect(await screen.findByText("Belum ada payment request")).toBeTruthy();
    expect(new URL(api.callsTo(PAYMENTS)[0].url).search).toBe("?limit=20");
  });

  it("pending: tautan bayar bisa disalin; status lain tanpa tautan", async () => {
    api.routes[PAYMENTS] = () =>
      page([
        payment({ checkout_url: "https://paywaysim.example/pay/a" }),
        payment({ status: "expired", checkout_url: "https://x/pay/b" }),
      ]);
    await openDashboard();

    const [pending, expired] = await items();
    expect(within(pending).getByText("Menunggu bayar")).toBeTruthy();
    expect(
      within(pending).getByText("https://paywaysim.example/pay/a"),
    ).toBeTruthy();
    expect(within(pending).getByRole("button", { name: "Salin" })).toBeTruthy();
    expect(
      within(pending).getByText(/Bisa dibayar sampai/).textContent,
    ).toContain("10.15 WIB");

    expect(within(expired).getByText("Kedaluwarsa")).toBeTruthy();
    expect(within(expired).queryByRole("button")).toBeNull();
  });

  it("pending tanpa checkout_url (PUBLIC_APP_URL kosong): tanpa tautan", async () => {
    api.routes[PAYMENTS] = () => page([payment({ checkout_url: null })]);
    await openDashboard();

    const [item] = await items();
    expect(within(item).queryByRole("button")).toBeNull();
  });

  it("dibayar: nominal, waktu bayar, dan status webhook terbaru", async () => {
    api.routes[PAYMENTS] = () =>
      page([
        payment({
          status: "paid",
          amount: "25000.50",
          description: null,
          paid_at: "2026-12-01T02:20:00Z",
          latest_webhook: {
            event_type: "payment.succeeded",
            status: "retrying",
            attempt_count: 3,
          },
        }),
      ]);
    await openDashboard();

    const [item] = await items();
    expect(within(item).getByText("Dibayar")).toBeTruthy();
    expect(within(item).getByText("Tanpa deskripsi")).toBeTruthy();
    expect(within(item).getByText("Rp 25.000,50")).toBeTruthy();
    expect(within(item).getByText(/^Dibayar pada/).textContent).toContain(
      "09.20 WIB",
    );
    expect(within(item).getByText(/^Webhook pembayaran/).textContent).toBe(
      "Webhook pembayaran: dicoba ulang (3× dicoba)",
    );
  });

  it("refund: status Direfund dan webhook refund", async () => {
    api.routes[PAYMENTS] = () =>
      page([
        payment({
          status: "refunded",
          paid_at: "2026-12-01T02:20:00Z",
          latest_webhook: {
            event_type: "refund.succeeded",
            status: "delivered",
            attempt_count: 1,
          },
        }),
      ]);
    await openDashboard();

    const [item] = await items();
    expect(within(item).getByText("Direfund")).toBeTruthy();
    expect(within(item).getByText(/^Webhook refund/).textContent).toBe(
      "Webhook refund: terkirim (1× dicoba)",
    );
  });

  it("Muat lebih banyak meminta halaman berikutnya dengan cursor", async () => {
    api.routes[PAYMENTS] = (req) =>
      new URL(req.url).searchParams.get("cursor") === "c2"
        ? page([payment({ description: "Kedua" })])
        : page([payment({ description: "Pertama" })], "c2");
    await openDashboard();
    await screen.findByText("Pertama");

    fireEvent.click(screen.getByRole("button", { name: "Muat lebih banyak" }));

    expect(await screen.findByText("Kedua")).toBeTruthy();
    expect(await items()).toHaveLength(2);
    expect(new URL(api.callsTo(PAYMENTS)[1].url).search).toBe(
      "?limit=20&cursor=c2",
    );
    expect(
      screen.queryByRole("button", { name: "Muat lebih banyak" }),
    ).toBeNull();
  });

  it("gagal dimuat: pesan + Coba lagi", async () => {
    let fail = true;
    api.routes[PAYMENTS] = () =>
      fail ? apiErr(500, ErrorCode.InternalError) : page([payment()]);
    await openDashboard();

    expect(
      await screen.findByText("Payment request gagal dimuat"),
    ).toBeTruthy();

    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    expect(await items()).toHaveLength(1);
  });
});
