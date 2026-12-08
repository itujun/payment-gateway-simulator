// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { apiErr, gate, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const WALLET = "/api/v1/wallet";
const TRANSFER = "/api/v1/wallet/transfer";
const OWN = "0193b8a0-0000-7000-8000-00000000000a";
const OTHER = "0193b8a0-0000-7000-8000-00000000000b";

const receipt = {
  reference_id: "5b2f0c3e-8d1a-5f4e-9c7b-000000000001",
  from_wallet_id: OWN,
  to_wallet_id: OTHER,
  amount: "50000.50",
  balance_after: "49999.50",
  currency: "IDR",
  created_at: "2026-12-01T03:15:00Z",
};

/** Body JSON dan Idempotency-Key setiap request transfer, dicatat sebelum dijawab. */
function record(respond: (n: number) => Response) {
  const seen: { body: unknown; key: string | null }[] = [];
  api.routes[TRANSFER] = async (req) => {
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
  api.routes[WALLET] = () =>
    json(200, { id: OWN, balance: "100000.00", currency: "IDR" });
});

afterEach(cleanup);

async function open() {
  const app = renderApp("/user/transfer");
  await screen.findByRole("heading", { name: "Transfer" });
  return app;
}

const recipientInput = () => screen.findByLabelText("Nomor wallet tujuan");
const amountInput = () => screen.findByLabelText("Nominal (Rp)");

/** Langkah 1: isi form lalu Lanjut. */
async function fill(to: string, amount: string) {
  fireEvent.change(await recipientInput(), { target: { value: to } });
  fireEvent.change(await amountInput(), { target: { value: amount } });
  fireEvent.click(screen.getByRole("button", { name: "Lanjut" }));
}

/** Langkah 2: tombol Kirim di ringkasan (namanya memuat nominal). */
const sendButton = () => screen.findByRole("button", { name: /^Kirim/ });

describe("langkah isi form", () => {
  it("saldo dari GET /wallet tampil sebagai keterangan nominal", async () => {
    await open();
    expect(await screen.findByText(/Saldo kamu Rp\s100\.000\./)).toBeTruthy();
  });

  it("wallet sendiri ditolak di browser, tanpa request", async () => {
    await open();
    await screen.findByText(/Saldo kamu/);

    await fill(OWN.toUpperCase(), "50000");

    const message = await screen.findByText(
      "Tidak bisa transfer ke wallet sendiri",
    );
    expect(message.closest("[data-slot=field]")).toBeTruthy();
    expect(api.callsTo(TRANSFER)).toHaveLength(0);
  });

  it("nomor wallet dan nominal salah ditolak di browser", async () => {
    await open();

    await fill("budi@example.com", "50000.50");

    expect(
      await screen.findByText(
        "Nomor wallet tidak valid. Salin dari dashboard penerima.",
      ),
    ).toBeTruthy();
    expect(
      screen.getByText(
        "Format nominal tidak valid, contoh: 50.000 atau 50.000,50",
      ),
    ).toBeTruthy();
    expect(api.callsTo(TRANSFER)).toHaveLength(0);
  });
});

