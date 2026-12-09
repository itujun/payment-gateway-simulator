// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import type { AdminAccount, AdminTransaction } from "@/lib/admin-api";
import { formatIDR, formatSignedIDR } from "@/lib/money";
import type { Money } from "@/lib/money";
import { bearer, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const TXS = "/api/v1/admin/transactions";
const USERS = "/api/v1/admin/users";
const WALLET = "0193b8a0-0000-7000-8000-00000000aaaa";
const MERCHANT = "0193b8a0-0000-7000-8000-00000000bbbb";
const INVOICE = "0193b8a0-0000-7000-8000-00000000cccc";
// getByText merapikan spasi di teks halaman (NBSP jadi spasi biasa), tidak di teks pencarian.
const plain = (s: string) => s.replace(/\s/g, " ");

const paymentOut: AdminTransaction = {
  id: "0193b8a0-0000-7000-8000-000000000101",
  type: "payment_out",
  direction: "debit",
  amount: "25000.00",
  balance_after: "125000.00",
  currency: "IDR",
  reference_id: "0193b8a0-0000-7000-8000-000000000201",
  payment_id: INVOICE,
  owner: { kind: "wallet", id: WALLET, email: "budi@example.com" },
  // 1 Des 2026 03:00 UTC = 10.00 WIB.
  created_at: "2026-12-01T03:00:00Z",
};
const paymentIn: AdminTransaction = {
  ...paymentOut,
  id: "0193b8a0-0000-7000-8000-000000000102",
  type: "payment_in",
  direction: "credit",
  balance_after: "25000.00",
  owner: { kind: "merchant", id: MERCHANT, email: "toko@example.com" },
};

beforeEach(() => {
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "admin"));
  api.routes[TXS] = () =>
    json(200, { data: [paymentIn, paymentOut], next_cursor: null });
});

afterEach(cleanup);

/** Query string permintaan daftar transaksi ke-n (0 = pertama). */
function txQuery(n: number) {
  return new URL(api.callsTo(TXS)[n].url).searchParams;
}

async function row(tx: AdminTransaction) {
  return screen.findByRole("listitem", { name: `Transaksi ${tx.id}` });
}

describe("daftar transaksi", () => {
  it("jenis, pemilik, nominal bertanda, saldo, invoice; dikirim dengan access token", async () => {
    renderApp("/admin/transactions");

    const out = await row(paymentOut);
    expect(within(out).getByText("Pembayaran invoice")).toBeTruthy();
    expect(within(out).getByText("Wallet")).toBeTruthy();
    expect(within(out).getByText("budi@example.com")).toBeTruthy();
    expect(
      within(out).getByText(plain(formatSignedIDR("25000.00", "debit"))),
    ).toBeTruthy();
    expect(
      within(out).getByText(`Saldo ${plain(formatIDR("125000.00"))}`),
    ).toBeTruthy();
    expect(within(out).getByText(INVOICE)).toBeTruthy();

    const inc = await row(paymentIn);
    expect(within(inc).getByText("Pembayaran diterima")).toBeTruthy();
    expect(within(inc).getByText("Merchant")).toBeTruthy();

    expect(txQuery(0).toString()).toBe("limit=20");
    expect(bearer(api.callsTo(TXS)[0])).toBe("Bearer tok");
  });
});

