// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import type { AdminWebhook } from "@/lib/admin-api";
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
const HOOKS = "/api/v1/admin/webhooks";
const MERCHANT = "0193b8a0-0000-7000-8000-00000000bbbb";
const FAILED_ID = "0193b8a0-0000-7000-8000-000000000301";
const DELIVERED_ID = "0193b8a0-0000-7000-8000-000000000302";
const retryPath = (id: string) => `${HOOKS}/${id}/retry`;

const failed: AdminWebhook = {
  id: FAILED_ID,
  merchant_id: MERCHANT,
  merchant_name: "Toko Kopi",
  payment_id: "0193b8a0-0000-7000-8000-00000000cccc",
  event_type: "payment.succeeded",
  target_url: "https://toko.example/webhook",
  status: "failed",
  attempt_count: 5,
  next_retry_at: null,
  last_attempted_at: "2026-12-01T04:00:00Z",
  response_status_code: 500,
  last_error: "merchant answered HTTP 500",
  delivered_at: null,
  created_at: "2026-12-01T03:00:00Z",
};
const delivered: AdminWebhook = {
  ...failed,
  id: DELIVERED_ID,
  event_type: "refund.succeeded",
  status: "delivered",
  attempt_count: 1,
  response_status_code: 200,
  last_error: null,
  delivered_at: "2026-12-01T05:00:00Z",
};

/** Server palsu yang ingat status: kirim ulang mengubah `failed` jadi `retrying`. */
let rows: AdminWebhook[];

beforeEach(() => {
  rows = [{ ...failed }, { ...delivered }];
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "admin"));
  api.routes[HOOKS] = (req) => {
    const status = new URL(req.url).searchParams.get("status");
    return json(200, {
      data: rows.filter((r) => !status || r.status === status),
      next_cursor: null,
    });
  };
  api.routes[retryPath(FAILED_ID)] = () => {
    rows[0] = {
      ...rows[0],
      status: "retrying",
      next_retry_at: "2026-12-05T00:00:00Z",
    };
    return json(200, rows[0]);
  };
});

afterEach(cleanup);

function hookQuery(n: number) {
  return new URL(api.callsTo(HOOKS)[n].url).searchParams;
}

function row(id: string) {
  return screen.findByRole("listitem", { name: `Webhook ${id}` });
}

describe("daftar webhook", () => {
  it("event, status, merchant, tujuan, percobaan, error; dikirim dengan access token", async () => {
    renderApp("/admin/webhooks");

    const item = await row(FAILED_ID);
    expect(within(item).getByText("Event pembayaran")).toBeTruthy();
    expect(within(item).getByText("Gagal")).toBeTruthy();
    expect(within(item).getByText("Toko Kopi")).toBeTruthy();
    expect(within(item).getByText("https://toko.example/webhook")).toBeTruthy();
    expect(
      within(item).getByText("5× dicoba · jawaban terakhir HTTP 500"),
    ).toBeTruthy();
    expect(
      within(item).getByText("Error terakhir: merchant answered HTTP 500"),
    ).toBeTruthy();

    expect(hookQuery(0).toString()).toBe("limit=20");
    expect(bearer(api.callsTo(HOOKS)[0])).toBe("Bearer tok");
  });

  it('event yang belum pernah dicoba ditandai begitu, bukan "0× dicoba"', async () => {
    rows = [
      {
        ...failed,
        status: "pending",
        attempt_count: 0,
        last_attempted_at: null,
        response_status_code: null,
        last_error: null,
      },
    ];
    renderApp("/admin/webhooks");

    const item = await row(FAILED_ID);
    expect(within(item).getByText("Antre")).toBeTruthy();
    expect(within(item).getByText("Belum pernah dicoba")).toBeTruthy();
  });

  it("tombol kirim ulang hanya untuk event gagal", async () => {
    renderApp("/admin/webhooks");

    expect(
      within(await row(FAILED_ID)).getByRole("button", { name: "Kirim ulang" }),
    ).toBeTruthy();
    expect(
      within(await row(DELIVERED_ID)).queryByRole("button", {
        name: "Kirim ulang",
      }),
    ).toBeNull();
  });

  it("Muat ulang membaca daftar terbaru (worker mengubah status di latar)", async () => {
    renderApp("/admin/webhooks");
    await row(FAILED_ID);

    rows[0] = { ...rows[0], status: "delivered", last_error: null };
    fireEvent.click(screen.getByRole("button", { name: "Muat ulang" }));

    const item = await row(FAILED_ID);
    await waitFor(() => {
      expect(within(item).getByText("Terkirim")).toBeTruthy();
    });
  });
});

