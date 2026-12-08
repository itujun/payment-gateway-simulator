// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { redirectTo } from "@/lib/browser";
import { walletKeys } from "@/lib/wallet-api";
import { apiErr, gate, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

// jsdom tidak bisa pindah ke halaman lain: cukup dicatat URL tujuannya.
vi.mock("@/lib/browser", () => ({ redirectTo: vi.fn() }));

const api = setupFakeApi();
const CONFIG = "/api/v1/config";
const TOPUP = "/api/v1/wallet/topup";
const SIMULATED = "/api/v1/wallet/topup/simulated";
const REDIRECT = "https://app.sandbox.midtrans.com/snap/v4/redirection/tok-1";

function features(midtrans: boolean, simulated: boolean) {
  api.routes[CONFIG] = () =>
    json(200, {
      features: { midtrans_topup: midtrans, simulated_topup: simulated },
    });
}

const receipt = {
  reference_id: "5b2f0c3e-8d1a-5f4e-9c7b-000000000001",
  wallet_id: "w-1",
  amount: "50000.00",
  balance_after: "150000.50",
  currency: "IDR",
  created_at: "2026-12-01T03:15:00Z",
};

/** Body JSON dan header setiap request ke `path`, dicatat sebelum handler membacanya. */
function record(path: string, respond: (n: number) => Response) {
  const seen: { body: unknown; key: string | null }[] = [];
  api.routes[path] = async (req) => {
    seen.push({
      body: await req.json(),
      key: req.headers.get("Idempotency-Key"),
    });
    return respond(seen.length);
  };
  return seen;
}

beforeEach(() => {
  api.routes["/api/v1/auth/refresh"] = () => json(200, tokenBody("tok"));
  features(true, true);
});

afterEach(() => {
  cleanup();
  vi.mocked(redirectTo).mockClear();
});

async function openAt(path: string) {
  const app = renderApp(path);
  await screen.findByRole("heading", { name: "Top-up Saldo" });
  return app;
}

const amountInput = () => screen.findByLabelText("Nominal (Rp)");
async function submit(amount: string, button: string) {
  fireEvent.change(await amountInput(), { target: { value: amount } });
  fireEvent.click(screen.getByRole("button", { name: button }));
}

describe("pilihan jalur dari /config", () => {
  it("keduanya menyala: Midtrans bawaan, ?via=simulated memilih simulasi", async () => {
    await openAt("/user/topup");
    expect(
      await screen.findByRole("radio", { name: "Midtrans", checked: true }),
    ).toBeTruthy();
    cleanup();

    await openAt("/user/topup?via=simulated");
    expect(
      await screen.findByRole("radio", { name: "Simulasi", checked: true }),
    ).toBeTruthy();
    expect(screen.getByText("Mode simulasi (demo)")).toBeTruthy();
  });

  it("ganti jalur lewat tombol: URL ikut berubah (replace)", async () => {
    const { router } = await openAt("/user/topup");
    fireEvent.click(await screen.findByRole("radio", { name: "Simulasi" }));

    expect(router.state.location.search).toBe("?via=simulated");
    expect(router.state.historyAction).toBe("REPLACE");
    expect(await screen.findByText("Mode simulasi (demo)")).toBeTruthy();
  });

  it("ganti jalur memulai form baru: nominal dan error lama tidak terbawa", async () => {
    await openAt("/user/topup");
    await submit("9999", "Lanjut ke pembayaran");
    await screen.findByText(
      "Nominal minimal Rp 10.000 dan maksimal Rp 10.000.000",
    );

    fireEvent.click(screen.getByRole("radio", { name: "Simulasi" }));

    await screen.findByText("Mode simulasi (demo)");
    expect(((await amountInput()) as HTMLInputElement).value).toBe("");
    expect(
      screen.queryByText(
        "Nominal minimal Rp 10.000 dan maksimal Rp 10.000.000",
      ),
    ).toBeNull();
  });

  it("hanya Midtrans: ?via=simulated diabaikan, tanpa pilihan jalur", async () => {
    features(true, false);
    await openAt("/user/topup?via=simulated");

    expect(
      await screen.findByText("Bayar lewat Midtrans Sandbox"),
    ).toBeTruthy();
    expect(screen.queryByRole("radiogroup")).toBeNull();
  });

  it("hanya simulasi: langsung jalur simulasi walau tanpa ?via", async () => {
    features(false, true);
    await openAt("/user/topup");

    expect(await screen.findByText("Mode simulasi (demo)")).toBeTruthy();
    expect(screen.queryByRole("radiogroup")).toBeNull();
  });

  it("keduanya mati: pesan tidak tersedia, tanpa form", async () => {
    features(false, false);
    await openAt("/user/topup");

    expect(
      await screen.findByText("Top-up sedang tidak tersedia"),
    ).toBeTruthy();
    expect(screen.queryByLabelText("Nominal (Rp)")).toBeNull();
  });
});

describe("Midtrans", () => {
  it('nominal 50.000 dikirim sebagai "50000" tanpa Idempotency-Key, lalu pindah ke Midtrans', async () => {
    const seen = record(TOPUP, () =>
      json(201, { topup_id: "t-1", redirect_url: REDIRECT }),
    );
    await openAt("/user/topup");

    await submit("50.000", "Lanjut ke pembayaran");

    await waitFor(() => {
      expect(redirectTo).toHaveBeenCalledWith(REDIRECT);
    });
    expect(seen).toEqual([{ body: { amount: "50000" }, key: null }]);
    // Tombol tetap terkunci sampai browser benar-benar pindah halaman.
    expect(
      screen
        .getByRole("button", { name: "Memproses..." })
        .hasAttribute("disabled"),
    ).toBe(true);
  });

  it("nominal cepat mengisi field dengan titik ribuan", async () => {
    await openAt("/user/topup");
    fireEvent.click(
      await screen.findByRole("button", {
        // Nama tombol dari Intl memakai NBSP; nama role tidak dinormalkan seperti teks biasa.
        name: /^Rp\s250\.000$/,
      }),
    );

    expect(((await amountInput()) as HTMLInputElement).value).toBe("250.000");
  });

  it("nominal cepat menghapus pesan error yang sedang tampil", async () => {
    await openAt("/user/topup");
    await submit("", "Lanjut ke pembayaran");
    await screen.findByText("Nominal wajib diisi");

    fireEvent.click(screen.getByRole("button", { name: /^Rp\s50\.000$/ }));

    await waitFor(() => {
      expect(screen.queryByText("Nominal wajib diisi")).toBeNull();
    });
  });

  it("nominal salah ditolak di browser, tanpa request", async () => {
    await openAt("/user/topup");

    await submit("50000,50", "Lanjut ke pembayaran");

    expect(
      await screen.findByText("Top-up harus rupiah utuh, tanpa sen"),
    ).toBeTruthy();
    expect(api.callsTo(TOPUP)).toHaveLength(0);
  });

  it("502: Midtrans tidak dapat dihubungi, Pakai simulasi pindah ke jalur simulasi", async () => {
    api.routes[TOPUP] = () => apiErr(502, ErrorCode.PaymentGatewayError);
    const { router } = await openAt("/user/topup");

    await submit("50000", "Lanjut ke pembayaran");
    expect(
      await screen.findByText("Midtrans sedang tidak dapat dihubungi"),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Pakai simulasi" }));
    expect(router.state.location.search).toBe("?via=simulated");
    expect(await screen.findByText("Mode simulasi (demo)")).toBeTruthy();
  });

  it("502 tanpa simulasi: tanpa tombol Pakai simulasi", async () => {
    features(true, false);
    api.routes[TOPUP] = () => apiErr(502, ErrorCode.PaymentGatewayError);
    await openAt("/user/topup");

    await submit("50000", "Lanjut ke pembayaran");

    expect(
      await screen.findByText("Coba lagi beberapa saat lagi."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Pakai simulasi" })).toBeNull();
  });

  it("404 (Midtrans dimatikan setelah config dibaca): pesan + config dimuat ulang", async () => {
    await openAt("/user/topup");
    await screen.findByText("Bayar lewat Midtrans Sandbox");
    const configCalls = api.callsTo(CONFIG).length;
    // Server baru saja restart tanpa Midtrans.
    features(false, true);

    await submit("50000", "Lanjut ke pembayaran");

    expect(
      await screen.findByText(
        "Top-up Midtrans sedang tidak tersedia di server ini.",
      ),
    ).toBeTruthy();
    await waitFor(() => {
      expect(api.callsTo(CONFIG).length).toBeGreaterThan(configCalls);
    });
    // Config baru: hanya simulasi yang tersisa.
    expect(await screen.findByText("Mode simulasi (demo)")).toBeTruthy();
  });

  it("VALIDATION_ERROR dari server tampil di bawah field nominal", async () => {
    api.routes[TOPUP] = () => apiErr(400, ErrorCode.ValidationError);
    await openAt("/user/topup");

    await submit("50000", "Lanjut ke pembayaran");

    const message = await screen.findByText(
      `pesan ${ErrorCode.ValidationError}`,
    );
    expect(message.closest("[data-slot=field]")).toBeTruthy();
  });

  it("429: hitung mundur, tombol ditahan", async () => {
    api.routes[TOPUP] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "30" });
    await openAt("/user/topup");

    await submit("50000", "Lanjut ke pembayaran");

    expect(await screen.findByText("Coba lagi dalam 30 detik.")).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "Lanjut ke pembayaran" })
        .hasAttribute("disabled"),
    ).toBe(true);
  });
});