describe("filter", () => {
  it("kategori mencakup sisi masuk dan keluar", async () => {
    const { router } = renderApp("/admin/transactions");
    await row(paymentOut);

    fireEvent.mouseDown(screen.getByRole("radio", { name: "Pembayaran" }));
    fireEvent.click(screen.getByRole("radio", { name: "Pembayaran" }));

    await waitFor(() => {
      expect(router.state.location.search).toBe("?type=payment");
    });
    await waitFor(() => {
      expect(txQuery(1).getAll("type")).toEqual(["payment_in", "payment_out"]);
    });
  });

  it("klik email pemilik: hanya transaksi pemilik itu; filter bisa dihapus", async () => {
    const { router } = renderApp("/admin/transactions");
    await row(paymentOut);

    fireEvent.click(
      screen.getByRole("button", { name: "Hanya transaksi budi@example.com" }),
    );

    await waitFor(() => {
      expect(router.state.location.search).toBe(`?wallet_id=${WALLET}`);
    });
    await waitFor(() => {
      expect(txQuery(1).get("wallet_id")).toBe(WALLET);
    });
    expect(screen.getByText("Pemilik (wallet):")).toBeTruthy();

    fireEvent.click(
      screen.getByRole("button", { name: "Hapus filter pemilik" }),
    );
    await waitFor(() => {
      expect(router.state.location.search).toBe("");
    });
  });

  it("memilih pemilik merchant mengganti pemilik wallet (backend menolak keduanya)", async () => {
    const { router } = renderApp(`/admin/transactions?wallet_id=${WALLET}`);
    await row(paymentIn);

    fireEvent.click(
      screen.getByRole("button", { name: "Hanya transaksi toko@example.com" }),
    );

    await waitFor(() => {
      expect(router.state.location.search).toBe(`?merchant_id=${MERCHANT}`);
    });
  });

  it("tautan diketik manual: wallet_id + merchant_id → hanya wallet_id dikirim; ID bukan UUID diabaikan", async () => {
    renderApp(
      `/admin/transactions?wallet_id=${WALLET}&merchant_id=${MERCHANT}`,
    );
    await row(paymentOut);
    expect(txQuery(0).get("wallet_id")).toBe(WALLET);
    expect(txQuery(0).get("merchant_id")).toBeNull();
    cleanup();

    renderApp("/admin/transactions?wallet_id=bukan-uuid&type=lainnya");
    await waitFor(() => {
      expect(api.callsTo(TXS)).toHaveLength(2);
    });
    expect(txQuery(1).toString()).toBe("limit=20");
  });

  it("pemilik tanpa transaksi: ID tampil karena email tidak diketahui", async () => {
    api.routes[TXS] = () => json(200, { data: [], next_cursor: null });
    renderApp(`/admin/transactions?merchant_id=${MERCHANT}`);

    expect(
      await screen.findByText(
        "Tidak ada transaksi yang cocok dengan filter ini.",
      ),
    ).toBeTruthy();
    expect(screen.getByText(MERCHANT)).toBeTruthy();
  });

  it("tanggal WIB: kedua hari ikut, dikirim sebagai [from, to)", async () => {
    renderApp("/admin/transactions?from=2026-12-01&to=2026-12-03");
    await row(paymentOut);

    expect(txQuery(0).get("from")).toBe("2026-12-01T00:00:00+07:00");
    expect(txQuery(0).get("to")).toBe("2026-12-04T00:00:00+07:00");
  });

  it("rentang terbalik: tidak dikirim", async () => {
    renderApp("/admin/transactions?from=2026-12-05&to=2026-12-01");

    expect(
      await screen.findByRole("heading", { name: "Transaksi" }),
    ).toBeTruthy();
    expect(api.callsTo(TXS)).toHaveLength(0);
  });

  it("Reset filter menghapus semua filter", async () => {
    const { router } = renderApp(
      `/admin/transactions?type=refund&wallet_id=${WALLET}&from=2026-12-01`,
    );
    await row(paymentOut);

    fireEvent.click(screen.getByRole("button", { name: "Reset filter" }));

    await waitFor(() => {
      expect(router.state.location.search).toBe("");
    });
  });
});

describe("dari halaman Akun", () => {
  const base = {
    is_active: true,
    created_at: "2026-12-01T02:00:00Z",
    updated_at: "2026-12-01T02:00:00Z",
    wallet: null,
    merchant: null,
  };
  const balance: Money = "0.00";
  const accounts: AdminAccount[] = [
    {
      ...base,
      id: "0193b8a0-0000-7000-8000-000000000001",
      email: "toko@example.com",
      role: "merchant",
      merchant: {
        id: MERCHANT,
        business_name: "Toko Kopi",
        balance,
        currency: "IDR",
      },
    },
    {
      ...base,
      id: "0193b8a0-0000-7000-8000-000000000003",
      email: "admin@paywaysim.id",
      role: "admin",
    },
  ];

  it("Lihat transaksi membuka daftar milik akun itu; admin tanpa tautan", async () => {
    api.routes[USERS] = () => json(200, { data: accounts, next_cursor: null });
    const { router } = renderApp("/admin");

    const admin = await screen.findByRole("listitem", {
      name: "Akun admin@paywaysim.id",
    });
    expect(within(admin).queryByRole("link")).toBeNull();

    const toko = screen.getByRole("listitem", {
      name: "Akun toko@example.com",
    });
    fireEvent.click(
      within(toko).getByRole("link", { name: "Lihat transaksi" }),
    );

    await screen.findByRole("heading", { name: "Transaksi" });
    expect(router.state.location.pathname).toBe("/admin/transactions");
    expect(router.state.location.search).toBe(`?merchant_id=${MERCHANT}`);
    await waitFor(() => {
      expect(txQuery(0).get("merchant_id")).toBe(MERCHANT);
    });
  });
});
