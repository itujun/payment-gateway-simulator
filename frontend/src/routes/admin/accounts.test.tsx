// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import type { AdminAccount } from "@/lib/admin-api";
import { ErrorCode } from "@/lib/api-error";
import { formatIDR } from "@/lib/money";
import type { Money } from "@/lib/money";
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
const USERS = "/api/v1/admin/users";
const BUDI = "0193b8a0-0000-7000-8000-000000000001";
const TOKO = "0193b8a0-0000-7000-8000-000000000002";
const ADMIN = "0193b8a0-0000-7000-8000-000000000003";
const status = (id: string) => `${USERS}/${id}/status`;
// getByText merapikan spasi di teks halaman (NBSP jadi spasi biasa), tidak di teks pencarian.
const rp = (m: Money) => formatIDR(m).replace(/\s/g, " ");

const base = {
  is_active: true,
  created_at: "2026-12-01T02:00:00Z",
  updated_at: "2026-12-01T02:00:00Z",
  wallet: null,
  merchant: null,
};
const accounts: AdminAccount[] = [
  {
    ...base,
    id: BUDI,
    email: "budi@example.com",
    role: "user",
    wallet: {
      id: "0193b8a0-0000-7000-8000-00000000aaaa",
      balance: "150000.00",
      currency: "IDR",
    },
  },
  {
    ...base,
    id: TOKO,
    email: "toko@example.com",
    role: "merchant",
    is_active: false,
    merchant: {
      id: "0193b8a0-0000-7000-8000-00000000bbbb",
      business_name: "Toko Kopi",
      balance: "25000.50",
      currency: "IDR",
    },
  },
  { ...base, id: ADMIN, email: "admin@paywaysim.id", role: "admin" },
];

let patches: { url: string; body: unknown }[];

beforeEach(() => {
  patches = [];
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "admin"));
  api.routes[USERS] = () => json(200, { data: accounts, next_cursor: null });
  for (const a of accounts) {
    api.routes[status(a.id)] = async (req) => {
      const body = (await req.json()) as { is_active: boolean };
      patches.push({ url: new URL(req.url).pathname, body });
      return json(200, {
        id: a.id,
        email: a.email,
        role: a.role,
        is_active: body.is_active,
        updated_at: "2026-12-05T00:00:00Z",
      });
    };
  }
});

afterEach(cleanup);

function row(email: string) {
  return screen.findByRole("listitem", { name: `Akun ${email}` });
}

/** Query string permintaan daftar akun ke-n (0 = pertama). */
function listQuery(n: number) {
  return new URL(api.callsTo(USERS)[n].url).searchParams;
}

describe("daftar akun", () => {
  it("menampilkan role, status, saldo wallet atau merchant; dikirim dengan access token", async () => {
    renderApp("/admin");

    const budi = await row("budi@example.com");
    expect(within(budi).getByText("User")).toBeTruthy();
    expect(within(budi).getByText("Aktif")).toBeTruthy();
    expect(within(budi).getByText(rp("150000.00"))).toBeTruthy();

    const toko = await row("toko@example.com");
    expect(within(toko).getByText("Nonaktif")).toBeTruthy();
    expect(within(toko).getByText(/Toko Kopi/)).toBeTruthy();
    expect(within(toko).getByText(rp("25000.50"))).toBeTruthy();

    expect(listQuery(0).toString()).toBe("limit=20");
    expect(bearer(api.callsTo(USERS)[0])).toBe("Bearer tok");
  });

  it("akun admin tanpa tombol ubah status", async () => {
    renderApp("/admin");

    const admin = await row("admin@paywaysim.id");
    expect(within(admin).queryByRole("button")).toBeNull();
  });
});

describe("filter di URL", () => {
  it("role: URL dan request ikut berubah; klik ulang kembali ke Semua", async () => {
    const { router } = renderApp("/admin");
    await row("budi@example.com");

    fireEvent.mouseDown(screen.getByRole("radio", { name: "Merchant" }));
    fireEvent.click(screen.getByRole("radio", { name: "Merchant" }));

    await waitFor(() => {
      expect(router.state.location.search).toBe("?role=merchant");
    });
    await waitFor(() => {
      expect(listQuery(1).get("role")).toBe("merchant");
    });
  });

  it("cari email: dikirim saat Cari, di-trim dan huruf kecil", async () => {
    const { router } = renderApp("/admin");
    await row("budi@example.com");

    fireEvent.change(screen.getByLabelText("Cari email"), {
      target: { value: "  Toko " },
    });
    // Belum dikirim sebelum Cari ditekan.
    expect(api.callsTo(USERS)).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Cari" }));

    await waitFor(() => {
      expect(router.state.location.search).toBe("?q=Toko");
    });
    await waitFor(() => {
      expect(listQuery(1).get("q")).toBe("toko");
    });
  });

  it("dibuka dari tautan: filter dipakai, role tak dikenal diabaikan, Reset filter menghapusnya", async () => {
    const { router } = renderApp("/admin?role=superuser&q=budi");
    await row("budi@example.com");

    expect(listQuery(0).get("role")).toBeNull();
    expect(listQuery(0).get("q")).toBe("budi");
    expect(
      (screen.getByLabelText("Cari email") as HTMLInputElement).value,
    ).toBe("budi");

    fireEvent.click(screen.getByRole("button", { name: "Reset filter" }));

    await waitFor(() => {
      expect(router.state.location.search).toBe("");
    });
    expect(
      (screen.getByLabelText("Cari email") as HTMLInputElement).value,
    ).toBe("");
  });

  it("hasil kosong dengan filter: pesan + Reset filter", async () => {
    api.routes[USERS] = () => json(200, { data: [], next_cursor: null });
    renderApp("/admin?q=tidakada");

    expect(
      await screen.findByText("Tidak ada akun yang cocok dengan filter ini."),
    ).toBeTruthy();
  });
});