describe("simulasi", () => {
  it("sukses: struk tampil, Idempotency-Key UUID dikirim, saldo ditandai basi", async () => {
    const seen = record(SIMULATED, () => json(201, receipt));
    const { queryClient } = await openAt("/user/topup?via=simulated");
    queryClient.setQueryData(walletKeys.balance(), {
      id: "w-1",
      balance: "100000.50",
      currency: "IDR",
    });

    await submit("50.000", "Top-up simulasi");

    expect(await screen.findByText("Top-up berhasil")).toBeTruthy();
    expect(screen.getByText("Rp 50.000")).toBeTruthy();
    expect(screen.getByText("Rp 150.000,50")).toBeTruthy();
    expect(screen.getByText("1 Des 2026, 10.15 WIB")).toBeTruthy();
    expect(
      screen.getByText("Saldo langsung bertambah tanpa pembayaran sungguhan."),
    ).toBeTruthy();
    expect(seen).toHaveLength(1);
    expect(seen[0]!.body).toEqual({ amount: "50000" });
    expect(seen[0]!.key).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-/);
    expect(queryClient.getQueryState(walletKeys.balance())?.isInvalidated).toBe(
      true,
    );
  });

  it("jawaban diputar ulang: struk memberi tahu saldo tidak ditambah dua kali", async () => {
    api.routes[SIMULATED] = () =>
      json(201, receipt, { "Idempotent-Replayed": "true" });
    await openAt("/user/topup?via=simulated");

    await submit("50000", "Top-up simulasi");

    expect(
      await screen.findByText(
        "Ini hasil kiriman sebelumnya; saldo tidak ditambah dua kali.",
      ),
    ).toBeTruthy();
  });

  it("503 lalu kirim ulang nominal sama: key sama (tidak diproses dua kali)", async () => {
    const seen = record(SIMULATED, (n) =>
      n === 1
        ? apiErr(503, ErrorCode.ServiceUnavailable, { "Retry-After": "5" })
        : json(201, receipt),
    );
    await openAt("/user/topup?via=simulated");

    await submit("50000", "Top-up simulasi");
    await screen.findByText(`pesan ${ErrorCode.ServiceUnavailable}`);
    fireEvent.click(screen.getByRole("button", { name: "Top-up simulasi" }));

    await screen.findByText("Top-up berhasil");
    expect(seen.map((s) => s.key)).toEqual([seen[0]!.key, seen[0]!.key]);
  });

  it("422 lalu kirim ulang: key baru (422 tersimpan untuk key lama)", async () => {
    const seen = record(SIMULATED, (n) =>
      n === 1
        ? apiErr(422, ErrorCode.BalanceLimitExceeded)
        : json(201, receipt),
    );
    await openAt("/user/topup?via=simulated");

    await submit("50000", "Top-up simulasi");
    await screen.findByText(`pesan ${ErrorCode.BalanceLimitExceeded}`);
    fireEvent.click(screen.getByRole("button", { name: "Top-up simulasi" }));

    await screen.findByText("Top-up berhasil");
    expect(seen[1]!.key).not.toBe(seen[0]!.key);
  });

  it("Top-up lagi: form kosong, kiriman berikutnya memakai key baru", async () => {
    const seen = record(SIMULATED, () => json(201, receipt));
    await openAt("/user/topup?via=simulated");

    await submit("50000", "Top-up simulasi");
    fireEvent.click(await screen.findByRole("button", { name: "Top-up lagi" }));
    expect(((await amountInput()) as HTMLInputElement).value).toBe("");
    await submit("50000", "Top-up simulasi");

    await screen.findByText("Top-up berhasil");
    expect(seen).toHaveLength(2);
    expect(seen[1]!.key).not.toBe(seen[0]!.key);
  });

  it("selama request berjalan tombol terkunci: klik ganda tidak mengirim dua kali", async () => {
    const hold = gate();
    const seen = record(SIMULATED, () => json(201, receipt));
    const inner = api.routes[SIMULATED]!;
    api.routes[SIMULATED] = async (req) => {
      await hold.opened;
      return inner(req);
    };
    await openAt("/user/topup?via=simulated");

    await submit("50000", "Top-up simulasi");
    const busy = await screen.findByRole("button", { name: "Memproses..." });
    fireEvent.click(busy);
    expect(busy.hasAttribute("disabled")).toBe(true);

    await act(async () => {
      hold.release();
      await hold.opened;
    });
    await screen.findByText("Top-up berhasil");
    expect(seen).toHaveLength(1);
  });

  it("Kembali ke dashboard membuka /user", async () => {
    api.routes[SIMULATED] = () => json(201, receipt);
    api.routes["/api/v1/wallet"] = () =>
      json(200, { id: "w-1", balance: "150000.50", currency: "IDR" });
    api.routes["/api/v1/wallet/transactions"] = () =>
      json(200, { data: [], next_cursor: null });
    const { router } = await openAt("/user/topup?via=simulated");

    await submit("50000", "Top-up simulasi");
    fireEvent.click(
      await screen.findByRole("link", { name: "Kembali ke dashboard" }),
    );

    await screen.findByRole("heading", { name: "Dashboard User" });
    expect(router.state.location.pathname).toBe("/user");
  });
});
