// @vitest-environment jsdom
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type { CreatedPayment, MerchantProfile } from "@/lib/merchant-api";
import { isUuid } from "@/lib/uuid";
import { apiErr, bearer, json, setupFakeApi, tokenBody } from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const PROFILE = "/api/v1/merchant/profile";
const PAYMENTS = "/api/v1/merchant/payments";
const HOOK = "https://toko.example/webhook";
const PAY_ID = "0193b8a0-0000-7000-8000-00000000eeee";

function profile(callbackURL: string | null): MerchantProfile {
  return {
    merchant_id: "0193b8a0-0000-7000-8000-00000000bbbb",
    business_name: "Toko Kopi",
    callback_url: callbackURL,
    api_key_prefix: "pws_sk_AbCdEfGh",
    balance: "0.00",
    currency: "IDR",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  };
}

const created: CreatedPayment = {
  payment_id: PAY_ID,
  merchant_id: "0193b8a0-0000-7000-8000-00000000bbbb",
  amount: "25000.50",
  currency: "IDR",
  description: "Kopi susu",
  callback_url: HOOK,
  status: "pending",
  // 1 Des 2026 03:15 UTC = 10.15 WIB.
  expires_at: "2026-12-01T03:15:00Z",
  created_at: "2026-12-01T02:15:00Z",
  checkout_url: `https://paywaysim.example/pay/${PAY_ID}`,
};

/** Body dan Idempotency-Key setiap POST, dicatat sebelum dijawab. */
let posts: { body: unknown; key: string | null }[] = [];
type Reply = () => Response;
let reply: Reply;

beforeEach(() => {
  posts = [];
  reply = () => json(201, created);
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "merchant"));
  api.routes[PROFILE] = () => json(200, profile(HOOK));
  api.routes[PAYMENTS] = async (req) => {
    if (req.method !== "POST")
      return json(200, { data: [], next_cursor: null });
    posts.push({
      body: await req.json(),
      key: req.headers.get("Idempotency-Key"),
    });
    return reply();
  };
});

afterEach(cleanup);

async function open(path = "/merchant/payments/new") {
  const app = renderApp(path);
  await screen.findByLabelText("Nominal (Rp)");
  return app;
}

