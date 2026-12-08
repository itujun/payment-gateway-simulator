// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ErrorCode } from "@/lib/api-error";
import type {
  CreatedRefund,
  MerchantPayment,
  PaymentStatus,
} from "@/lib/merchant-api";
import { formatIDR } from "@/lib/money";
import { isUuid } from "@/lib/uuid";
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
const PAID_ID = "0193b8a0-0000-7000-8000-00000000aaaa";
const OTHER_ID = "0193b8a0-0000-7000-8000-00000000abab";
const REFUND = `${PAYMENTS}/${PAID_ID}/refund`;
// getByText merapikan spasi di teks halaman (NBSP jadi spasi biasa), tidak di teks pencarian.
const RP = formatIDR("25000.00").replace(/\s/g, " ");

function invoice(
  id: string,
  status: PaymentStatus,
  description: string,
): MerchantPayment {
  return {
    payment_id: id,
    amount: "25000.00",
    currency: "IDR",
    description,
    callback_url: "https://toko.example/webhook",
    status,
    expires_at: "2026-12-02T02:00:00Z",
    paid_at:
      status === "paid" || status === "refunded"
        ? "2026-12-01T03:00:00Z"
        : null,
    created_at: "2026-12-01T02:00:00Z",
    checkout_url: null,
    latest_webhook: null,
  };
}

function refundResult(overrides: Partial<CreatedRefund> = {}): CreatedRefund {
  return {
    refund_id: "0193b8a0-0000-7000-8000-00000000ffff",
    payment_id: PAID_ID,
    merchant_id: "0193b8a0-0000-7000-8000-00000000bbbb",
    amount: "25000.00",
    currency: "IDR",
    status: "succeeded",
    failure_code: null,
    reason: null,
    reference_id: "0193b8a0-0000-7000-8000-00000000dddd",
    processed_at: "2026-12-01T04:00:00Z",
    ...overrides,
  };
}

/** Status invoice yang dibayar menurut "server"; berubah setelah refund berhasil. */
let paidStatus: PaymentStatus;
let posts: { body: unknown; key: string | null }[];
let reply: () => Response | Promise<Response>;

beforeEach(() => {
  paidStatus = "paid";
  posts = [];
  reply = () => {
    paidStatus = "refunded";
    return json(201, refundResult());
  };
  api.routes[REFRESH] = () => json(200, tokenBody("tok", 900, "merchant"));
  api.routes[PROFILE] = () => apiErr(500, ErrorCode.InternalError);
  api.routes[PAYMENTS] = () =>
    json(200, {
      data: [
        invoice(PAID_ID, paidStatus, "Kopi susu"),
        invoice(OTHER_ID, "pending", "Teh manis"),
      ],
      next_cursor: null,
    });
  api.routes[REFUND] = async (req) => {
    posts.push({
      body: await req.json(),
      key: req.headers.get("Idempotency-Key"),
    });
    return reply();
  };
});

afterEach(cleanup);

async function row(id = PAID_ID) {
  return screen.findByRole("listitem", { name: `Invoice ${id}` });
}

async function openRefund() {
  fireEvent.click(within(await row()).getByRole("button", { name: "Refund" }));
  return screen.findByRole("form", { name: `Refund invoice ${PAID_ID}` });
}

function confirm() {
  fireEvent.click(screen.getByRole("button", { name: "Ya, refund" }));
}