describe("ubah status", () => {
  it("nonaktifkan: konfirmasi dulu, PATCH {is_active:false}, baris diperbarui tanpa membaca ulang daftar", async () => {
    renderApp("/admin");
    const budi = await row("budi@example.com");

    fireEvent.click(within(budi).getByRole("button", { name: "Nonaktifkan" }));
    const confirm = within(budi).getByRole("group", {
      name: "Konfirmasi nonaktifkan budi@example.com",
    });
    expect(patches).toHaveLength(0);
    fireEvent.click(
      within(confirm).getByRole("button", { name: "Ya, nonaktifkan" }),
    );

    expect(await within(budi).findByText("Nonaktif")).toBeTruthy();
    expect(patches).toEqual([
      { url: status(BUDI), body: { is_active: false } },
    ]);
    expect(within(budi).getByRole("button", { name: "Aktifkan" })).toBeTruthy();
    expect(api.callsTo(USERS)).toHaveLength(1);
  });

  it("Batal: tanpa request", async () => {
    renderApp("/admin");
    const budi = await row("budi@example.com");

    fireEvent.click(within(budi).getByRole("button", { name: "Nonaktifkan" }));
    fireEvent.click(within(budi).getByRole("button", { name: "Batal" }));

    expect(within(budi).queryByRole("group")).toBeNull();
    expect(patches).toHaveLength(0);
  });

  it("aktifkan: langsung tanpa konfirmasi", async () => {
    renderApp("/admin");
    const toko = await row("toko@example.com");

    fireEvent.click(within(toko).getByRole("button", { name: "Aktifkan" }));

    expect(await within(toko).findByText("Aktif")).toBeTruthy();
    expect(patches).toEqual([{ url: status(TOKO), body: { is_active: true } }]);
  });

  it("jawaban server ditempel ke daftar filter lain yang sudah ada di cache", async () => {
    const { router } = renderApp("/admin");
    await row("budi@example.com");
    void router.navigate("/admin?role=user");
    await waitFor(() => {
      expect(api.callsTo(USERS)).toHaveLength(2);
    });
    // Mulai sekarang server lambat dan masih menjawab data lama: yang tampil pasti dari cache.
    const slow = gate();
    api.routes[USERS] = async () => {
      await slow.opened;
      return json(200, { data: accounts, next_cursor: null });
    };

    const budi = await row("budi@example.com");
    fireEvent.click(within(budi).getByRole("button", { name: "Nonaktifkan" }));
    fireEvent.click(
      within(budi).getByRole("button", { name: "Ya, nonaktifkan" }),
    );
    await within(budi).findByText("Nonaktif");

    void router.navigate("/admin");
    await waitFor(() => {
      expect(router.state.location.search).toBe("");
    });
    const again = await row("budi@example.com");
    expect(within(again).getByText("Nonaktif")).toBeTruthy();
    slow.release();
  });

  it("USER_NOT_FOUND: pesan tampil dan daftar dibaca ulang", async () => {
    api.routes[status(BUDI)] = () => apiErr(404, ErrorCode.UserNotFound);
    renderApp("/admin");
    const budi = await row("budi@example.com");

    fireEvent.click(within(budi).getByRole("button", { name: "Nonaktifkan" }));
    fireEvent.click(
      within(budi).getByRole("button", { name: "Ya, nonaktifkan" }),
    );

    expect(
      await screen.findByText(`pesan ${ErrorCode.UserNotFound}`),
    ).toBeTruthy();
    await waitFor(() => {
      expect(api.callsTo(USERS).length).toBeGreaterThan(1);
    });
  });

  it("error lain (429): pesan tampil, daftar tidak dibaca ulang", async () => {
    api.routes[status(BUDI)] = () =>
      apiErr(429, ErrorCode.RateLimited, { "Retry-After": "10" });
    renderApp("/admin");
    const budi = await row("budi@example.com");

    fireEvent.click(within(budi).getByRole("button", { name: "Nonaktifkan" }));
    fireEvent.click(
      within(budi).getByRole("button", { name: "Ya, nonaktifkan" }),
    );

    expect(
      await screen.findByText(`pesan ${ErrorCode.RateLimited}`),
    ).toBeTruthy();
    expect(api.callsTo(USERS)).toHaveLength(1);
    expect(within(budi).getByText("Aktif")).toBeTruthy();
  });
});