describe("kirim ulang", () => {
  it("POST retry; baris langsung jadi Dicoba ulang, lalu daftar dibaca ulang", async () => {
    renderApp("/admin/webhooks");
    const item = await row(FAILED_ID);
    // Baca ulang ditahan: badge baru pasti berasal dari jawaban POST, bukan dari GET.
    const slow = gate();
    const original = api.routes[HOOKS];
    api.routes[HOOKS] = async (req) => {
      await slow.opened;
      return original(req);
    };

    fireEvent.click(within(item).getByRole("button", { name: "Kirim ulang" }));

    expect(await within(item).findByText("Dicoba ulang")).toBeTruthy();
    expect(api.callsTo(retryPath(FAILED_ID))[0].method).toBe("POST");
    expect(
      within(item).queryByRole("button", { name: "Kirim ulang" }),
    ).toBeNull();
    await waitFor(() => {
      expect(api.callsTo(HOOKS)).toHaveLength(2);
    });
    slow.release();
  });

  it("di daftar ?status=failed: event yang dikirim ulang keluar dari daftar", async () => {
    renderApp("/admin/webhooks?status=failed");
    const item = await row(FAILED_ID);

    fireEvent.click(within(item).getByRole("button", { name: "Kirim ulang" }));

    expect(
      await screen.findByText("Tidak ada event yang cocok dengan filter ini."),
    ).toBeTruthy();
  });

  it("WEBHOOK_NOT_RETRYABLE (admin lain lebih dulu): pesan + daftar dibaca ulang", async () => {
    api.routes[retryPath(FAILED_ID)] = () => {
      rows[0] = { ...rows[0], status: "retrying" };
      return apiErr(409, ErrorCode.WebhookNotRetryable);
    };
    renderApp("/admin/webhooks");
    const item = await row(FAILED_ID);

    fireEvent.click(within(item).getByRole("button", { name: "Kirim ulang" }));

    expect(
      await screen.findByText(`pesan ${ErrorCode.WebhookNotRetryable}`),
    ).toBeTruthy();
    await waitFor(() => {
      expect(api.callsTo(HOOKS).length).toBeGreaterThan(1);
    });
    expect(await within(item).findByText("Dicoba ulang")).toBeTruthy();
  });
});

describe("filter di URL", () => {
  it("status: URL dan request ikut berubah", async () => {
    const { router } = renderApp("/admin/webhooks");
    await row(FAILED_ID);

    fireEvent.mouseDown(screen.getByRole("radio", { name: "Gagal" }));
    fireEvent.click(screen.getByRole("radio", { name: "Gagal" }));

    await waitFor(() => {
      expect(router.state.location.search).toBe("?status=failed");
    });
    await waitFor(() => {
      expect(hookQuery(1).get("status")).toBe("failed");
    });
  });

  it("klik nama merchant: hanya webhook merchant itu; chip bisa dihapus", async () => {
    const { router } = renderApp("/admin/webhooks");
    const item = await row(FAILED_ID);

    fireEvent.click(
      within(item).getByRole("button", { name: "Hanya webhook Toko Kopi" }),
    );

    await waitFor(() => {
      expect(router.state.location.search).toBe(`?merchant_id=${MERCHANT}`);
    });
    await waitFor(() => {
      expect(hookQuery(1).get("merchant_id")).toBe(MERCHANT);
    });
    expect(screen.getByText("Merchant:")).toBeTruthy();

    fireEvent.click(
      screen.getByRole("button", { name: "Hapus filter merchant" }),
    );
    await waitFor(() => {
      expect(router.state.location.search).toBe("");
    });
  });

  it("nilai tak dikenal diabaikan; Reset filter menghapus semuanya", async () => {
    renderApp("/admin/webhooks?status=hilang&merchant_id=bukan-uuid");
    await row(FAILED_ID);
    expect(hookQuery(0).toString()).toBe("limit=20");
    cleanup();

    const { router } = renderApp(
      `/admin/webhooks?status=failed&merchant_id=${MERCHANT}`,
    );
    await row(FAILED_ID);
    fireEvent.click(screen.getAllByRole("button", { name: "Reset filter" })[0]);
    await waitFor(() => {
      expect(router.state.location.search).toBe("");
    });
  });
});
