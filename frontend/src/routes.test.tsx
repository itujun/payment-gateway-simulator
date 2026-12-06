// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { StrictMode } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { getSession } from "@/lib/session";
import type { Role } from "@/lib/session";
import { routes } from "@/routes";
import { apiErr, json, setupFakeApi, tokenBody } from "@/test/fake-api";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const LOGIN = "/api/v1/auth/login";
const LOGOUT = "/api/v1/auth/logout";

afterEach(() => {
  cleanup();
});

/**
 * Membuka app di `path`, seperti user mengetik alamat lalu menekan Enter (sesi kosong).
 * Dibungkus StrictMode seperti main.tsx: effect jalan dua kali, refresh tetap harus satu.
 */
function openAt(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(
    <StrictMode>
      <RouterProvider router={router} />
    </StrictMode>,
  );
  return router;
}

/** Cookie refresh sah milik akun dengan role ini. */
function validCookie(role: Role) {
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, role));
}

function noCookie() {
  api.routes[REFRESH] = () => apiErr(401, ErrorCode.InvalidRefreshToken);
}

describe("pemulihan sesi saat halaman dimuat", () => {
  it.each([
    ["user", "/user", "Dashboard User", "budi@example.com"],
    ["merchant", "/merchant", "Dashboard Merchant", "toko@example.com"],
    ["admin", "/admin", "Dashboard Admin", "admin@paywaysim.id"],
  ] as const)(
    "cookie sah %s: / → %s dengan layout role itu",
    async (role, path, heading, email) => {
      validCookie(role);
      const router = openAt("/");

      expect(
        await screen.findByRole("heading", { name: heading }),
      ).toBeTruthy();
      expect(router.state.location.pathname).toBe(path);
      expect(screen.getByText(email)).toBeTruthy();
      expect(api.callsTo(REFRESH)).toHaveLength(1);
    },
  );

  it("tanpa cookie sah: halaman ber-login → /login", async () => {
    noCookie();
    const router = openAt("/user");

    expect(
      await screen.findByRole("heading", { name: "Masuk ke PayWaySim" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/login");
  });

  it("gagal sementara: layar Coba lagi (bukan login), lalu berhasil setelah dicoba lagi", async () => {
    api.routes[REFRESH] = () => apiErr(503, ErrorCode.ServiceUnavailable);
    const router = openAt("/user");

    fireEvent.click(await screen.findByRole("button", { name: "Coba lagi" }));
    // Belum berubah sebelum server pulih: masih layar coba lagi, bukan login.
    expect(router.state.location.pathname).toBe("/user");

    validCookie("user");
    fireEvent.click(await screen.findByRole("button", { name: "Coba lagi" }));
    expect(
      await screen.findByRole("heading", { name: "Dashboard User" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/user");
  });
});

describe("guard role", () => {
  it("role lain: Akses ditolak di alamat yang sama, dengan tautan ke dashboard sendiri", async () => {
    validCookie("user");
    const router = openAt("/admin");

    expect(
      await screen.findByRole("heading", { name: "Akses ditolak" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/admin");
    const link = screen.getByRole("link", { name: "Ke dashboard" });
    expect(link.getAttribute("href")).toBe("/user");
  });

  it("sudah login membuka /login → dashboard sendiri", async () => {
    validCookie("merchant");
    const router = openAt("/login");

    expect(
      await screen.findByRole("heading", { name: "Dashboard Merchant" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/merchant");
  });

  it("alamat tak dikenal → 404", async () => {
    noCookie();
    openAt("/tidak-ada");

    expect(
      await screen.findByRole("heading", { name: "Halaman tidak ditemukan" }),
    ).toBeTruthy();
  });
});

describe("login", () => {
  async function submitLogin(role: Role) {
    api.routes[LOGIN] = () => json(200, tokenBody("tok", 900, role));
    fireEvent.change(await screen.findByLabelText("Email"), {
      target: { value: "a@example.com" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "rahasia123" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Masuk" }));
  }

  it("kembali ke halaman asal (termasuk query) bila milik role yang sama", async () => {
    noCookie();
    const router = openAt("/user?tab=riwayat");

    await submitLogin("user");

    expect(
      await screen.findByRole("heading", { name: "Dashboard User" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/user");
    expect(router.state.location.search).toBe("?tab=riwayat");
    const [call] = api.callsTo(LOGIN);
    await expect(call!.json()).resolves.toEqual({
      email: "a@example.com",
      password: "rahasia123",
    });
  });

  it("halaman asal milik role lain → dashboard sendiri, bukan Akses ditolak", async () => {
    noCookie();
    const router = openAt("/admin");

    await submitLogin("merchant");

    expect(
      await screen.findByRole("heading", { name: "Dashboard Merchant" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/merchant");
  });

  it("ditolak backend: pesan backend tampil, tetap di /login", async () => {
    noCookie();
    const router = openAt("/login");
    api.routes[LOGIN] = () => apiErr(401, "INVALID_CREDENTIALS");

    fireEvent.change(await screen.findByLabelText("Email"), {
      target: { value: "a@example.com" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "salah" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Masuk" }));

    expect((await screen.findByRole("alert")).textContent).toBe(
      "pesan INVALID_CREDENTIALS",
    );
    expect(router.state.location.pathname).toBe("/login");
    expect(getSession()).toBeNull();
  });
});

describe("keluar", () => {
  it("berhasil: logout dikirim, sesi hilang, kembali ke /login", async () => {
    validCookie("user");
    api.routes[LOGOUT] = () => new Response(null, { status: 204 });
    const router = openAt("/user");

    fireEvent.click(await screen.findByRole("button", { name: "Keluar" }));

    expect(
      await screen.findByRole("heading", { name: "Masuk ke PayWaySim" }),
    ).toBeTruthy();
    expect(router.state.location.pathname).toBe("/login");
    expect(api.callsTo(LOGOUT)).toHaveLength(1);
    expect(getSession()).toBeNull();
  });

  it("server gagal: tetap login dan pesan error tampil", async () => {
    validCookie("user");
    api.routes[LOGOUT] = () => apiErr(500, ErrorCode.InternalError);
    const router = openAt("/user");

    fireEvent.click(await screen.findByRole("button", { name: "Keluar" }));

    expect((await screen.findByRole("alert")).textContent).toBe(
      "pesan INTERNAL_ERROR",
    );
    expect(router.state.location.pathname).toBe("/user");
    expect(getSession()).not.toBeNull();
    expect(
      screen.getByRole("button", { name: "Keluar" }).hasAttribute("disabled"),
    ).toBe(false);
  });
});
