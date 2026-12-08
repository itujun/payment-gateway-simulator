// @vitest-environment jsdom
import { focusManager } from "@tanstack/react-query";
import { act, cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import {
  apiErr,
  bearer,
  gate,
  json,
  setupFakeApi,
  tokenBody,
} from "@/test/fake-api";
import { renderApp } from "@/test/render-app";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const PROFILE = "/api/v1/merchant/profile";
const PAYMENTS = "/api/v1/merchant/payments";
const CALLBACK = "/api/v1/merchant/callback-url";
const SECRET = "/api/v1/merchant/webhook-secret";
const HOOK = "https://toko.example/webhook";
const WHSEC = "whsec_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfG";

function profile(callbackURL: string | null) {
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

beforeEach(() => {
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "merchant"));
  api.routes[PROFILE] = () => json(200, profile(null));
  api.routes[PAYMENTS] = () => json(200, { data: [], next_cursor: null });
});

afterEach(() => {
  cleanup();
  focusManager.setFocused(undefined);
});

async function open() {
  renderApp("/merchant");
  return (await screen.findByLabelText("Callback URL")) as HTMLInputElement;
}

const saveButton = () =>
  screen.getByRole("button", { name: "Simpan" }) as HTMLButtonElement;

function type(input: HTMLInputElement, value: string) {
  fireEvent.change(input, { target: { value } });
}

describe("callback URL", () => {
  it("belum diatur: field kosong, keterangan wajib per invoice, Simpan mati", async () => {
    const input = await open();

    expect(input.value).toBe("");
    expect(screen.getByText(/Belum diatur/)).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  it("sudah diatur: nilainya terisi", async () => {
    api.routes[PROFILE] = () => json(200, profile(HOOK));
    const input = await open();

    expect(input.value).toBe(HOOK);
    expect(screen.getByText(/Invoice lama tetap memakai URL/)).toBeTruthy();
  });

  it("simpan: PATCH callback_url, profil dari jawaban server tanpa GET ulang", async () => {
    let sent: unknown;
    api.routes[CALLBACK] = async (req) => {
      sent = await req.json();
      return json(200, profile(HOOK));
    };
    const input = await open();
    const profileCalls = api.callsTo(PROFILE).length;

    type(input, HOOK);
    fireEvent.click(saveButton());

    expect(await screen.findByText("Callback URL tersimpan")).toBeTruthy();
    const [req] = api.callsTo(CALLBACK);
    expect(req.method).toBe("PATCH");
    expect(bearer(req)).toBe("Bearer tok");
    expect(sent).toEqual({ callback_url: HOOK });
    expect(input.value).toBe(HOOK);
    expect(saveButton().disabled).toBe(true);
    expect(screen.getByText(/Invoice lama tetap memakai URL/)).toBeTruthy();
    expect(api.callsTo(PROFILE)).toHaveLength(profileCalls);
  });

  it("diubah lagi setelah tersimpan: pesan tersimpan hilang, Simpan menyala", async () => {
    api.routes[CALLBACK] = () => json(200, profile(HOOK));
    const input = await open();
    type(input, HOOK);
    fireEvent.click(saveButton());
    await screen.findByText("Callback URL tersimpan");

    type(input, `${HOOK}/v2`);

    expect(screen.queryByText("Callback URL tersimpan")).toBeNull();
    expect(saveButton().disabled).toBe(false);
  });

  it("bentuk salah: ditolak di browser tanpa request", async () => {
    const input = await open();

    type(input, "toko.example/webhook");
    fireEvent.click(saveButton());

    expect(await screen.findByText(/Masukkan URL lengkap/)).toBeTruthy();
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(api.callsTo(CALLBACK)).toHaveLength(0);
  });

  it("VALIDATION_ERROR dari server (mis. wajib https) tampil di bawah field", async () => {
    api.routes[CALLBACK] = () => apiErr(400, ErrorCode.ValidationError);
    const input = await open();

    type(input, "http://toko.example/webhook");
    fireEvent.click(saveButton());

    expect(
      await screen.findByText(`pesan ${ErrorCode.ValidationError}`),
    ).toBeTruthy();
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(screen.queryByText("Callback URL tersimpan")).toBeNull();
  });

  it("429: hitung mundur dan Simpan ditahan", async () => {
    api.routes[CALLBACK] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "30" });
    const input = await open();

    type(input, HOOK);
    fireEvent.click(saveButton());

    expect(await screen.findByText("Coba lagi dalam 30 detik.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  it("callback URL berubah dari luar (profil dibaca ulang): isi form ikut berganti", async () => {
    const input = await open();

    api.routes[PROFILE] = () => json(200, profile(HOOK));
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });

    expect(await screen.findByDisplayValue(HOOK)).toBe(input);
  });

  it("yang sedang diketik user tidak ditimpa profil yang dibaca ulang", async () => {
    const input = await open();
    type(input, "https://sedang.diketik/hook");

    api.routes[PROFILE] = () => json(200, profile(HOOK));
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });
    await screen.findByText(/Invoice lama tetap memakai URL/);

    expect(input.value).toBe("https://sedang.diketik/hook");
  });
});

