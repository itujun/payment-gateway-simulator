// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type { MerchantRegistration } from "@/lib/auth-api";
import { getSession } from "@/lib/session";
import { routes } from "@/routes";
import { apiErr, gate, json, setupFakeApi, tokenBody } from "@/test/fake-api";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const LOGIN = "/api/v1/auth/login";
const REGISTER = "/api/v1/auth/register";
const REGISTER_MERCHANT = "/api/v1/auth/register/merchant";

const API_KEY = "pws_sk_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg";

const registration: MerchantRegistration = {
  user: tokenBody("x", 900, "merchant").user,
  merchant: {
    id: "0193b8a0-0000-7000-8000-000000000002",
    business_name: "TokoKopi",
    api_key_prefix: API_KEY.slice(0, 15),
    created_at: "2026-12-01T00:00:00Z",
  },
  api_key: API_KEY,
};

beforeEach(() => {
  // Belum login: halaman tamu tampil.
  api.routes[REFRESH] = () => apiErr(401, ErrorCode.InvalidRefreshToken);
});

afterEach(() => {
  cleanup();
});

function openAt(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<RouterProvider router={router} />);
  return router;
}

async function openRegister(path = "/register") {
  const router = openAt(path);
  await screen.findByRole("heading", { name: "Daftar akun PayWaySim" });
  return router;
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

function fillAccount(email: string, password: string, confirm = password) {
  type("Email", email);
  type("Password", password);
  type("Konfirmasi password", confirm);
}

const click = (name: string) => {
  fireEvent.click(screen.getByRole("button", { name }));
};

/** `beforeunload` dibatalkan = browser menampilkan "Tinggalkan situs?". */
function leavingIsBlocked() {
  const event = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(event);
  return event.defaultPrevented;
}

describe("register pengguna", () => {
  it("validasi sebelum request: field kosong dan konfirmasi berbeda", async () => {
    await openRegister();
    click("Daftar");
    expect(await screen.findByText("Email wajib diisi")).toBeTruthy();

    fillAccount("budi@example.com", "rahasia123", "rahasia124");
    click("Daftar");
    expect(
      await screen.findByText("Konfirmasi password tidak sama"),
    ).toBeTruthy();
    expect(api.callsTo(REGISTER)).toHaveLength(0);
  });

  it("berhasil: data rapi tanpa konfirmasi, login otomatis, masuk dashboard", async () => {
    api.routes[REGISTER] = () => json(201, tokenBody("x").user);
    api.routes[LOGIN] = () => json(200, tokenBody("tok"));
    const router = await openRegister();
    fillAccount("  Budi@Example.COM ", "rahasia123");
    click("Daftar");

    await screen.findByRole("heading", { name: "Dashboard User" });
    expect(router.state.location.pathname).toBe("/user");
    expect(getSession()?.accessToken).toBe("tok");
    const body = { email: "budi@example.com", password: "rahasia123" };
    expect(await api.callsTo(REGISTER)[0].json()).toEqual(body);
    expect(await api.callsTo(LOGIN)[0].json()).toEqual(body);
  });

  it("tombol ditahan sampai login otomatis selesai (tidak bisa daftar dua kali)", async () => {
    api.routes[REGISTER] = () => json(201, tokenBody("x").user);
    const login = gate();
    api.routes[LOGIN] = async () => {
      await login.opened;
      return json(200, tokenBody("tok"));
    };
    await openRegister();
    fillAccount("budi@example.com", "rahasia123");
    click("Daftar");

    await waitFor(() => {
      expect(api.callsTo(LOGIN)).toHaveLength(1);
    });
    const busy = screen.getByRole("button", { name: "Memproses..." });
    expect(busy.hasAttribute("disabled")).toBe(true);
    login.release();
    await screen.findByRole("heading", { name: "Dashboard User" });
  });

  it("email sudah terdaftar: pesan di bawah field email, tanpa login", async () => {
    api.routes[REGISTER] = () => apiErr(409, ErrorCode.EmailAlreadyExists);
    await openRegister();
    fillAccount("budi@example.com", "rahasia123");
    click("Daftar");

    expect(
      await screen.findByText(`pesan ${ErrorCode.EmailAlreadyExists}`),
    ).toBeTruthy();
    expect(screen.getByLabelText("Email").getAttribute("aria-invalid")).toBe(
      "true",
    );
    // Bukan error seluruh form: tidak ada FormAlert di atas (pesan field juga role="alert").
    expect(document.querySelector('[data-slot="alert"]')).toBe(null);
    expect(api.callsTo(LOGIN)).toHaveLength(0);
  });

  it("error server lain tampil di atas form", async () => {
    api.routes[REGISTER] = () => apiErr(500, ErrorCode.InternalError);
    await openRegister();
    fillAccount("budi@example.com", "rahasia123");
    click("Daftar");

    expect(
      await screen.findByText(`pesan ${ErrorCode.InternalError}`),
    ).toBeTruthy();
    expect(screen.getByLabelText("Email").getAttribute("aria-invalid")).toBe(
      "false",
    );
  });

  it("register kena 429: hitung mundur, tombol ditahan", async () => {
    api.routes[REGISTER] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "360" });
    await openRegister();
    fillAccount("budi@example.com", "rahasia123");
    click("Daftar");

    expect(await screen.findByText("Coba lagi dalam 360 detik.")).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "Daftar" }).hasAttribute("disabled"),
    ).toBe(true);
  });

  it("login otomatis gagal: ke /login dengan email terisi dan kabar akun dibuat", async () => {
    api.routes[REGISTER] = () => json(201, tokenBody("x").user);
    api.routes[LOGIN] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "180" });
    const router = await openRegister();
    fillAccount("budi@example.com", "rahasia123");
    click("Daftar");

    expect(
      await screen.findByText("Akun berhasil dibuat. Silakan masuk."),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/login");
    expect(screen.getByLabelText<HTMLInputElement>("Email").value).toBe(
      "budi@example.com",
    );
    // Password tidak pernah ikut state navigasi.
    expect(screen.getByLabelText<HTMLInputElement>("Password").value).toBe("");
    expect(getSession()).toBeNull();
  });
});

