// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { walletKeys } from "@/lib/wallet-api";
import type { WalletTransaction } from "@/lib/wallet-api";
import { apiErr, gate, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const TRANSACTIONS = "/api/v1/wallet/transactions";

/** Baris riwayat contoh; `n` membuat id unik. */
function tx(
  n: number,
  over: Partial<WalletTransaction> = {},
): WalletTransaction {
  return {
    id: `0193b8a0-0000-7000-8000-${String(n).padStart(12, "0")}`,
    type: "topup_simulated",
    direction: "credit",
    amount: "50000.00",
    balance_after: "150000.50",
    currency: "IDR",
    reference_id: `5b2f0c3e-8d1a-5f4e-9c7b-${String(n).padStart(12, "0")}`,
    created_at: "2026-12-01T03:15:00Z",
    ...over,
  };
}

function page(data: WalletTransaction[], next: string | null = null) {
  return json(200, { data, next_cursor: next });
}

/** Query string setiap request riwayat, berurutan. */
const historyCalls = () =>
  api.callsTo(TRANSACTIONS).map((r) => new URL(r.url).searchParams);
const lastCall = () => historyCalls().at(-1)!;

beforeEach(() => {
  api.routes["/api/v1/auth/refresh"] = () => json(200, tokenBody("tok"));
  api.routes["/api/v1/wallet"] = () =>
    json(200, { id: "w-1", balance: "150000.50", currency: "IDR" });
  api.routes["/api/v1/config"] = () =>
    json(200, { features: { simulated_topup: true, midtrans_topup: true } });
  api.routes[TRANSACTIONS] = () => page([tx(1)]);
});

afterEach(() => {
  cleanup();
});

async function openAt(path: string) {
  const app = renderApp(path);
  await screen.findByRole("heading", { name: "Riwayat transaksi" });
  return app;
}

const list = () => screen.findByRole("list", { name: "Daftar transaksi" });
const rows = async () => within(await list()).getAllByRole("listitem");

/** Tunggu sampai daftar berisi tepat `n` baris (jawaban server datang tidak serentak). */
async function expectRows(n: number) {
  await waitFor(async () => {
    expect(await rows()).toHaveLength(n);
  });
}

describe("daftar", () => {
  it("baris: jenis, nominal bertanda, saldo sesudahnya, waktu WIB", async () => {
    api.routes[TRANSACTIONS] = () =>
      page([
        tx(1),
        tx(2, {
          type: "transfer_out",
          direction: "debit",
          amount: "25000.00",
          balance_after: "100000.50",
          created_at: "2026-12-01T18:30:00Z",
        }),
      ]);
    await openAt("/user");

    const [first, second] = await rows();
    const one = within(first!);
    expect(one.getByText("Top-up")).toBeTruthy();
    expect(one.getByText("Simulasi")).toBeTruthy();
    expect(one.getByText("+Rp 50.000")).toBeTruthy();
    expect(one.getByText("Saldo Rp 150.000,50")).toBeTruthy();
    const time = one.getByText("1 Des 2026, 10.15 WIB");
    expect(time.getAttribute("datetime")).toBe("2026-12-01T03:15:00Z");

    const two = within(second!);
    expect(two.getByText("Transfer keluar")).toBeTruthy();
    expect(two.queryByText("Simulasi")).toBeNull();
    expect(two.getByText("\u2212Rp 25.000")).toBeTruthy();
    expect(two.getByText("2 Des 2026, 01.30 WIB")).toBeTruthy();
  });

  it("request pertama: 20 baris, tanpa filter, tanpa cursor, dengan access token", async () => {
    await openAt("/user");
    await list();

    expect([...lastCall().entries()]).toEqual([["limit", "20"]]);
    expect(api.callsTo(TRANSACTIONS)[0]!.headers.get("Authorization")).toBe(
      "Bearer tok",
    );
  });

  it("Muat lebih banyak: cursor halaman terakhir, baris ditambahkan, berhenti saat next_cursor null", async () => {
    api.routes[TRANSACTIONS] = (req) =>
      new URL(req.url).searchParams.get("cursor") === "c1"
        ? page([tx(3)])
        : page([tx(1), tx(2)], "c1");
    await openAt("/user");
    await expectRows(2);

    fireEvent.click(screen.getByRole("button", { name: "Muat lebih banyak" }));

    await expectRows(3);
    expect(lastCall().get("cursor")).toBe("c1");
    expect(
      screen.queryByRole("button", { name: "Muat lebih banyak" }),
    ).toBeNull();
  });

  it("dibaca ulang setelah mutasi saldo (invalidate walletKeys.all)", async () => {
    const { queryClient } = await openAt("/user");
    await expectRows(1);

    api.routes[TRANSACTIONS] = () => page([tx(2), tx(1)]);
    await act(() =>
      queryClient.invalidateQueries({ queryKey: walletKeys.all }),
    );

    await expectRows(2);
  });
});

describe("filter", () => {
  it("kategori Top-up: URL ?type=topup, dua jenis dikirim, mulai dari halaman pertama", async () => {
    const { router } = await openAt("/user");
    await list();

    fireEvent.click(screen.getByRole("radio", { name: "Top-up" }));

    expect(router.state.location.search).toBe("?type=topup");
    // Mengganti entri history, bukan menambah: tombol back tidak berjalan mundur per klik filter.
    expect(router.state.historyAction).toBe("REPLACE");
    await screen.findByRole("radio", { name: "Top-up", checked: true });
    expect(lastCall().getAll("type")).toEqual(["topup", "topup_simulated"]);
    expect(lastCall().get("cursor")).toBeNull();
  });

  it("saat filter berganti, daftar lama tetap tampil redup sampai hasil baru datang", async () => {
    const hold = gate();
    api.routes[TRANSACTIONS] = async (req) => {
      if (new URL(req.url).searchParams.has("type")) await hold.opened;
      return page([tx(1)]);
    };
    await openAt("/user");
    await expectRows(1);

    fireEvent.click(screen.getByRole("radio", { name: "Top-up" }));

    await waitFor(() => {
      expect(
        screen
          .getByRole("list", { name: "Daftar transaksi" })
          .getAttribute("aria-busy"),
      ).toBe("true");
    });
    hold.release();
    await waitFor(() => {
      expect(
        screen
          .getByRole("list", { name: "Daftar transaksi" })
          .getAttribute("aria-busy"),
      ).toBe("false");
    });
  });

  it("klik ulang kategori aktif kembali ke Semua", async () => {
    const { router } = await openAt("/user?type=refund");
    await list();
    expect(lastCall().getAll("type")).toEqual(["refund_in"]);

    fireEvent.click(screen.getByRole("radio", { name: "Refund" }));

    expect(router.state.location.search).toBe("");
    expect(
      await screen.findByRole("radio", { name: "Semua", checked: true }),
    ).toBeTruthy();
  });

  it("tanggal dari URL: hari WIB, tanggal akhir ikut, + di-encode %2B", async () => {
    await openAt("/user?from=2026-12-01&to=2026-12-07");
    await list();

    expect(lastCall().get("from")).toBe("2026-12-01T00:00:00+07:00");
    expect(lastCall().get("to")).toBe("2026-12-08T00:00:00+07:00");
    expect(api.callsTo(TRANSACTIONS).at(-1)!.url).toContain(
      "from=2026-12-01T00%3A00%3A00%2B07%3A00",
    );
    expect(
      (screen.getByLabelText("Dari tanggal") as HTMLInputElement).value,
    ).toBe("2026-12-01");
  });

  it("mengisi tanggal mengubah URL dan request", async () => {
    const { router } = await openAt("/user");
    await list();

    fireEvent.change(screen.getByLabelText("Sampai tanggal"), {
      target: { value: "2026-12-05" },
    });

    expect(router.state.location.search).toBe("?to=2026-12-05");
    await waitFor(() => {
      expect(lastCall().get("to")).toBe("2026-12-06T00:00:00+07:00");
    });
  });

  it("rentang terbalik: pesan tampil dan tidak ada request riwayat", async () => {
    await openAt("/user?from=2026-12-07&to=2026-12-01");

    expect(
      await screen.findByText(
        "Tanggal awal tidak boleh setelah tanggal akhir.",
      ),
    ).toBeTruthy();
    // Saldo sudah selesai dimuat, jadi request yang mungkin dikirim sudah terkirim.
    await screen.findByText("Rp 150.000,50");
    expect(api.callsTo(TRANSACTIONS)).toHaveLength(0);
  });

  it("nilai URL yang tidak dikenal diabaikan, bukan dikirim lalu ditolak 400", async () => {
    // "zzz" > "2026-12-01" sebagai teks: tanpa validasi, nilai ini terbaca sebagai rentang terbalik.
    await openAt("/user?type=bogus&from=zzz&to=2026-12-01");
    await list();

    expect([...lastCall().entries()]).toEqual([
      ["limit", "20"],
      ["to", "2026-12-02T00:00:00+07:00"],
    ]);
    expect(
      screen.queryByText("Tanggal awal tidak boleh setelah tanggal akhir."),
    ).toBeNull();
    expect(
      screen.getByRole("radio", { name: "Semua", checked: true }),
    ).toBeTruthy();
  });
});

describe("keadaan kosong dan gagal", () => {
  it("tanpa filter: Belum ada transaksi, tanpa tombol Reset", async () => {
    api.routes[TRANSACTIONS] = () => page([]);
    await openAt("/user");

    expect(await screen.findByText("Belum ada transaksi")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Reset filter" })).toBeNull();
  });

  it("dengan filter: Tidak ada transaksi, Reset filter mengosongkan URL", async () => {
    api.routes[TRANSACTIONS] = () => page([]);
    const { router } = await openAt(
      "/user?type=payment&from=2026-12-01&to=2026-12-07",
    );

    expect(await screen.findByText("Tidak ada transaksi")).toBeTruthy();
    const resets = screen.getAllByRole("button", { name: "Reset filter" });
    fireEvent.click(resets.at(-1)!);

    expect(router.state.location.search).toBe("");
    expect(await screen.findByText("Belum ada transaksi")).toBeTruthy();
  });

  it("halaman pertama gagal: pesan server + Coba lagi", async () => {
    let fail = true;
    api.routes[TRANSACTIONS] = () =>
      fail ? apiErr(503, ErrorCode.ServiceUnavailable) : page([tx(1)]);
    await openAt("/user");

    expect(await screen.findByText("Riwayat gagal dimuat")).toBeTruthy();
    expect(
      screen.getByText(`pesan ${ErrorCode.ServiceUnavailable}`),
    ).toBeTruthy();

    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    await expectRows(1);
  });

  it("halaman berikutnya gagal: baris lama tetap ada, bisa dicoba lagi", async () => {
    let failNext = true;
    api.routes[TRANSACTIONS] = (req) => {
      if (new URL(req.url).searchParams.get("cursor") !== "c1") {
        return page([tx(1)], "c1");
      }
      return failNext ? apiErr(500, ErrorCode.InternalError) : page([tx(2)]);
    };
    await openAt("/user");
    await list();

    fireEvent.click(screen.getByRole("button", { name: "Muat lebih banyak" }));

    expect(
      await screen.findByText("Halaman berikutnya gagal dimuat"),
    ).toBeTruthy();
    await expectRows(1);
    expect(
      screen.queryByRole("button", { name: "Muat lebih banyak" }),
    ).toBeNull();

    failNext = false;
    fireEvent.click(screen.getByRole("button", { name: "Coba lagi" }));
    await expectRows(2);
  });
});