describe("tombol Refund", () => {
  it("hanya di invoice Dibayar", async () => {
    renderApp("/merchant");

    expect(
      within(await row()).getByRole("button", { name: "Refund" }),
    ).toBeTruthy();
    expect(
      within(await row(OTHER_ID)).queryByRole("button", { name: "Refund" }),
    ).toBeNull();
  });

  it("Batal menutup konfirmasi tanpa request", async () => {
    renderApp("/merchant");
    await openRefund();

    fireEvent.click(screen.getByRole("button", { name: "Batal" }));

    expect(screen.queryByRole("form")).toBeNull();
    expect(posts).toHaveLength(0);
  });

  it("berhasil: body selalu {reason}, access token + key, hasil tampil, invoice jadi Direfund", async () => {
    renderApp("/merchant");
    const form = await openRefund();
    expect(within(form).getByText(RP)).toBeTruthy();

    fireEvent.change(screen.getByLabelText("Alasan (opsional)"), {
      target: { value: "  Barang rusak " },
    });
    confirm();

    expect(
      await screen.findByText(
        `Refund berhasil: ${RP} dikembalikan ke wallet pembeli.`,
      ),
    ).toBeTruthy();
    expect(posts).toEqual([
      { body: { reason: "Barang rusak" }, key: expect.any(String) },
    ]);
    expect(isUuid(posts[0].key ?? "")).toBe(true);
    expect(bearer(api.callsTo(REFUND)[0])).toBe("Bearer tok");

    // Daftar dibaca ulang: badge berubah, tombol hilang, hasil tetap tampil.
    const item = await row();
    await waitFor(() => {
      expect(within(item).getByText("Direfund")).toBeTruthy();
    });
    expect(within(item).queryByRole("button", { name: /refund/i })).toBeNull();
    expect(within(item).getByText(/Refund berhasil/)).toBeTruthy();
  });

  it('alasan kosong tetap dikirim sebagai {reason: ""}', async () => {
    renderApp("/merchant");
    await openRefund();

    confirm();

    await screen.findByText(/Refund berhasil/);
    expect(posts[0].body).toEqual({ reason: "" });
  });

  it("alasan lebih dari 255 karakter ditolak di browser", async () => {
    renderApp("/merchant");
    await openRefund();

    fireEvent.change(screen.getByLabelText("Alasan (opsional)"), {
      target: { value: "a".repeat(256) },
    });
    confirm();

    expect(
      await screen.findByText("Alasan refund maksimal 255 karakter"),
    ).toBeTruthy();
    expect(posts).toHaveLength(0);
  });

  it("tombol ditahan selama diproses", async () => {
    const g = gate();
    reply = async () => {
      await g.opened;
      return json(201, refundResult());
    };
    renderApp("/merchant");
    await openRefund();

    confirm();

    const busy = (await screen.findByRole("button", {
      name: "Memproses...",
    })) as HTMLButtonElement;
    expect(busy.disabled).toBe(true);
    expect(
      (screen.getByRole("button", { name: "Batal" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    g.release();
    await screen.findByText(/Refund berhasil/);
  });
});

describe("refund gagal (201 failed)", () => {
  it("alasan gagal tampil, invoice tetap Dibayar, coba lagi memakai key baru", async () => {
    reply = () =>
      json(
        201,
        refundResult({
          status: "failed",
          failure_code: "insufficient_merchant_balance",
        }),
      );
    renderApp("/merchant");
    await openRefund();
    confirm();

    expect(
      await screen.findByText(
        "Refund gagal: Saldo merchant tidak cukup. Uang tidak berpindah dan invoice tetap Dibayar.",
      ),
    ).toBeTruthy();

    fireEvent.click(
      within(await row()).getByRole("button", { name: "Coba refund lagi" }),
    );
    expect(screen.queryByText(/Refund gagal/)).toBeNull();
    confirm();
    await waitFor(() => {
      expect(posts).toHaveLength(2);
    });

    expect(posts[1].body).toEqual(posts[0].body);
    expect(posts[1].key).not.toBe(posts[0].key);
  });
});

describe("error", () => {
  it("503: kirim ulang dengan key sama; jawaban replay dikabarkan", async () => {
    reply = () =>
      apiErr(503, ErrorCode.ServiceUnavailable, { "Retry-After": "5" });
    renderApp("/merchant");
    await openRefund();
    confirm();

    expect(await screen.findByText(/Aman dikirim ulang/)).toBeTruthy();

    reply = () => json(201, refundResult(), { "Idempotent-Replayed": "true" });
    confirm();

    expect(
      await screen.findByText(
        `Refund berhasil: ${RP} dikembalikan ke wallet pembeli (jawaban dari kiriman sebelumnya).`,
      ),
    ).toBeTruthy();
    expect(posts[1].key).toBe(posts[0].key);
  });

  it("PAYMENT_ALREADY_REFUNDED: pesan tampil, daftar dibaca ulang, tombol Ya ditahan", async () => {
    reply = () => {
      paidStatus = "refunded";
      return apiErr(409, ErrorCode.PaymentAlreadyRefunded);
    };
    renderApp("/merchant");
    await openRefund();
    const listCalls = api.callsTo(PAYMENTS).length;
    confirm();

    expect(
      await screen.findByText(`pesan ${ErrorCode.PaymentAlreadyRefunded}`),
    ).toBeTruthy();
    await waitFor(() => {
      expect(api.callsTo(PAYMENTS).length).toBeGreaterThan(listCalls);
    });
    await waitFor(() => {
      expect(
        (
          screen.getByRole("button", {
            name: "Ya, refund",
          }) as HTMLButtonElement
        ).disabled,
      ).toBe(true);
    });
    expect(screen.queryByText(/Aman dikirim ulang/)).toBeNull();
  });

  it("hasil pasti (422) lalu dikirim lagi: key baru, karena backend memutar ulang 422 untuk key lama", async () => {
    reply = () => apiErr(422, ErrorCode.PaymentNotRefundable);
    renderApp("/merchant");
    await openRefund();
    confirm();
    await screen.findByText(`pesan ${ErrorCode.PaymentNotRefundable}`);

    reply = () => json(201, refundResult());
    confirm();
    await screen.findByText(/Refund berhasil/);

    expect(posts[1].body).toEqual(posts[0].body);
    expect(posts[1].key).not.toBe(posts[0].key);
  });

  it("VALIDATION_ERROR dari server ditempel di field alasan", async () => {
    reply = () => apiErr(400, ErrorCode.ValidationError);
    renderApp("/merchant");
    await openRefund();
    confirm();

    expect(
      await screen.findByText(`pesan ${ErrorCode.ValidationError}`),
    ).toBeTruthy();
    expect(
      screen.getByLabelText("Alasan (opsional)").getAttribute("aria-invalid"),
    ).toBe("true");
  });

  it("429: hitung mundur, tombol ditahan", async () => {
    reply = () => apiErr(429, ErrorCode.RateLimited, { "Retry-After": "20" });
    renderApp("/merchant");
    await openRefund();
    confirm();

    expect(await screen.findByText("Coba lagi dalam 20 detik.")).toBeTruthy();
    expect(
      (screen.getByRole("button", { name: "Ya, refund" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });
});
