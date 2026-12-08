// @vitest-environment jsdom
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type { MerchantRefund } from "@/lib/merchant-api";
import { apiErr, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const PROFILE = "/api/v1/merchant/profile";
const PAYMENTS = "/api/v1/merchant/payments";
const REFUNDS = "/api/v1/merchant/refunds";

let seq = 0;
function refund(overrides: Partial<MerchantRefund> = {}): MerchantRefund {
  seq += 1;
  return {
    refund_id: `0193b8a0-0000-7000-8000-${String(seq).padStart(12, "0")}`,
    payment_id: "0193b8a0-0000-7000-8000-00000000cccc",
    merchant_id: "0193b8a0-0000-7000-8000-00000000bbbb",
    amount: "25000.00",
    currency: "IDR",
    status: "succeeded",
    failure_code: null,
    reason: null,
    reference_id: "0193b8a0-0000-7000-8000-00000000dddd",
    // 1 Des 2026 04:00 UTC = 11.00 WIB.
    processed_at: "2026-12-01T04:00:00Z",
    payment_description: "Kopi susu 2 gelas",
    ...overrides,
  };
}

function page(data: MerchantRefund[], nextCursor: string | null = null) {
  return json(200, { data, next_cursor: nextCursor });
}

beforeEach(() => {
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "merchant"));
  api.routes[PROFILE] = () => apiErr(500, ErrorCode.InternalError);
  api.routes[PAYMENTS] = () => json(200, { data: [], next_cursor: null });
  api.routes[REFUNDS] = () => page([]);
});

afterEach(cleanup);

async function items() {
  const list = await screen.findByRole("list", { name: "Daftar refund" });
  return within(list).getAllByRole("listitem");
}

describe("tab invoice / refund", () => {
  it("bawaan tab invoice; refund belum diminta sampai tabnya dibuka", async () => {
    const { router } = renderApp("/merchant");

    expect(await screen.findByText("Belum ada payment request")).toBeTruthy();
    expect(api.callsTo(REFUNDS)).toHaveLength(0);

    // Radix Tabs berpindah saat mousedown, bukan click.
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Refund" }));

    expect(await screen.findByText("Belum ada refund")).toBeTruthy();
    expect(router.state.location.search).toBe("?tab=refunds");
    expect(new URL(api.callsTo(REFUNDS)[0].url).search).toBe("?limit=20");
  });

  it("kembali ke tab invoice menghapus ?tab dari URL", async () => {
    const { router } = renderApp("/merchant?tab=refunds");
    await screen.findByText("Belum ada refund");

    fireEvent.mouseDown(screen.getByRole("tab", { name: "Payment request" }));

    expect(await screen.findByText("Belum ada payment request")).toBeTruthy();
    expect(router.state.location.search).toBe("");
  });

  it("nilai tab tak dikenal kembali ke tab invoice", async () => {
    renderApp("/merchant?tab=webhook");

    expect(await screen.findByText("Belum ada payment request")).toBeTruthy();
    expect(
      screen
        .getByRole("tab", { name: "Payment request" })
        .getAttribute("aria-selected"),
    ).toBe("true");
  });
});

describe("riwayat refund", () => {
  it("berhasil: badge, nominal keluar, alasan, waktu WIB", async () => {
    api.routes[REFUNDS] = () =>
      page([refund({ reason: "Barang rusak saat diterima" })]);
    renderApp("/merchant?tab=refunds");

    const [item] = await items();
    expect(within(item).getByText("Kopi susu 2 gelas")).toBeTruthy();
    expect(within(item).getByText("Berhasil")).toBeTruthy();
    // formatSignedIDR memakai tanda minus matematika U+2212.
    expect(within(item).getByText("−Rp 25.000")).toBeTruthy();
    expect(
      within(item).getByText("Alasan: Barang rusak saat diterima"),
    ).toBeTruthy();
    expect(item.querySelector("time")?.textContent).toBe(
      "1 Des 2026, 11.00 WIB",
    );
  });

  it("gagal: badge Gagal, alasan gagal, nominal dicoret; tanpa deskripsi dan alasan", async () => {
    api.routes[REFUNDS] = () =>
      page([
        refund({
          status: "failed",
          failure_code: "insufficient_merchant_balance",
          payment_description: null,
        }),
        refund({ status: "failed", failure_code: "wallet_balance_limit" }),
      ]);
    renderApp("/merchant?tab=refunds");

    const [first, second] = await items();
    expect(within(first).getByText("Gagal")).toBeTruthy();
    expect(within(first).getByText("Tanpa deskripsi")).toBeTruthy();
    expect(within(first).getByText("Saldo merchant tidak cukup")).toBeTruthy();
    expect(within(first).queryByText(/^Alasan:/)).toBeNull();
    expect(within(first).getByText("−Rp 25.000").className).toContain(
      "line-through",
    );
    expect(
      within(second).getByText("Saldo wallet pembeli akan melewati batas"),
    ).toBeTruthy();
  });

  it("Muat lebih banyak meminta halaman berikutnya dengan cursor", async () => {
    api.routes[REFUNDS] = (req) =>
      new URL(req.url).searchParams.get("cursor") === "r2"
        ? page([refund({ payment_description: "Kedua" })])
        : page([refund({ payment_description: "Pertama" })], "r2");
    renderApp("/merchant?tab=refunds");
    await screen.findByText("Pertama");

    fireEvent.click(screen.getByRole("button", { name: "Muat lebih banyak" }));

    expect(await screen.findByText("Kedua")).toBeTruthy();
    expect(new URL(api.callsTo(REFUNDS)[1].url).search).toBe(
      "?limit=20&cursor=r2",
    );
  });

  it("gagal dimuat: pesan + Coba lagi", async () => {
    let fail = true;
    api.routes[REFUNDS] = () =>
      fail ? apiErr(500, ErrorCode.InternalError) : page([refund()]);
    renderApp("/merchant?tab=refunds");

    expect(await screen.findByText("Riwayat refund gagal dimuat")).toBeTruthy();

    fail = false;
    // Profil juga gagal (beforeEach), jadi ada dua tombol Coba lagi; pilih yang di tab refund.
    const panel = screen.getByRole("tabpanel");
    fireEvent.click(within(panel).getByRole("button", { name: "Coba lagi" }));
    expect(await items()).toHaveLength(1);
  });
});
