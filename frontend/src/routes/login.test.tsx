// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import { getSession } from "@/lib/session";
import { routes } from "@/routes";
import { apiErr, json, setupFakeApi, tokenBody } from "@/test/fake-api";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";
const LOGIN = "/api/v1/auth/login";

beforeEach(() => {
  // Belum login: refresh saat halaman dimuat ditolak, jadi halaman login tampil.
  api.routes[REFRESH] = () => apiErr(401, ErrorCode.InvalidRefreshToken);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

async function openLogin() {
  const router = createMemoryRouter(routes, { initialEntries: ["/login"] });
  render(<RouterProvider router={router} />);
  await screen.findByRole("heading", { name: "Masuk ke PayWaySim" });
  return router;
}

function fill(email: string, password: string) {
  fireEvent.change(screen.getByLabelText("Email"), {
    target: { value: email },
  });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: password },
  });
}

function submit() {
  fireEvent.click(screen.getByRole("button", { name: "Masuk" }));
}

const passwordInput = () => screen.getByLabelText<HTMLInputElement>("Password");
const submitButton = () => screen.getByRole("button", { name: "Masuk" });

describe("validasi sebelum request", () => {
  it("field kosong: pesan per field, tanpa request login", async () => {
    await openLogin();
    submit();

    expect(await screen.findByText("Email wajib diisi")).toBeTruthy();
    expect(screen.getByText("Password wajib diisi")).toBeTruthy();
    expect(api.callsTo(LOGIN)).toHaveLength(0);
  });

  it("format email salah ditolak tanpa request", async () => {
    await openLogin();
    fill("budi", "rahasia123");
    submit();

    expect(await screen.findByText("Format email tidak valid")).toBeTruthy();
    expect(api.callsTo(LOGIN)).toHaveLength(0);
  });
});

describe("request login", () => {
  it("mengirim email yang sudah dirapikan, lalu masuk ke dashboard", async () => {
    api.routes[LOGIN] = () => json(200, tokenBody("tok"));
    const router = await openLogin();
    fill("  Budi@Example.COM ", "rahasia123");
    submit();

    await screen.findByRole("heading", { name: "Dashboard User" });
    expect(router.state.location.pathname).toBe("/user");
    expect(getSession()?.accessToken).toBe("tok");
    const [req] = api.callsTo(LOGIN);
    expect(await req.json()).toEqual({
      email: "budi@example.com",
      password: "rahasia123",
    });
  });

  it("tombol ditahan selama request berjalan", async () => {
    let release!: () => void;
    api.routes[LOGIN] = () =>
      new Promise((resolve) => {
        release = () => {
          resolve(apiErr(401, ErrorCode.InvalidCredentials));
        };
      });
    await openLogin();
    fill("budi@example.com", "rahasia123");
    submit();

    const busy = await screen.findByRole("button", { name: "Memproses..." });
    expect(busy.hasAttribute("disabled")).toBe(true);
    release();
    await waitFor(() => {
      expect(submitButton().hasAttribute("disabled")).toBe(false);
    });
  });
});