describe("register merchant", () => {
  async function registerAsMerchant(path = "/register?as=merchant") {
    api.routes[REGISTER_MERCHANT] = () => json(201, registration);
    const router = await openRegister(path);
    type("Nama bisnis", "  TokoKopi ");
    fillAccount("Toko@Example.com", "rahasia123");
    click("Daftar sebagai merchant");
    await screen.findByRole("heading", { name: "Akun merchant dibuat" });
    return router;
  }

  it("tab merchant lewat ?as=merchant, berganti tab mengubah URL", async () => {
    const router = await openRegister();
    expect(screen.queryByLabelText("Nama bisnis")).toBe(null);

    fireEvent.mouseDown(screen.getByRole("tab", { name: "Merchant" }));
    expect(await screen.findByLabelText("Nama bisnis")).toBeTruthy();
    expect(router.state.location.search).toBe("?as=merchant");
  });

  it("API key tampil sekali; login baru setelah centang 'sudah disimpan'", async () => {
    api.routes[LOGIN] = () => json(200, tokenBody("tok", 900, "merchant"));
    const router = await registerAsMerchant();

    expect(await api.callsTo(REGISTER_MERCHANT)[0].json()).toEqual({
      email: "toko@example.com",
      password: "rahasia123",
      business_name: "TokoKopi",
    });
    expect(screen.getByLabelText<HTMLInputElement>("API key").value).toBe(
      API_KEY,
    );
    // Belum login: kalau sesi sudah ada, PublicOnly langsung mengalihkan dan key hilang.
    expect(api.callsTo(LOGIN)).toHaveLength(0);
    expect(getSession()).toBeNull();
    const next = screen.getByRole("button", { name: "Lanjut ke dashboard" });
    expect(next.hasAttribute("disabled")).toBe(true);
    expect(leavingIsBlocked()).toBe(true);

    fireEvent.click(screen.getByRole("checkbox"));
    expect(next.hasAttribute("disabled")).toBe(false);
    expect(leavingIsBlocked()).toBe(false);

    fireEvent.click(next);
    await screen.findByRole("heading", { name: "Dashboard Merchant" });
    expect(router.state.location.pathname).toBe("/merchant");
    expect(await api.callsTo(LOGIN)[0].json()).toEqual({
      email: "toko@example.com",
      password: "rahasia123",
    });
  });

  it("login otomatis gagal setelah centang: ke /login dengan email terisi", async () => {
    api.routes[LOGIN] = () => apiErr(503, ErrorCode.ServiceUnavailable);
    const router = await registerAsMerchant();
    fireEvent.click(screen.getByRole("checkbox"));
    click("Lanjut ke dashboard");

    expect(
      await screen.findByText("Akun berhasil dibuat. Silakan masuk."),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/login");
    expect(screen.getByLabelText<HTMLInputElement>("Email").value).toBe(
      "toko@example.com",
    );
  });

  it("email sudah terdaftar: pesan di field email, tanpa layar API key", async () => {
    api.routes[REGISTER_MERCHANT] = () =>
      apiErr(409, ErrorCode.EmailAlreadyExists);
    await openRegister("/register?as=merchant");
    type("Nama bisnis", "TokoKopi");
    fillAccount("toko@example.com", "rahasia123");
    click("Daftar sebagai merchant");

    expect(
      await screen.findByText(`pesan ${ErrorCode.EmailAlreadyExists}`),
    ).toBeTruthy();
    expect(screen.queryByText("Simpan API key sekarang")).toBe(null);
  });
});

describe("tautan login ⇄ register", () => {
  it("halaman asal ikut lewat 'Daftar' dan ganti tab, lalu dipakai setelah login", async () => {
    api.routes[LOGIN] = () => json(200, tokenBody("tok", 900, "merchant"));
    const router = openAt("/merchant?tab=webhook");
    await screen.findByRole("heading", { name: "Masuk ke PayWaySim" });

    fireEvent.click(screen.getByRole("link", { name: "Daftar" }));
    await screen.findByRole("heading", { name: "Daftar akun PayWaySim" });
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Merchant" }));
    await screen.findByLabelText("Nama bisnis");

    api.routes[REGISTER_MERCHANT] = () => json(201, registration);
    type("Nama bisnis", "TokoKopi");
    fillAccount("toko@example.com", "rahasia123");
    click("Daftar sebagai merchant");
    fireEvent.click(await screen.findByRole("checkbox"));
    click("Lanjut ke dashboard");

    await waitFor(() => {
      expect(router.state.location.search).toBe("?tab=webhook");
    });
    expect(router.state.location.pathname).toBe("/merchant");
  });

  it("'Masuk' di halaman register kembali ke /login", async () => {
    const router = await openRegister();
    fireEvent.click(screen.getByRole("link", { name: "Masuk" }));

    await screen.findByRole("heading", { name: "Masuk ke PayWaySim" });
    expect(router.state.location.pathname).toBe("/login");
    expect(screen.queryByText("Akun berhasil dibuat. Silakan masuk.")).toBe(
      null,
    );
  });

  it("sudah login: /register langsung ke dashboard", async () => {
    api.routes[REFRESH] = () => json(200, tokenBody("tok"));
    const router = openAt("/register");

    await screen.findByRole("heading", { name: "Dashboard User" });
    expect(router.state.location.pathname).toBe("/user");
  });
});