describe("webhook secret", () => {
  const revealButton = () =>
    screen.getByRole("button", { name: "Tampilkan secret" });

  it("tidak diminta saat halaman dibuka", async () => {
    await open();

    expect(revealButton()).toBeTruthy();
    expect(api.callsTo(SECRET)).toHaveLength(0);
  });

  it("Tampilkan → diminta dengan access token, bisa disalin; Sembunyikan membuangnya", async () => {
    const pending = gate();
    api.routes[SECRET] = async () => {
      await pending.opened;
      return json(200, { webhook_secret: WHSEC });
    };
    await open();

    fireEvent.click(revealButton());
    const busy = await screen.findByRole("button", { name: "Membuka..." });
    expect((busy as HTMLButtonElement).disabled).toBe(true);
    pending.release();

    const field = (await screen.findByLabelText(
      "Webhook secret",
    )) as HTMLInputElement;
    expect(field.value).toBe(WHSEC);
    expect(bearer(api.callsTo(SECRET)[0])).toBe("Bearer tok");
    expect(screen.getByRole("button", { name: "Salin" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Sembunyikan" }));

    expect(
      await screen.findByRole("button", { name: "Tampilkan secret" }),
    ).toBeTruthy();
    expect(screen.queryByDisplayValue(WHSEC)).toBeNull();
  });

  it("dibuka lagi setelah disembunyikan: diminta ulang ke server", async () => {
    api.routes[SECRET] = () => json(200, { webhook_secret: WHSEC });
    await open();

    fireEvent.click(revealButton());
    await screen.findByDisplayValue(WHSEC);
    fireEvent.click(screen.getByRole("button", { name: "Sembunyikan" }));
    fireEvent.click(
      await screen.findByRole("button", { name: "Tampilkan secret" }),
    );
    await screen.findByDisplayValue(WHSEC);

    expect(api.callsTo(SECRET)).toHaveLength(2);
  });

  it("gagal: pesan server, tombol Tampilkan tetap ada", async () => {
    api.routes[SECRET] = () => apiErr(429, ErrorCode.RateLimited);
    await open();

    fireEvent.click(revealButton());

    expect(
      await screen.findByText(`pesan ${ErrorCode.RateLimited}`),
    ).toBeTruthy();
    expect(revealButton()).toBeTruthy();
  });
});

it("profil gagal dimuat: kartu webhook disembunyikan, error cukup sekali", async () => {
  api.routes[PROFILE] = () => apiErr(500, ErrorCode.InternalError);
  renderApp("/merchant");

  expect(await screen.findByText("Profil merchant gagal dimuat")).toBeTruthy();
  expect(screen.queryByText("Webhook")).toBeNull();
  expect(screen.getAllByRole("button", { name: "Coba lagi" })).toHaveLength(1);
});