function fill(label: string | RegExp, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

function submit() {
  fireEvent.click(screen.getByRole("button", { name: "Buat invoice" }));
}

describe("buat invoice", () => {
  it("dikirim dengan access token + Idempotency-Key; field kosong tidak ikut; hasil berisi tautan bayar", async () => {
    await open();

    fill("Nominal (Rp)", "25.000,5");
    fill("Deskripsi (opsional)", "  Kopi susu ");
    fireEvent.mouseDown(screen.getByRole("radio", { name: "1 jam" }));
    fireEvent.click(screen.getByRole("radio", { name: "1 jam" }));
    submit();

    expect(await screen.findByText("Invoice dibuat")).toBeTruthy();
    expect(posts).toHaveLength(1);
    expect(posts[0].body).toEqual({
      amount: "25000.50",
      description: "Kopi susu",
      expires_in: 3600,
    });
    expect(isUuid(posts[0].key ?? "")).toBe(true);
    expect(bearer(api.callsTo(PAYMENTS)[0])).toBe("Bearer tok");
    expect(screen.getByText(created.checkout_url ?? "")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Salin" })).toBeTruthy();
    expect(screen.getByText("Bagikan tautan bayar ke pelanggan.")).toBeTruthy();
    expect(screen.getByText("1 Des 2026, 10.15 WIB")).toBeTruthy();
  });

  it("bawaan: masa berlaku 24 jam, tanpa deskripsi dan callback", async () => {
    await open();
    expect(
      screen
        .getByRole("radio", { name: "24 jam" })
        .getAttribute("aria-checked"),
    ).toBe("true");

    fill("Nominal (Rp)", "10.000");
    submit();

    await screen.findByText("Invoice dibuat");
    expect(posts[0].body).toEqual({ amount: "10000.00", expires_in: 86400 });
  });

  it("sukses: data merchant dibaca ulang dari server (invalidate merchantKeys.all)", async () => {
    await open();
    const profileCalls = api.callsTo(PROFILE).length;
    fill("Nominal (Rp)", "10.000");
    submit();
    await screen.findByText("Invoice dibuat");

    // Profil masih dipakai halaman ini, jadi langsung diminta ulang.
    await waitFor(() => {
      expect(api.callsTo(PROFILE).length).toBeGreaterThan(profileCalls);
    });
  });

  it("isi salah: ditolak di browser tanpa request", async () => {
    await open();

    submit();

    expect(await screen.findByText("Nominal wajib diisi")).toBeTruthy();
    expect(posts).toHaveLength(0);
  });

  it("Buat invoice lain: form kosong, kiriman berikutnya memakai key baru", async () => {
    await open();
    fill("Nominal (Rp)", "10.000");
    submit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Buat invoice lain" }),
    );

    const amount = (await screen.findByLabelText(
      "Nominal (Rp)",
    )) as HTMLInputElement;
    expect(amount.value).toBe("");
    fill("Nominal (Rp)", "10.000");
    submit();
    await screen.findByText("Invoice dibuat");

    expect(posts).toHaveLength(2);
    expect(posts[1].key).not.toBe(posts[0].key);
  });
});

describe("callback URL", () => {
  it("tanpa callback bawaan: wajib diisi, lalu ikut dikirim", async () => {
    api.routes[PROFILE] = () => json(200, profile(null));
    await open();

    fill("Nominal (Rp)", "10.000");
    submit();
    expect(
      await screen.findByText(
        "Callback URL wajib diisi karena belum ada callback URL bawaan",
      ),
    ).toBeTruthy();
    expect(posts).toHaveLength(0);

    fill("Callback URL", HOOK);
    submit();

    await screen.findByText("Invoice dibuat");
    expect(posts[0].body).toEqual({
      amount: "10000.00",
      callback_url: HOOK,
      expires_in: 86400,
    });
  });

  it("ada callback bawaan: field opsional, bawaan tampil sebagai placeholder", async () => {
    await open();

    const field = screen.getByLabelText(
      "Callback URL (opsional)",
    ) as HTMLInputElement;
    expect(field.placeholder).toBe(HOOK);
  });

  it("CALLBACK_URL_REQUIRED dari server: pesan di field, profil dibaca ulang, key dibuang", async () => {
    reply = () => apiErr(422, ErrorCode.CallbackURLRequired);
    await open();
    const profileCalls = api.callsTo(PROFILE).length;

    fill("Nominal (Rp)", "10.000");
    submit();

    expect(
      await screen.findByText(`pesan ${ErrorCode.CallbackURLRequired}`),
    ).toBeTruthy();
    expect(
      screen
        .getByLabelText("Callback URL (opsional)")
        .getAttribute("aria-invalid"),
    ).toBe("true");
    await waitFor(() => {
      expect(api.callsTo(PROFILE).length).toBeGreaterThan(profileCalls);
    });

    reply = () => json(201, created);
    submit();
    await screen.findByText("Invoice dibuat");
    expect(posts[1].key).not.toBe(posts[0].key);
  });
});

describe("kiriman ulang", () => {
  it("503: isi sama dikirim ulang dengan key sama; jawaban replay dikabarkan", async () => {
    reply = () =>
      apiErr(503, ErrorCode.ServiceUnavailable, { "Retry-After": "5" });
    await open();
    fill("Nominal (Rp)", "10.000");
    submit();

    expect(await screen.findByText(/Aman dikirim ulang/)).toBeTruthy();

    reply = () => json(201, created, { "Idempotent-Replayed": "true" });
    submit();

    expect(
      await screen.findByText(
        "Ini invoice dari kiriman sebelumnya; tidak ada invoice ganda.",
      ),
    ).toBeTruthy();
    expect(posts).toHaveLength(2);
    expect(posts[1].key).toBe(posts[0].key);
  });

  it("503 lalu isi diubah: key baru", async () => {
    reply = () =>
      apiErr(503, ErrorCode.ServiceUnavailable, { "Retry-After": "5" });
    await open();
    fill("Nominal (Rp)", "10.000");
    submit();
    await screen.findByText(/Aman dikirim ulang/);

    fill("Nominal (Rp)", "20.000");
    submit();
    await waitFor(() => {
      expect(posts).toHaveLength(2);
    });

    expect(posts[1].key).not.toBe(posts[0].key);
  });

  it("VALIDATION_ERROR dari server: pesan di atas form, tanpa catatan aman dikirim ulang", async () => {
    reply = () => apiErr(400, ErrorCode.ValidationError);
    await open();
    fill("Nominal (Rp)", "10.000");
    submit();

    expect(
      await screen.findByText(`pesan ${ErrorCode.ValidationError}`),
    ).toBeTruthy();
    expect(screen.queryByText(/Aman dikirim ulang/)).toBeNull();
  });

  it("429: hitung mundur, tombol ditahan", async () => {
    reply = () => apiErr(429, ErrorCode.RateLimited, { "Retry-After": "20" });
    await open();
    fill("Nominal (Rp)", "10.000");
    submit();

    expect(await screen.findByText("Coba lagi dalam 20 detik.")).toBeTruthy();
    expect(
      (
        screen.getByRole("button", {
          name: "Buat invoice",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
  });
});

describe("jalan masuk", () => {
  it("tombol Buat invoice di dashboard membuka halaman ini", async () => {
    const { router } = renderApp("/merchant");
    await screen.findByRole("heading", { name: "Dashboard Merchant" });

    fireEvent.click(screen.getAllByRole("link", { name: "Buat invoice" })[0]);

    expect(
      await screen.findByRole("heading", { name: "Buat invoice" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/merchant/payments/new");
  });

  it("profil gagal dimuat: pesan + Coba lagi, form tidak tampil", async () => {
    api.routes[PROFILE] = () => apiErr(500, ErrorCode.InternalError);
    renderApp("/merchant/payments/new");

    expect(
      await screen.findByText("Profil merchant gagal dimuat"),
    ).toBeTruthy();
    expect(screen.queryByLabelText("Nominal (Rp)")).toBeNull();
  });
});