describe("ringkasan dan kirim", () => {
  it("Lanjut belum mengirim apa pun; Ubah kembali dengan isi form utuh", async () => {
    await open();

    await fill(OTHER, "50.000,50");

    expect(await screen.findByText("Periksa sebelum mengirim")).toBeTruthy();
    expect(screen.getByText(OTHER)).toBeTruthy();
    expect((await sendButton()).textContent).toMatch(/^Kirim Rp\s50\.000,50$/);
    expect(api.callsTo(TRANSFER)).toHaveLength(0);

    fireEvent.click(screen.getByRole("button", { name: "Ubah" }));
    expect(((await recipientInput()) as HTMLInputElement).value).toBe(OTHER);
    expect(((await amountInput()) as HTMLInputElement).value).toBe("50.000,50");
  });

  it("sukses: body kanonik + Idempotency-Key, struk tampil, saldo dibaca ulang", async () => {
    const seen = record(() => json(201, receipt));
    await open();
    await screen.findByText(/Saldo kamu/);

    await fill(` ${OTHER.toUpperCase()} `, "50.000,5");
    fireEvent.click(await sendButton());

    expect(await screen.findByText("Transfer berhasil")).toBeTruthy();
    expect(screen.getByText("Uang sudah masuk ke wallet tujuan.")).toBeTruthy();
    expect(screen.getByText("Rp 49.999,50")).toBeTruthy();
    expect(screen.getByText("1 Des 2026, 10.15 WIB")).toBeTruthy();
    expect(seen).toHaveLength(1);
    expect(seen[0]!.body).toEqual({ to_wallet_id: OTHER, amount: "50000.50" });
    expect(seen[0]!.key).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-/);
    // Halaman ini memakai query saldo, jadi invalidate langsung meminta ulang GET /wallet.
    await waitFor(() => {
      expect(api.callsTo(WALLET)).toHaveLength(2);
    });
  });

  it("jawaban diputar ulang: struk memberi tahu uang tidak dikirim dua kali", async () => {
    api.routes[TRANSFER] = () =>
      json(201, receipt, { "Idempotent-Replayed": "true" });
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());

    expect(
      await screen.findByText(
        "Ini hasil kiriman sebelumnya; uang tidak dikirim dua kali.",
      ),
    ).toBeTruthy();
  });

  it("503 lalu Kirim lagi dari ringkasan: key sama, ada catatan aman dikirim ulang", async () => {
    const seen = record((n) =>
      n === 1
        ? apiErr(503, ErrorCode.ServiceUnavailable, { "Retry-After": "5" })
        : json(201, receipt),
    );
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());
    await screen.findByText(`pesan ${ErrorCode.ServiceUnavailable}`);
    expect(
      screen.getByText(
        "Aman dikirim ulang: transfer yang sama tidak akan diproses dua kali.",
      ),
    ).toBeTruthy();
    fireEvent.click(await sendButton());

    await screen.findByText("Transfer berhasil");
    expect(seen.map((s) => s.key)).toEqual([seen[0]!.key, seen[0]!.key]);
  });

  it("jaringan putus juga memakai key yang sama saat dikirim ulang", async () => {
    const seen: (string | null)[] = [];
    api.routes[TRANSFER] = (req) => {
      seen.push(req.headers.get("Idempotency-Key"));
      if (seen.length === 1) throw new TypeError("Failed to fetch");
      return json(201, receipt);
    };
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());
    await screen.findByText("Tidak dapat terhubung ke server");
    fireEvent.click(await sendButton());

    await screen.findByText("Transfer berhasil");
    expect(seen).toEqual([seen[0], seen[0]]);
  });

  it("422 saldo kurang: kembali ke form, pesan di bawah nominal; kirim berikutnya key baru", async () => {
    const seen = record((n) =>
      n === 1 ? apiErr(422, ErrorCode.InsufficientBalance) : json(201, receipt),
    );
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());

    const message = await screen.findByText(
      `pesan ${ErrorCode.InsufficientBalance}`,
    );
    expect(message.closest("[data-slot=field]")).toBeTruthy();
    expect(((await amountInput()) as HTMLInputElement).value).toBe("50000");
    // Saldo yang tampil dibaca ulang.
    await waitFor(() => {
      expect(api.callsTo(WALLET).length).toBeGreaterThan(1);
    });

    // Isi sama (mis. setelah top-up): 422 tersimpan untuk key lama, jadi key baru.
    fireEvent.click(screen.getByRole("button", { name: "Lanjut" }));
    fireEvent.click(await sendButton());
    await screen.findByText("Transfer berhasil");
    expect(seen[1]!.key).not.toBe(seen[0]!.key);
  });

  it("404 wallet tujuan tidak ada: kembali ke form, pesan di bawah nomor wallet", async () => {
    api.routes[TRANSFER] = () => apiErr(404, ErrorCode.RecipientNotFound);
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());

    const message = await screen.findByText(
      `pesan ${ErrorCode.RecipientNotFound}`,
    );
    expect(message.closest("[data-slot=field]")).toBeTruthy();
  });

  it("429 di ringkasan: hitung mundur, Kirim ditahan", async () => {
    api.routes[TRANSFER] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "30" });
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());

    expect(await screen.findByText("Coba lagi dalam 30 detik.")).toBeTruthy();
    expect((await sendButton()).hasAttribute("disabled")).toBe(true);
  });

  it("selama request berjalan tombol terkunci: klik ganda tidak mengirim dua kali", async () => {
    const hold = gate();
    const seen = record(() => json(201, receipt));
    const inner = api.routes[TRANSFER]!;
    api.routes[TRANSFER] = async (req) => {
      await hold.opened;
      return inner(req);
    };
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());
    const busy = await screen.findByRole("button", { name: "Mengirim..." });
    fireEvent.click(busy);
    expect(busy.hasAttribute("disabled")).toBe(true);
    expect(
      screen.getByRole("button", { name: "Ubah" }).hasAttribute("disabled"),
    ).toBe(true);

    await act(async () => {
      hold.release();
      await hold.opened;
    });
    await screen.findByText("Transfer berhasil");
    expect(seen).toHaveLength(1);
  });

  it("Transfer lagi: form kosong, kiriman berikutnya memakai key baru", async () => {
    const seen = record(() => json(201, receipt));
    await open();

    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());
    fireEvent.click(
      await screen.findByRole("button", { name: "Transfer lagi" }),
    );
    expect(((await recipientInput()) as HTMLInputElement).value).toBe("");
    await fill(OTHER, "50000");
    fireEvent.click(await sendButton());

    await screen.findByText("Transfer berhasil");
    expect(seen).toHaveLength(2);
    expect(seen[1]!.key).not.toBe(seen[0]!.key);
  });
});