describe("error dari server", () => {
  it("password salah: pesan server tampil, password dikosongkan, email tetap", async () => {
    api.routes[LOGIN] = () => apiErr(401, ErrorCode.InvalidCredentials);
    await openLogin();
    fill("budi@example.com", "salah123");
    submit();

    expect(
      await screen.findByText(`pesan ${ErrorCode.InvalidCredentials}`),
    ).toBeTruthy();
    expect(passwordInput().value).toBe("");
    expect(screen.getByLabelText<HTMLInputElement>("Email").value).toBe(
      "budi@example.com",
    );
    expect(getSession()).toBeNull();
  });

  it("akun nonaktif: pesan server tampil, password tidak dikosongkan", async () => {
    api.routes[LOGIN] = () => apiErr(403, ErrorCode.AccountDisabled);
    await openLogin();
    fill("budi@example.com", "rahasia123");
    submit();

    expect(
      await screen.findByText(`pesan ${ErrorCode.AccountDisabled}`),
    ).toBeTruthy();
    expect(passwordInput().value).toBe("rahasia123");
  });

  it("server tidak bisa dihubungi: pesan jaringan", async () => {
    api.routes[LOGIN] = () => {
      throw new TypeError("Failed to fetch");
    };
    await openLogin();
    fill("budi@example.com", "rahasia123");
    submit();

    expect(
      await screen.findByText("Tidak dapat terhubung ke server"),
    ).toBeTruthy();
  });

  it("pesan error lama hilang saat dikirim ulang dan berhasil", async () => {
    api.routes[LOGIN] = () => apiErr(401, ErrorCode.InvalidCredentials);
    await openLogin();
    fill("budi@example.com", "salah123");
    submit();
    await screen.findByText(`pesan ${ErrorCode.InvalidCredentials}`);

    // Server lambat: pesan lama harus sudah hilang saat request kedua masih berjalan.
    let release!: () => void;
    api.routes[LOGIN] = () =>
      new Promise((resolve) => {
        release = () => {
          resolve(json(200, tokenBody("tok")));
        };
      });
    fill("budi@example.com", "rahasia123");
    submit();
    await screen.findByRole("button", { name: "Memproses..." });
    expect(screen.queryByText(`pesan ${ErrorCode.InvalidCredentials}`)).toBe(
      null,
    );
    release();
    await screen.findByRole("heading", { name: "Dashboard User" });
  });
});

describe("rate limit (429)", () => {
  // Hanya jam dan interval yang dipalsukan: setTimeout tetap asli supaya findBy/waitFor jalan.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
  });

  it("hitung mundur dari Retry-After, tombol ditahan sampai habis", async () => {
    api.routes[LOGIN] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "3" });
    await openLogin();
    fill("budi@example.com", "rahasia123");
    submit();

    expect(await screen.findByText("Coba lagi dalam 3 detik.")).toBeTruthy();
    expect(submitButton().hasAttribute("disabled")).toBe(true);
    // 429 bukan "password salah": password tetap, supaya bisa langsung dikirim ulang.
    expect(passwordInput().value).toBe("rahasia123");

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByText("Coba lagi dalam 2 detik.")).toBeTruthy();

    // Detik dibulatkan ke atas: 0,1 detik tersisa tetap ditahan, supaya tidak dikirim
    // sedikit terlalu cepat lalu ditolak 429 lagi.
    act(() => {
      vi.advanceTimersByTime(1900);
    });
    expect(screen.getByText("Coba lagi dalam 1 detik.")).toBeTruthy();
    expect(submitButton().hasAttribute("disabled")).toBe(true);

    act(() => {
      vi.advanceTimersByTime(100);
    });
    expect(screen.queryByText(/Coba lagi dalam/)).toBe(null);
    expect(submitButton().hasAttribute("disabled")).toBe(false);
  });

  it("tanpa Retry-After: ditahan 60 detik", async () => {
    api.routes[LOGIN] = () => apiErr(429, ErrorCode.RateLimited);
    await openLogin();
    fill("budi@example.com", "rahasia123");
    submit();

    expect(await screen.findByText("Coba lagi dalam 60 detik.")).toBeTruthy();
  });

  it("selama hitung mundur, menekan Enter tidak mengirim request", async () => {
    api.routes[LOGIN] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "5" });
    await openLogin();
    fill("budi@example.com", "rahasia123");
    submit();
    await screen.findByText("Coba lagi dalam 5 detik.");

    fireEvent.submit(submitButton().closest("form")!);
    // Validasi Zod berjalan async: beri waktu sampai onValid sempat dipanggil (bila tidak dijaga,
    // request kedua terkirim di sini).
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(api.callsTo(LOGIN)).toHaveLength(1);
  });
});
