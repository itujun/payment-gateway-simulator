// @vitest-environment jsdom
import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { merchantKeys } from "@/lib/merchant-api";
import type { MerchantProfile } from "@/lib/merchant-api";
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
const ROTATE = "/api/v1/merchant/api-key/rotate";
const NEW_KEY = "pws_sk_NewNewNewIjKlMnOpQrStUvWxYz0123456789AbCdEfG";

const profile: MerchantProfile = {
  merchant_id: "0193b8a0-0000-7000-8000-00000000bbbb",
  business_name: "Toko Kopi",
  callback_url: null,
  api_key_prefix: "pws_sk_AbCdEfGh",
  balance: "0.00",
  currency: "IDR",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

beforeEach(() => {
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "merchant"));
  api.routes[PROFILE] = () => json(200, profile);
  api.routes[PAYMENTS] = () => json(200, { data: [], next_cursor: null });
  api.routes[ROTATE] = () =>
    json(200, { api_key: NEW_KEY, api_key_prefix: "pws_sk_NewNewNe" });
});

afterEach(cleanup);

async function open() {
  const app = renderApp("/merchant");
  await screen.findByText("pws_sk_AbCdEfGh…");
  return app;
}

const click = (name: string) => {
  fireEvent.click(screen.getByRole("button", { name }));
};

describe("kartu API key", () => {
  it("menampilkan prefix key aktif tanpa merotasi apa pun", async () => {
    await open();

    expect(screen.getByLabelText("Prefix key aktif").textContent).toBe(
      "pws_sk_AbCdEfGh…",
    );
    expect(api.callsTo(ROTATE)).toHaveLength(0);
  });

  it("Rotasi meminta konfirmasi dulu; Batal tidak mengirim apa pun", async () => {
    await open();

    click("Rotasi API key");
    expect(screen.getByText("Buat API key baru?")).toBeTruthy();
    expect(api.callsTo(ROTATE)).toHaveLength(0);

    click("Batal");
    expect(screen.queryByText("Buat API key baru?")).toBeNull();
    expect(screen.getByRole("button", { name: "Rotasi API key" })).toBeTruthy();
    expect(api.callsTo(ROTATE)).toHaveLength(0);
  });

  it("dikonfirmasi: POST dengan access token, key baru tampil sekali, prefix di cache diganti", async () => {
    const { queryClient } = await open();
    const profileCalls = api.callsTo(PROFILE).length;

    click("Rotasi API key");
    click("Ya, buat key baru");

    const field = (await screen.findByLabelText("API key")) as HTMLInputElement;
    expect(field.value).toBe(NEW_KEY);
    const [req] = api.callsTo(ROTATE);
    expect(req.method).toBe("POST");
    expect(bearer(req)).toBe("Bearer tok");
    expect(
      queryClient.getQueryData<MerchantProfile>(merchantKeys.profile())
        ?.api_key_prefix,
    ).toBe("pws_sk_NewNewNe");
    expect(api.callsTo(PROFILE)).toHaveLength(profileCalls);
  });

  it("Selesai baru aktif setelah dicentang, lalu key dibuang dan prefix baru tampil", async () => {
    await open();
    click("Rotasi API key");
    click("Ya, buat key baru");
    await screen.findByDisplayValue(NEW_KEY);

    const done = screen.getByRole("button", {
      name: "Selesai",
    }) as HTMLButtonElement;
    expect(done.disabled).toBe(true);
    fireEvent.click(screen.getByRole("checkbox"));
    expect(done.disabled).toBe(false);
    fireEvent.click(done);

    expect(await screen.findByText("pws_sk_NewNewNe…")).toBeTruthy();
    expect(screen.queryByDisplayValue(NEW_KEY)).toBeNull();
    expect(screen.queryByText("Buat API key baru?")).toBeNull();
    expect(api.callsTo(ROTATE)).toHaveLength(1);
  });

  it("selama diproses: tombol konfirmasi dan Batal mati (tidak bisa merotasi dua kali)", async () => {
    const pending = gate();
    api.routes[ROTATE] = async () => {
      await pending.opened;
      return json(200, { api_key: NEW_KEY, api_key_prefix: "pws_sk_NewNewNe" });
    };
    await open();
    click("Rotasi API key");
    click("Ya, buat key baru");

    const busy = (await screen.findByRole("button", {
      name: "Membuat...",
    })) as HTMLButtonElement;
    expect(busy.disabled).toBe(true);
    expect(
      (screen.getByRole("button", { name: "Batal" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);

    pending.release();
    await screen.findByDisplayValue(NEW_KEY);
    expect(api.callsTo(ROTATE)).toHaveLength(1);
  });

  it("gagal: pesan server, prefix lama tetap, tidak di-retry otomatis", async () => {
    api.routes[ROTATE] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "60" });
    await open();
    click("Rotasi API key");
    click("Ya, buat key baru");

    expect(
      await screen.findByText(`pesan ${ErrorCode.RateLimited}`),
    ).toBeTruthy();
    expect(screen.getByText("pws_sk_AbCdEfGh…")).toBeTruthy();
    expect(api.callsTo(ROTATE)).toHaveLength(1);
  });
});
