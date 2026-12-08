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
import { walletKeys } from "@/lib/wallet-api";
import { apiErr, bearer, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const LOGOUT = "/api/v1/auth/logout";
const WALLET = "/api/v1/wallet";
const CONFIG = "/api/v1/config";
const TRANSACTIONS = "/api/v1/wallet/transactions";
const WALLET_ID = "0193b8a0-0000-7000-8000-00000000aaaa";

function wallet(balance: string) {
  return json(200, { id: WALLET_ID, balance, currency: "IDR" });
}

function features(simulated: boolean, midtrans: boolean) {
  return json(200, {
    features: { simulated_topup: simulated, midtrans_topup: midtrans },
  });
}

beforeEach(() => {
  // Cookie sah milik user: sesi pulih saat halaman dimuat.
  api.routes[REFRESH] = () => json(200, tokenBody("tok"));
  api.routes[WALLET] = () => wallet("150000.50");
  api.routes[CONFIG] = () => features(true, true);
  // Riwayat (T3.3c) diuji di transaction-history.test.tsx; di sini cukup kosong.
  api.routes[TRANSACTIONS] = () => json(200, { data: [], next_cursor: null });
});

afterEach(() => {
  cleanup();
  focusManager.setFocused(undefined);
});

async function openDashboard() {
  const app = renderApp("/user");
  await screen.findByRole("heading", { name: "Dashboard User" });
  return app;
}

// Testing-library menormalkan spasi teks di layar (termasuk U+00A0 dari Intl) menjadi spasi biasa,
// jadi teks yang dicari memakai spasi biasa.
const balanceText = () => screen.findByText("Rp 150.000,50");

/**
 * Teks tautan aksi di kartu saldo, setelah saldo dan config selesai dimuat. Menu header juga
 * punya tautan "Transfer", jadi pencarian dibatasi ke dalam kartu.
 */
async function actionLinks() {
  await balanceText();
  // Satu putaran lagi supaya jawaban config (dimuat bersamaan) sudah dirender.
  await act(async () => {});
  const card = screen
    .getByLabelText("Nomor wallet")
    .closest("[data-slot=card]") as HTMLElement;
  return within(card)
    .queryAllByRole("link")
    .map((a) => ({ name: a.textContent, href: a.getAttribute("href") }));
}

describe("kartu saldo", () => {
  it("menampilkan saldo dalam rupiah dan nomor wallet dengan tombol Salin", async () => {
    await openDashboard();

    expect(await balanceText()).toBeTruthy();
    expect(screen.getByLabelText("Nomor wallet").textContent).toBe(WALLET_ID);
    expect(screen.getByRole("button", { name: "Salin" })).toBeTruthy();
  });

  it("saldo diminta dengan access token; config tanpa token", async () => {
    await openDashboard();
    await balanceText();

    expect(bearer(api.callsTo(WALLET)[0])).toBe("Bearer tok");
    expect(bearer(api.callsTo(CONFIG)[0])).toBeNull();
  });

  it("gagal dimuat: pesan server + Coba lagi memuat ulang", async () => {
    let fail = true;
    api.routes[WALLET] = () =>
      fail ? apiErr(403, ErrorCode.AccountDisabled) : wallet("150000.50");
    await openDashboard();

    expect(await screen.findByText("Saldo gagal dimuat")).toBeTruthy();
    expect(screen.getByText(`pesan ${ErrorCode.AccountDisabled}`)).toBeTruthy();

    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    expect(await balanceText()).toBeTruthy();
  });

  it("dibaca ulang saat tab kembali difokus", async () => {
    await openDashboard();
    await balanceText();
    const before = api.callsTo(WALLET).length;

    api.routes[WALLET] = () => wallet("200000.00");
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });

    expect(await screen.findByText("Rp 200.000")).toBeTruthy();
    expect(api.callsTo(WALLET)).toHaveLength(before + 1);
  });
});

describe("cache saldo", () => {
  it("dibaca ulang setelah mutasi saldo (invalidate walletKeys.all, dipakai T3.4/T3.5)", async () => {
    const { queryClient } = await openDashboard();
    await balanceText();

    api.routes[WALLET] = () => wallet("200000.00");
    await act(() =>
      queryClient.invalidateQueries({ queryKey: walletKeys.all }),
    );

    expect(await screen.findByText("Rp 200.000")).toBeTruthy();
  });

  it("logout membuang saldo dari cache", async () => {
    api.routes[LOGOUT] = () => new Response(null, { status: 204 });
    const { queryClient } = await openDashboard();
    await balanceText();
    expect(queryClient.getQueryData(walletKeys.balance())).toBeDefined();

    fireEvent.click(screen.getByRole("button", { name: "Keluar" }));

    await screen.findByRole("heading", { name: "Masuk ke PayWaySim" });
    expect(queryClient.getQueryData(walletKeys.balance())).toBeUndefined();
  });
});

describe("tombol aksi mengikuti GET /config", () => {
  it.each([
    [true, true, ["Top-up Saldo", "Top-up Simulasi", "Transfer"]],
    [false, true, ["Top-up Saldo", "Transfer"]],
    [true, false, ["Top-up Simulasi", "Transfer"]],
    [false, false, ["Transfer"]],
  ] as const)(
    "simulasi %s, midtrans %s → %j",
    async (simulated, midtrans, want) => {
      api.routes[CONFIG] = () => features(simulated, midtrans);
      await openDashboard();

      expect((await actionLinks()).map((l) => l.name)).toEqual(want);
    },
  );

  it("config gagal dimuat: tombol top-up disembunyikan, Transfer tetap", async () => {
    api.routes[CONFIG] = () => apiErr(500, ErrorCode.InternalError);
    await openDashboard();

    expect((await actionLinks()).map((l) => l.name)).toEqual(["Transfer"]);
    expect(api.callsTo(CONFIG)).toHaveLength(1);
  });

  it("tautan menuju halaman top-up, top-up simulasi, dan transfer", async () => {
    await openDashboard();

    expect(await actionLinks()).toEqual([
      { name: "Top-up Saldo", href: "/user/topup" },
      { name: "Top-up Simulasi", href: "/user/topup?via=simulated" },
      { name: "Transfer", href: "/user/transfer" },
    ]);
  });

  it.each([
    ["Top-up Saldo", "Top-up Saldo"],
    ["Top-up Simulasi", "Top-up Saldo"],
    ["Transfer", "Transfer"],
  ])("klik %s membuka halaman %s, bukan 404", async (link, heading) => {
    const { router } = await openDashboard();
    await actionLinks();
    const card = screen
      .getByLabelText("Nomor wallet")
      .closest("[data-slot=card]") as HTMLElement;

    fireEvent.click(within(card).getByRole("link", { name: link }));

    expect(await screen.findByRole("heading", { name: heading })).toBeTruthy();
    expect(router.state.location.pathname).not.toBe("/user");
  });
});
